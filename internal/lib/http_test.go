package lib

import (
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
