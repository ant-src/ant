package lib

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ant-lang.org/ast"
	"ant-lang.org/internal/interp"
	"ant-lang.org/internal/prelude"
	"ant-lang.org/value"
)

// TestHttpDefaults keeps the defaults the library fills, the cookies of an Http.Reply and an
// Http.Response literal and the limits of Http.serve, in step with the ones the prelude declares,
// which the runtime never evaluates.
func TestHttpDefaults(t *testing.T) {
	f, err := prelude.Decls()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"Http.Response": "type Http.Response = { status: int, headers: Map[string, string], bytes: Bytes, cookies: Array[string] = [] }",
		"Http.Reply":    "type Http.Reply = { status: int, headers: Map[string, string], body: string | Bytes | File.Handle, cookies: Array[string] = [] }",
		"Http.serve":    "func Http.serve(l: Net.Listener, handler: func(Http.Request): Http.Reply, ctx: Context | null = null, maxBody: int = 1048576, readTimeout: Time.Duration | null = 1m, writeTimeout: Time.Duration | null = 1m, idleTimeout: Time.Duration | null = 2m): Result[void, Error]",
	}
	for _, d := range f.Decls {
		var name, sig string
		switch d := d.(type) {
		case *ast.TypeDecl:
			name, sig = d.Owner+"."+d.Name, d.Sig
		case *ast.FuncDecl:
			name, sig = d.Owner+"."+d.Name, d.Sig
		}
		if w, ok := want[name]; ok {
			if sig != w {
				t.Errorf("the prelude declares\n%s\nbut the library fills the defaults of\n%s", sig, w)
			}
			delete(want, name)
		}
	}
	for name := range want {
		t.Errorf("no %s in the prelude", name)
	}
	if defaultMaxBody != 1048576 || defaultReadTimeout != time.Minute || defaultWriteTimeout != time.Minute || defaultIdleTimeout != 2*time.Minute {
		t.Error("the limits of Http.serve are not the ones this test compares the prelude with")
	}
	for _, tag := range []*value.Tag{ResponseTag, ReplyTag} {
		native := tag.Defaults.(interp.NativeDefaults)
		if len(native) != 4 || native[0] != nil || native[1] != nil || native[2] != nil {
			t.Fatalf("%s: defaults %v", tag.Name, native)
		}
		if a, ok := native[3]().(*value.Array); !ok || a.Len() != 0 || native[3]() == native[3]() {
			t.Errorf("%s: cookies should default to a fresh empty array", tag.Name)
		}
	}
}

// TestStreamHalfClose is sendStream for a client that closes its sending side once it has
// asked, which Go's server takes for a client that has gone, ending the request's context. A
// regular file is still sent whole, as Go's http.FileServer sends it. A stream that waits is
// cut for such a client, and cut so that it does not pass for whole: the connection closes
// without the chunk that ends a body, and before the stream began without a reply at all.
func TestStreamHalfClose(t *testing.T) {
	name := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(name, []byte("hello, file"), 0o644); err != nil {
		t.Fatal(err)
	}
	pipes := make(chan *os.File, 2)
	gone := func(r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
			t.Error("the request's context did not end with the client's half-close")
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		if r.URL.Path == "/file" {
			gone(r)
			f, err := os.Open(name)
			if err != nil {
				t.Error(err)
				return
			}
			sendStream(w, r, rc, http.StatusCreated, newHandle(f, f, nil), 0)
			return
		}
		pr, pw, err := os.Pipe()
		if err != nil {
			t.Error(err)
			return
		}
		via := &viaReader{pr}
		h := newHandle(pr, via, nil)
		h.dl, h.via = pr, via
		pw.WriteString("one\n")
		pipes <- pw
		if r.URL.Path == "/pipe-late" {
			gone(r)
		}
		sendStream(w, r, rc, http.StatusOK, h, 0)
	}))
	defer srv.Close()

	ask := func(path string, sent func(c *net.TCPConn)) string {
		t.Helper()
		c, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		tc := c.(*net.TCPConn)
		if _, err := io.WriteString(tc, "GET "+path+" HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		sent(tc)
		tc.SetReadDeadline(time.Now().Add(10 * time.Second))
		all, err := io.ReadAll(tc)
		if err != nil {
			t.Fatalf("%s: %v after %q", path, err, all)
		}
		return string(all)
	}
	halfClose := func(c *net.TCPConn) { c.CloseWrite() }

	got := ask("/file", halfClose)
	if !strings.HasPrefix(got, "HTTP/1.1 201 Created\r\n") || !strings.Contains(got, "Content-Length: 11\r\n") || !strings.HasSuffix(got, "\r\n\r\nhello, file") {
		t.Errorf("a file for a client that half-closed: %q", got)
	}

	// The stream is open and its first chunk has come when the client half-closes.
	got = ask("/pipe", func(c *net.TCPConn) {
		buf := make([]byte, 4096)
		for seen := ""; !strings.Contains(seen, "one\n"); {
			n, err := c.Read(buf)
			if err != nil {
				t.Fatalf("before the first chunk: %v after %q", err, seen)
			}
			seen += string(buf[:n])
		}
		c.CloseWrite()
	})
	if strings.Contains(got, "0\r\n\r\n") {
		t.Errorf("a stream cut by a half-close ends as if whole: %q", got)
	}

	if got = ask("/pipe-late", halfClose); got != "" {
		t.Errorf("a stream that had not begun when the client half-closed: %q", got)
	}

	// Each stream's handle is closed, so its writer is told that nobody reads.
	for range 2 {
		pw := <-pipes
		deadline := time.Now().Add(5 * time.Second)
		for {
			if _, err := pw.WriteString("more\n"); err != nil {
				break
			}
			if time.Now().After(deadline) {
				t.Error("the pipe of a stream that was cut is still read")
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		pw.Close()
	}
}

// TestIsLength keeps a Content-Length to digits: a sign, which strconv takes, is not one.
func TestIsLength(t *testing.T) {
	for s, want := range map[string]bool{
		"0": true, "12345": true, "9223372036854775807": true,
		"": false, "+5": false, "-0": false, "-1": false, " 5": false, "5 ": false, "0x10": false, "1e3": false, "5.0": false,
		"9223372036854775808": false, "many": false,
	} {
		if isLength(s) != want {
			t.Errorf("isLength(%q) is %v", s, !want)
		}
	}
}
