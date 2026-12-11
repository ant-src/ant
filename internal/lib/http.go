package lib

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"ant-lang.org/internal/interp"
	"ant-lang.org/value"
)

// ResponseTag is Http.Response: { status: int, headers: Map[string, string], bytes: Bytes,
// cookies: Array[string] }, the body held once, as received; Http.text decodes it. cookies are
// the Set-Cookie lines, which headers leave out.
var ResponseTag = value.NewTag("Http.Response", value.RecordTag, []string{"status", "headers", "bytes", "cookies"})

// ReplyTag is Http.Reply: what a handler of Http.serve returns, with a body that is a string,
// Bytes, or a handle that serve reads and sends a chunk at a time, and a Set-Cookie line per
// string of cookies.
var ReplyTag = value.NewTag("Http.Reply", value.RecordTag, []string{"status", "headers", "body", "cookies"})

// noCookies is the default of cookies in both records, as the prelude declares it.
func noCookies() value.Value { return value.NewArray([]value.Value{}) }

func init() {
	ResponseTag.Defaults = interp.NativeDefaults{nil, nil, nil, noCookies}
	ReplyTag.Defaults = interp.NativeDefaults{nil, nil, nil, noCookies}
}

// timeout converts an optional Time.Duration to a Go duration by goDuration's rules; zero means
// no deadline, and an invalid duration is the Err of the request.
func timeout(g *interp.Goroutine, who string, v value.Value) (time.Duration, error) {
	if !given(v) {
		return 0, nil
	}
	return goDuration(durationArg(g, who, v))
}

// headers reads an optional Map[string, string] of request headers. Two names that differ only in
// case name one header, which the map would give two values, so they are an error.
func headers(g *interp.Goroutine, who string, v value.Value, req *http.Request) error {
	if !given(v) {
		return nil
	}
	seen := map[string]string{}
	for _, e := range mapArg(g, who, v).Entries() {
		k, ok := e.Key.(string)
		if !ok {
			g.Panic("%s needs string header names, got %s", who, value.Describe(e.Key))
		}
		val, ok := e.Value.(string)
		if !ok {
			g.Panic("%s needs string header values, got %s", who, value.Describe(e.Value))
		}
		lower := strings.ToLower(k)
		if first, ok := seen[lower]; ok {
			return fmt.Errorf("the headers %q and %q differ only in case", first, k)
		}
		seen[lower] = k
		if http.CanonicalHeaderKey(k) == "Host" {
			req.Host = val // which Go sends from the request, ignoring a Host in the headers
			continue
		}
		req.Header.Set(k, val)
	}
	return nil
}

// client sends one request and follows no redirect, so a 3xx is the response, as stdlib.md
// says of any status.
// Its transport asks for no compression and decodes none, and request sends no User-Agent of
// its own, so the request carries only the headers the program gave, Host and Content-Length,
// and the response's body and headers are as received.
var client = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Transport:     plainTransport(),
}

func plainTransport() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DisableCompression = true
	return t
}

// httpReason is the innermost reason of a failed request, without Go's layers: the text of a
// system error alone, as File errors give it ("connection refused"), and no "net/http:" or
// "http:" prefix.
func httpReason(err error) error {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return errors.New(dns.Err)
	}
	for {
		inner := errors.Unwrap(err)
		if inner == nil {
			break
		}
		err = inner
	}
	text := strings.TrimPrefix(err.Error(), "net/http: ")
	return errors.New(strings.TrimPrefix(text, "http: "))
}

// isToken reports whether s is an HTTP token (RFC 9110), as a method must be.
func isToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0) {
			return false
		}
	}
	return true
}

// sortedHeaders fills a map from Go's headers in order of name, after first, so the order is
// the same on every run; a repeated header is joined with ", ".
func sortedHeaders(out *value.Map, h http.Header) *value.Map {
	for _, k := range slices.Sorted(maps.Keys(h)) {
		out.Set(value.Text(k), value.Text(strings.Join(h[k], ", ")))
	}
	return out
}

// request is Http.request and, with the method filled in, Http.get and Http.post: one request
// under the run's context, the given context and the timeout, the whole response read. A
// response of any status is Ok; a failure to get one is Err, with the context's reason, or
// "timeout", when a bound ended it, and otherwise as `<method> "<url>": <reason>`, the method
// lowercased and the URL as given.
func request(g *interp.Goroutine, who, method, url, body string, hdrs, limit, c value.Value) value.Value {
	if !isToken(method) {
		return errResult(fmt.Errorf("request %q: the method %q is not a token", url, method))
	}
	fail := func(err error) value.Value {
		return errResult(fmt.Errorf("%s %q: %w", strings.ToLower(method), url, httpReason(err)))
	}
	wait, err := timeout(g, who, limit)
	if err != nil {
		return fail(err)
	}
	ctx := waitContext(g, who, c)
	if wait > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, wait, value.ErrTimeout)
		defer cancel()
	}
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return fail(err)
	}
	req.Header["User-Agent"] = []string{""} // which makes Go's client send none of its own
	if err := headers(g, who, hdrs, req); err != nil {
		return fail(err)
	}
	resp, err := client.Do(req)
	g.AfterWait()
	if err != nil {
		if ctx.Err() != nil {
			return gaveUp(ctx)
		}
		return fail(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		if ctx.Err() != nil {
			return gaveUp(ctx)
		}
		return fail(err)
	}
	// Set-Cookie is the one header whose lines do not join, so they are kept apart, as received.
	cookies := []value.Value{}
	for _, c := range resp.Header.Values("Set-Cookie") {
		cookies = append(cookies, value.Text(c))
	}
	resp.Header.Del("Set-Cookie")
	out := sortedHeaders(value.NewMap(), resp.Header)
	return value.Ok(value.NewRecord(ResponseTag, []value.Value{int64(resp.StatusCode), out, bytesValue(data), value.NewArray(cookies)}))
}

// optionalBody is a body of Http.request, a string or Bytes, or none.
func optionalBody(g *interp.Goroutine, who string, v value.Value) string {
	if !given(v) {
		return ""
	}
	return textOrBytes(g, who, v)
}

// RequestTag is Http.Request: what a handler of Http.serve receives, the body held once, as
// received; Http.text decodes it.
var RequestTag = value.NewTag("Http.Request", value.RecordTag, []string{"method", "path", "query", "headers", "bytes", "remote"})

// The limits of Http.serve when a call gives none, as the prelude declares them, and the time a
// client has for its headers, which no argument changes.
const (
	defaultMaxBody      = 1 << 20
	defaultReadTimeout  = time.Minute
	defaultWriteTimeout = time.Minute
	defaultIdleTimeout  = 2 * time.Minute
	headerTimeout       = 10 * time.Second
)

// limits are what Http.serve lets one client cost it: the most bytes of a request body, and
// the time to send a request, to take a reply, and to wait between requests, zero for no bound.
type limits struct {
	maxBody           int64
	read, write, idle time.Duration
}

// serveTimeout reads one of Http.serve's timeouts: def when the argument is omitted, zero when
// it is null, which sets no bound, and otherwise the duration by goDuration's rules, in an error
// that names the argument.
func serveTimeout(g *interp.Goroutine, who, name string, v value.Value, def time.Duration) (time.Duration, error) {
	if v == nil {
		return def, nil
	}
	if v == value.Null {
		return 0, nil
	}
	d, err := goDuration(durationArg(g, who, v))
	if err != nil {
		return 0, fmt.Errorf("%s: %w", name, err)
	}
	return d, nil
}

// serveLimits reads maxBody, readTimeout, writeTimeout and idleTimeout, the last four arguments
// of Http.serve.
func serveLimits(g *interp.Goroutine, who string, a []value.Value) (lim limits, err error) {
	lim.maxBody = defaultMaxBody
	if a[0] != nil {
		if lim.maxBody = intArg(g, who, a[0]); lim.maxBody < 0 {
			return lim, errors.New("maxBody: the limit is negative")
		}
	}
	if lim.read, err = serveTimeout(g, who, "readTimeout", a[1], defaultReadTimeout); err != nil {
		return lim, err
	}
	if lim.write, err = serveTimeout(g, who, "writeTimeout", a[2], defaultWriteTimeout); err != nil {
		return lim, err
	}
	lim.idle, err = serveTimeout(g, who, "idleTimeout", a[3], defaultIdleTimeout)
	return lim, err
}

// serve is Http.serve: an http.Server on the listener until ctx is done, then a shutdown that
// waits up to five seconds for the requests in flight. Each request's handler runs on an Ant
// goroutine of its own; a panic there is reported as any goroutine's is and answered with 500.
// The server's own timeouts cover the request and the wait for the next one; serveRequest
// bounds the body's size and the sending of the reply.
func serve(g *interp.Goroutine, who string, a []value.Value) value.Value {
	l := listenerArg(g, who, a[0])
	handler := funcArg(g, who, a[1])
	ctx := waitContext(g, who, a[2])
	lim, err := serveLimits(g, who, a[3:])
	if err != nil {
		l.close() // the listener is closed once serve returns, whatever it returns
		return errResult(err)
	}
	srv := &http.Server{
		ReadHeaderTimeout: headerTimeout,
		ReadTimeout:       lim.read,
		IdleTimeout:       lim.idle,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			serveRequest(g, handler, lim, w, r)
		}),
	}
	if lim.read > 0 && lim.read < headerTimeout {
		srv.ReadHeaderTimeout = lim.read
	}
	if lim.idle == 0 {
		srv.IdleTimeout = -1 // no bound; zero would have Go wait for ReadTimeout
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(newServeListener(l, g.Context().Done())) }()
	select {
	case err := <-done:
		g.AfterWait()
		if l.isClosed() {
			return value.Err(value.ErrorValue(errListenerClosed))
		}
		return errResult(err)
	case <-ctx.Done():
		// The shutdown closes the listener and waits for the requests in flight; past the
		// five seconds, Close ends their connections. Either way the listener is closed now.
		stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(stop); err != nil {
			srv.Close()
		}
		l.markClosed()
		<-done
		g.AfterWait()
		return value.Ok(value.Void)
	}
}

// serveRequest answers one request: the Http.Request record goes to the handler on a new Ant
// goroutine, and its Http.Reply is written back, or 500 when the handler panicked. A body above
// lim.maxBody is answered with 413 and one that is late with 408, without the handler.
func serveRequest(g *interp.Goroutine, handler value.Value, lim limits, w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	// send writes a whole reply under the write timeout, which so counts from here, after the
	// handler, and not from the request as the server's WriteTimeout would. The deadline is
	// lifted once the reply is flushed, so it does not outlive the reply on a connection that
	// is kept alive.
	send := func(status int, body string) {
		if lim.write > 0 {
			rc.SetWriteDeadline(time.Now().Add(lim.write))
			defer rc.SetWriteDeadline(time.Time{})
		}
		if r.Method != http.MethodHead || !isLength(w.Header().Get("Content-Length")) {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		}
		w.WriteHeader(status)
		io.WriteString(w, body)
		rc.Flush()
	}
	// refuse answers a request whose body was not read to its end with an empty reply, and has
	// the connection closed after it, since what is left on it is no next request.
	refuse := func(status int) {
		w.Header().Set("Connection", "close")
		send(status, "")
	}
	if r.ContentLength > lim.maxBody {
		refuse(http.StatusRequestEntityTooLarge) // before any of the body is read
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, lim.maxBody))
	if lim.read > 0 {
		// The request is in, so its deadline, which the server set, does not run on into the
		// handler's time.
		rc.SetReadDeadline(time.Time{})
	}
	if err != nil {
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &tooLarge):
			refuse(http.StatusRequestEntityTooLarge)
		case errors.Is(err, os.ErrDeadlineExceeded):
			refuse(http.StatusRequestTimeout)
		default:
			refuse(http.StatusBadRequest)
		}
		return
	}
	headers := value.NewMap()
	headers.Set("Host", value.Text(r.Host)) // which Go keeps apart from the other headers
	sortedHeaders(headers, r.Header)
	req := value.NewRecord(RequestTag, []value.Value{value.Text(r.Method), value.Text(r.URL.Path), value.Text(r.URL.RawQuery), headers, bytesValue(body), r.RemoteAddr})
	type reply struct {
		resp    *value.Record
		body    string   // the Reply's body, a string or Bytes, as the bytes to send
		stream  *Handle  // or the handle that is its body, to read and send
		cookies []string // the Reply's cookies, a Set-Cookie line each
	}
	result := make(chan reply, 1)
	g.Spawn(func(ng *interp.Goroutine) {
		defer close(result)
		resp, ok := ng.Call(handler, req).(*value.Record)
		if !ok || resp.Tag != ReplyTag {
			ng.Panic("Http.serve: the handler must return an Http.Reply")
		}
		// A handle is serve's once the handler has returned: the send closes it, and a reply
		// that a check below refuses is closed here.
		body, _ := resp.Field("body")
		stream, _ := body.(*Handle)
		handed := false
		defer func() {
			if stream != nil && !handed {
				stream.close()
			}
		}()
		status, _ := resp.Field("status")
		if n, ok := status.(int64); !ok || n < 200 || n > 599 {
			ng.Panic("Http.serve: the response status %s is outside 200 to 599", value.Render(status))
		}
		// Two names that differ only in case name one header, as in Http.request.
		if hdrs, ok := resp.Field("headers"); ok {
			if m, ok := hdrs.(*value.Map); ok {
				seen := map[string]string{}
				for _, e := range m.Entries() {
					if k, ok := e.Key.(string); ok {
						lower := strings.ToLower(k)
						if first, ok := seen[lower]; ok {
							ng.Panic("Http.serve: the headers %q and %q differ only in case", first, k)
						}
						seen[lower] = k
					}
				}
			}
		}
		var cookies []string
		if list, ok := resp.Field("cookies"); ok {
			for _, c := range arrayArg(ng, "Http.serve", list).Values() {
				cookies = append(cookies, stringArg(ng, "Http.serve", c))
			}
		}
		answer := reply{resp: resp, stream: stream, cookies: cookies}
		switch {
		case stream == nil:
			answer.body = textOrBytes(ng, "Http.serve", body)
		case stream.isClosed():
			ng.Panic("Http.serve: the reply's body is a closed File.Handle; serve reads it after the handler returns, and closes it")
		case stream.source().r == nil:
			ng.Panic("Http.serve: the reply's body is a File.Handle that is not open for reading")
		}
		handed = true
		result <- answer
	})
	answer, ok := <-result
	if !ok {
		send(http.StatusInternalServerError, "")
		return
	}
	status, _ := answer.resp.Field("status")
	hdrs, _ := answer.resp.Field("headers")
	if m, ok := hdrs.(*value.Map); ok {
		for _, e := range m.Entries() {
			k, kok := e.Key.(string)
			v, vok := e.Value.(string)
			if kok && vok {
				w.Header().Set(k, v)
			}
		}
	}
	for _, c := range answer.cookies {
		w.Header().Add("Set-Cookie", c)
	}
	if _, set := w.Header()["Content-Type"]; !set {
		w.Header()["Content-Type"] = nil // sent as given: no type sniffed from the body
	}
	if answer.stream == nil {
		send(int(status.(int64)), answer.body)
		return
	}
	if !sendStream(w, r, rc, int(status.(int64)), answer.stream, lim.write) {
		clear(w.Header())
		send(http.StatusInternalServerError, "")
	}
}

// isLength reports whether s is a Content-Length: digits alone, of a number an int64 holds.
func isLength(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	_, err := strconv.ParseInt(s, 10, 64)
	return err == nil
}

// streamChunk is the most that one read of a streamed body takes, and so that one write sends.
const streamChunk = 64 << 10

var streamChunks = sync.Pool{New: func() any { return new([streamChunk]byte) }}

// sendStream sends a reply whose body is the handle h: what h reads from where it stands to
// its end, each chunk written as it is read, the handle's read slot held, and h closed after.
// A regular file has a length, which is the reply's Content-Length and the most that is sent.
// Anything else is sent without one, its headers flushed at once and each chunk as it comes.
// A reply without a body, to HEAD or with status 204 or 304, reads nothing.
//
// The write timeout bounds each write, not the reply, and nothing bounds a read. A source that
// waits is read under the request's context, which is done once the client has gone or the
// server closes the connection, and is closed then, which ends a read that no context
// interrupts. Go's server takes a client that has closed only its sending side for gone too,
// and a regular file, whose reads never wait, is not read under the context, so that such a
// client still gets the file whole, as it does from Go's http.FileServer.
//
// A reply that is not sent whole is aborted, whether its source left it short, the client did
// not take it or the request ended first, so that the connection closes and the client does
// not take the body for whole.
//
// It reports false when nothing was sent because the handle could not be read, having been
// closed since the handler returned.
func sendStream(w http.ResponseWriter, r *http.Request, rc *http.ResponseController, status int, h *Handle, limit time.Duration) bool {
	bodiless := r.Method == http.MethodHead || status == http.StatusNoContent || status == http.StatusNotModified
	started, short := false, false
	src := h.source()
	ctx := context.Background()
	if src.waits() {
		ctx = r.Context()
		defer context.AfterFunc(ctx, func() { h.close() })()
	}
	src.read(ctx, func() value.Value {
		started = true
		n, known := src.length()
		head := w.Header()
		switch {
		case r.Method == http.MethodHead && isLength(head.Get("Content-Length")):
			// the length the handler states, of a body it did not build
		case known:
			head.Set("Content-Length", strconv.FormatInt(n, 10))
		default:
			head.Del("Content-Length")
		}
		bound := func() {
			if limit > 0 {
				rc.SetWriteDeadline(time.Now().Add(limit))
			}
		}
		if limit > 0 {
			defer rc.SetWriteDeadline(time.Time{})
		}
		bound()
		w.WriteHeader(status)
		if bodiless {
			rc.Flush()
			return nil
		}
		if !known && rc.Flush() != nil {
			short = true
			return nil
		}
		in := handleReader{src}
		buf := streamChunks.Get().(*[streamChunk]byte)
		defer streamChunks.Put(buf)
		for !known || n > 0 {
			chunk := buf[:]
			if known && n < streamChunk {
				chunk = chunk[:n]
			}
			k, err := in.Read(chunk)
			if k > 0 {
				bound()
				if _, err := w.Write(chunk[:k]); err != nil {
					short = true // the client has gone, or did not take the chunk in time
					return nil
				}
				if !known && rc.Flush() != nil {
					short = true
					return nil
				}
				n -= int64(k)
			}
			if err != nil {
				// The end of the input ends a body that has no length. Anything else leaves
				// the reply short.
				short = known || err != io.EOF
				return nil
			}
		}
		bound()
		rc.Flush()
		return nil
	})
	h.close()
	if short || !started && ctx.Err() != nil {
		panic(http.ErrAbortHandler)
	}
	return started
}

// readBody is Http.readBody: a reply's body as new Bytes. A handle is read from where it stands
// to its end, under ctx, and closed, whether or not the read succeeds.
func readBody(g *interp.Goroutine, who string, a []value.Value) value.Value {
	r, ok := a[0].(*value.Record)
	if !ok || r.Tag != ReplyTag {
		g.Panic("%s needs an Http.Reply, got %s", who, value.Describe(a[0]))
	}
	body, _ := r.Field("body")
	h, ok := body.(*Handle)
	if !ok {
		return value.Ok(bytesValue([]byte(textOrBytes(g, who, body))))
	}
	ctx := waitContext(g, who, a[1])
	defer g.AfterWait()
	defer h.close()
	src := h.source()
	return src.read(ctx, func() value.Value {
		data, err := io.ReadAll(handleReader{src})
		if err != nil {
			return handleErr(err)
		}
		return value.Ok(bytesValue(data))
	})
}

func init() {
	register("Http", func() value.Value {
		return namespace("Http",
			constant("Response", ResponseTag),
			fn("Http.request", "method, url, body?, headers?, timeout?, ctx?", func(g *interp.Goroutine, who string, a []value.Value) value.Value {
				return request(g, who, stringArg(g, who, a[0]), stringArg(g, who, a[1]), optionalBody(g, who, a[2]), a[3], a[4], a[5])
			}),
			fn("Http.get", "url, headers?, timeout?, ctx?", func(g *interp.Goroutine, who string, a []value.Value) value.Value {
				return request(g, who, "GET", stringArg(g, who, a[0]), "", a[1], a[2], a[3])
			}),
			fn("Http.post", "url, body, headers?, timeout?, ctx?", func(g *interp.Goroutine, who string, a []value.Value) value.Value {
				return request(g, who, "POST", stringArg(g, who, a[0]), textOrBytes(g, who, a[1]), a[2], a[3], a[4])
			}),
			constant("Request", RequestTag),
			constant("Reply", ReplyTag),
			fn("Http.text", "r", func(g *interp.Goroutine, who string, a []value.Value) value.Value {
				if r, ok := a[0].(*value.Record); ok && (r.Tag == ResponseTag || r.Tag == RequestTag) {
					b, _ := r.Field("bytes")
					if b, ok := b.(*value.Bytes); ok {
						return value.Text(string(b.View()))
					}
				}
				g.Panic("%s needs an Http.Response or an Http.Request, got %s", who, value.Describe(a[0]))
				return nil
			}),
			fn("Http.serve", "l, handler, ctx?, maxBody?, readTimeout?, writeTimeout?, idleTimeout?", serve),
			fn("Http.readBody", "reply, ctx?", readBody),
			fn("Http.file", "req, root, path?, headers?", fileReply),
			fn("Http.mimeType", "path", func(g *interp.Goroutine, who string, a []value.Value) value.Value {
				if t, ok := mimeType(stringArg(g, who, a[0])); ok {
					return value.Text(t)
				}
				return value.Null
			}),
		)
	})
}
