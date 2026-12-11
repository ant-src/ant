package lib

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"ant-lang.org/internal/interp"
	"ant-lang.org/value"
)

// Http.file (stdlib.md, Files) answers a request with a file under a directory, as a reply the
// handler returns. The rules around the file are those of Go's http.FileServer, written out
// here because Go's write into a ResponseWriter: the path, the redirects, index.html and the
// failures. The rules of the file itself, the conditions and the ranges, are Go's own code:
// http.ServeContent answers into a recorder, over a stand-in for the content that has the
// file's size and nothing to read, and the reply takes its status and headers from there. The
// content is the reply's body, a handle on the open file, which Http.serve sends.

// recorder is the http.ResponseWriter that http.ServeContent answers into: the status, the
// headers, and the text of a failure, which is all that is written to it.
type recorder struct {
	header http.Header
	status int
	body   strings.Builder
}

func (r *recorder) Header() http.Header { return r.header }

func (r *recorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}

func (r *recorder) Write(b []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	return r.body.Write(b)
}

// sized stands for a file's content before http.ServeContent: it has the file's size, which is
// what a seek to the end reports, and reads as empty, so nothing of the file is copied. It
// holds no state, since ServeContent may still seek it from a goroutine after it returns.
type sized int64

func (s sized) Seek(offset int64, whence int) (int64, error) {
	if whence == io.SeekEnd {
		return int64(s) + offset, nil
	}
	return offset, nil
}

func (sized) Read([]byte) (int, error) { return 0, io.EOF }

// fileFailure is the reply for a file that cannot be served, with Go's statuses and texts and
// never the host's message: 404 for what is not there, which is also a path through a file, a
// path that leaves the root, a path through too many links and a name the host cannot hold,
// 403 for what may not be read, and 500 for the rest. The headers that describe the file are removed, as Go's serveError removes
// them, so that a Cache-Control meant for the file does not keep an error in a cache.
func fileFailure(header http.Header, err error) (int, http.Header, value.Value) {
	status, text := http.StatusInternalServerError, "500 Internal Server Error"
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR), errors.Is(err, syscall.ENAMETOOLONG),
		errors.Is(err, syscall.ELOOP),                                   // more links than os.Root follows, or a link to itself
		runtime.GOOS == "windows" && errors.Is(err, syscall.Errno(123)), // ERROR_INVALID_NAME, as for a?b
		strings.HasSuffix(err.Error(), "path escapes from parent"):      // os.Root's, which has no exported name
		status, text = http.StatusNotFound, "404 page not found"
	case errors.Is(err, fs.ErrPermission):
		status, text = http.StatusForbidden, "403 Forbidden"
	}
	notTheFile(header)
	header.Set("Content-Type", "text/plain; charset=utf-8")
	header.Set("X-Content-Type-Options", "nosniff")
	return status, header, value.Text(text + "\n")
}

// notTheFile removes from the headers of a reply that is not the file, a failure or a redirect,
// the ones that describe the file.
func notTheFile(header http.Header) {
	for _, k := range []string{"Cache-Control", "Content-Encoding", "Content-Length", "Etag", "Last-Modified"} {
		header.Del(k)
	}
}

// answerFile is Http.file on Go values: the status, headers and body that answer a request of
// method, with the headers asked, for the file at upath under the directory dir. header holds
// the headers the caller gives, which are set first. redirect is whether upath is the
// request's own path, and so whether a path that is not canonical is answered with a redirect
// to the one that is; query is then kept on it.
func answerFile(method, upath, query string, asked http.Header, dir string, redirect bool, header http.Header) (int, http.Header, value.Value) {
	if !strings.HasPrefix(upath, "/") {
		upath = "/" + upath
	}
	header.Del("Content-Range") // the file's own, and how a reply of one range is told from several
	moved := func(to string) (int, http.Header, value.Value) {
		notTheFile(header)
		header.Del("Content-Type") // a redirect has no body
		// a relative reference, so a first element with a colon is not read as a scheme
		header.Set("Location", (&url.URL{Path: to, RawQuery: query}).String())
		return http.StatusMovedPermanently, header, value.Text("")
	}
	if redirect && strings.HasSuffix(upath, "/index.html") {
		return moved("./")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fileFailure(header, err)
	}
	defer root.Close()
	rel := path.Clean(upath)[1:]
	if rel == "" {
		rel = "."
	}
	name, err := filepath.Localize(rel)
	if err != nil {
		return fileFailure(header, fs.ErrNotExist) // no name on this host
	}
	// The kind is looked at before the open, which is why a named pipe is not served. The open
	// itself does not wait either, for a pipe that took the file's place since.
	fi, err := root.Stat(name)
	if err != nil {
		return fileFailure(header, err)
	}
	if redirect {
		slash := strings.HasSuffix(upath, "/")
		switch {
		case fi.IsDir() && !slash:
			return moved(path.Base(upath) + "/")
		case !fi.IsDir() && slash:
			return moved("../" + path.Base(upath))
		}
	}
	if fi.IsDir() {
		name = filepath.Join(name, "index.html")
		if fi, err = root.Stat(name); err != nil {
			return fileFailure(header, err)
		}
	}
	if !fi.Mode().IsRegular() {
		return fileFailure(header, fs.ErrNotExist)
	}
	f, err := root.OpenFile(name, openNoWait, 0)
	if err != nil {
		return fileFailure(header, err)
	}
	if fi, err = f.Stat(); err == nil && !fi.Mode().IsRegular() {
		err = fs.ErrNotExist
	}
	if err != nil {
		f.Close()
		return fileFailure(header, err)
	}
	if _, ok := header["Content-Type"]; !ok {
		ctype, ok := mimeType(fi.Name())
		if !ok {
			var start [512]byte
			n, _ := f.ReadAt(start[:], 0)
			ctype = http.DetectContentType(start[:n])
		}
		header.Set("Content-Type", ctype)
	}
	req := &http.Request{Method: method, Header: asked}
	rec := &recorder{header: header.Clone()}
	http.ServeContent(rec, req, "", fi.ModTime(), sized(fi.Size()))
	if rec.status == http.StatusPartialContent && rec.header.Get("Content-Range") == "" {
		// Several ranges, which Go answers as multipart/byteranges: the whole file instead.
		asked.Del("Range")
		rec = &recorder{header: header.Clone()}
		http.ServeContent(rec, req, "", fi.ModTime(), sized(fi.Size()))
	}
	if rec.status != http.StatusOK && rec.status != http.StatusPartialContent {
		f.Close()
		return rec.status, rec.header, value.Text(rec.body.String())
	}
	start, length := int64(0), fi.Size()
	if rec.status == http.StatusPartialContent {
		var end, size int64
		if _, err := fmt.Sscanf(rec.header.Get("Content-Range"), "bytes %d-%d/%d", &start, &end, &size); err != nil {
			f.Close()
			return fileFailure(header, err)
		}
		length = end - start + 1
	}
	// ServeContent leaves the length out beside a Content-Encoding.
	rec.header.Set("Content-Length", strconv.FormatInt(length, 10))
	if method == http.MethodHead {
		f.Close()
		return rec.status, rec.header, value.Text("")
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		f.Close()
		return fileFailure(header, err)
	}
	part := &io.LimitedReader{R: f, N: length}
	h := newHandle(f, part, nil)
	h.limit = part
	return rec.status, rec.header, h
}

// fileReply is Http.file, arguments req, root, path and headers.
func fileReply(g *interp.Goroutine, who string, a []value.Value) value.Value {
	req, ok := a[0].(*value.Record)
	if !ok || req.Tag != RequestTag {
		g.Panic("%s needs an Http.Request, got %s", who, value.Describe(a[0]))
	}
	dir := stringArg(g, who, a[1])
	field := func(name string) string {
		v, _ := req.Field(name)
		return stringArg(g, who, v)
	}
	asked := http.Header{}
	if hdrs, ok := req.Field("headers"); ok {
		for _, e := range mapArg(g, who, hdrs).Entries() {
			asked.Set(stringArg(g, who, e.Key), stringArg(g, who, e.Value))
		}
	}
	header := http.Header{}
	if given(a[3]) {
		seen := map[string]string{}
		for _, e := range mapArg(g, who, a[3]).Entries() {
			k := stringArg(g, who, e.Key)
			lower := strings.ToLower(k)
			if first, ok := seen[lower]; ok {
				g.Panic("%s: the headers %q and %q differ only in case", who, first, k)
			}
			seen[lower] = k
			header.Set(k, stringArg(g, who, e.Value))
		}
	}
	upath, redirect := field("path"), true
	if given(a[2]) {
		upath, redirect = stringArg(g, who, a[2]), false
	}
	status, header, body := answerFile(field("method"), upath, field("query"), asked, dir, redirect, header)
	return value.NewRecord(ReplyTag, []value.Value{int64(status), sortedHeaders(value.NewMap(), header), body, noCookies()})
}
