package dap

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"ant-lang.org/internal/builtin"
	"ant-lang.org/internal/interp"
	"ant-lang.org/value"
)

// TestBuiltinPackage debugs a program that imports a built-in package of the host: its
// functions run, a step into a call of one stays in the program, since the package has no frame
// to stop in, and its panic stops at the call.
func TestBuiltinPackage(t *testing.T) {
	geo, err := builtin.Of("example.com/geo", 1, "type Point = { x: int, y: int }\n\nfunc Point.shift(p: Point, dx: int = 1): Point\n",
		map[string]func(*interp.Goroutine, []value.Value) (value.Value, error){
			"Point.shift": func(g *interp.Goroutine, args []value.Value) (value.Value, error) {
				p, dx := args[0].(*value.Record), args[1].(int64)
				if dx < 0 {
					return nil, errors.New("Point.shift: dx is negative")
				}
				return value.NewRecord(p.Tag, []value.Value{p.Get(0).(int64) + dx, p.Get(1)}), nil
			},
		})
	if err != nil {
		t.Fatal(err)
	}
	dir := write(t, map[string]string{"main.ant": `import "example.com/geo@1" { Point }

var p = Point{ x: 1, y: 2 }
p = p.shift()
println(p)
println(p.shift(-1))
`})
	main := filepath.Join(dir, "main.ant")
	c := newClientWith(t, func(ctx context.Context, in io.Reader, out io.Writer) int {
		return ServePackages(ctx, nil, []builtin.Package{geo}, in, out, io.Discard)
	})
	ok(t, c.request("initialize", nil))
	ok(t, c.request("launch", map[string]any{"program": main}))
	c.event("initialized")
	ok(t, c.request("setBreakpoints", map[string]any{"source": map[string]any{"path": main}, "breakpoints": []map[string]any{{"line": 4}}}))
	ok(t, c.request("setExceptionBreakpoints", map[string]any{"filters": []string{"uncaught"}}))
	ok(t, c.request("configurationDone", nil))
	stop := c.event("stopped")
	if stop["reason"] != "breakpoint" {
		t.Fatalf("stopped: %v", stop)
	}
	tid := stop["threadId"]
	ok(t, c.request("stepIn", map[string]any{"threadId": tid}))
	if stop := c.event("stopped"); stop["reason"] != "step" {
		t.Fatalf("after stepIn: %v", stop)
	}
	frames := ok(t, c.request("stackTrace", map[string]any{"threadId": tid}))["stackFrames"].([]any)
	if top := frames[0].(map[string]any); len(frames) != 1 || top["line"] != 5.0 || top["source"].(map[string]any)["path"] != main {
		t.Fatalf("frames after a step into a function of the package: %v", frames)
	}
	ok(t, c.request("continue", map[string]any{"threadId": tid}))
	stop = c.event("stopped")
	if stop["reason"] != "exception" {
		t.Fatalf("stopped: %v", stop)
	}
	info := ok(t, c.request("exceptionInfo", map[string]any{"threadId": stop["threadId"]}))
	if info["description"] != "Point.shift: dx is negative" {
		t.Errorf("exceptionInfo: %v", info)
	}
	frames = ok(t, c.request("stackTrace", map[string]any{"threadId": stop["threadId"]}))["stackFrames"].([]any)
	if top := frames[0].(map[string]any); len(frames) != 1 || top["line"] != 6.0 {
		t.Errorf("frames at the panic: %v", frames)
	}
	ok(t, c.request("continue", nil))
	if code := c.event("exited")["exitCode"]; code != 1.0 {
		t.Errorf("exit code %v", code)
	}
	if got := c.output("stdout"); got != "Point{ x: 2, y: 2 }\n" {
		t.Errorf("stdout: %q", got)
	}
	if got := c.output("stderr"); !strings.Contains(got, "panic: Point.shift: dx is negative") {
		t.Errorf("stderr: %q", got)
	}
}
