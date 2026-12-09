package dap

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"ant-lang.org/internal/frame"
)

// client drives a Serve over pipes, as an editor would.
type client struct {
	t      *testing.T
	w      io.Writer
	msgs   chan map[string]any
	seq    int
	events []map[string]any // events read while waiting for something else
	status chan int
}

func newClient(t *testing.T) *client { return newClientFS(t, nil) }

// newClientFS drives a ServeFS on fsys, or on the operating system's files when it is nil.
func newClientFS(t *testing.T, fsys fs.FS) *client {
	t.Helper()
	return newClientWith(t, func(ctx context.Context, in io.Reader, out io.Writer) int {
		return ServeFS(ctx, fsys, in, out, io.Discard)
	})
}

// newClientWith drives the server that serve runs.
func newClientWith(t *testing.T, serve func(ctx context.Context, in io.Reader, out io.Writer) int) *client {
	t.Helper()
	wd, _ := os.Getwd()
	t.Cleanup(func() { os.Chdir(wd) }) // launch changes the working directory
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := &client{t: t, w: inW, msgs: make(chan map[string]any, 100), status: make(chan int, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		c.status <- serve(ctx, inR, outW)
		outW.Close()
	}()
	go func() {
		r := bufio.NewReader(outR)
		for {
			body, err := frame.Read(r)
			if err != nil {
				close(c.msgs)
				return
			}
			var m map[string]any
			json.Unmarshal(body, &m)
			c.msgs <- m
		}
	}()
	return c
}

func (c *client) next() map[string]any {
	c.t.Helper()
	select {
	case m, ok := <-c.msgs:
		if !ok {
			c.t.Fatal("the adapter closed the connection")
		}
		return m
	case <-time.After(5 * time.Second):
		c.t.Fatal("no message from the adapter")
	}
	return nil
}

// request sends a request and returns its response, keeping the events that come before it.
func (c *client) request(command string, args any) map[string]any {
	c.t.Helper()
	c.seq++
	body, _ := json.Marshal(map[string]any{"seq": c.seq, "type": "request", "command": command, "arguments": args})
	if err := frame.Write(c.w, body); err != nil {
		c.t.Fatal(err)
	}
	for {
		m := c.next()
		if m["type"] == "response" && int(m["request_seq"].(float64)) == c.seq {
			return m
		}
		c.events = append(c.events, m)
	}
}

// event waits for the event name, returning its body.
func (c *client) event(name string) map[string]any {
	c.t.Helper()
	for i, e := range c.events {
		if e["event"] == name {
			c.events = append(c.events[:i:i], c.events[i+1:]...)
			body, _ := e["body"].(map[string]any)
			return body
		}
	}
	for {
		m := c.next()
		if m["type"] == "event" && m["event"] == name {
			body, _ := m["body"].(map[string]any)
			return body
		}
		c.events = append(c.events, m)
	}
}

// output is every output event's text so far, of the category.
func (c *client) output(category string) string {
	var sb strings.Builder
	for _, e := range c.events {
		if b, ok := e["body"].(map[string]any); ok && e["event"] == "output" && b["category"] == category {
			sb.WriteString(b["output"].(string))
		}
	}
	return sb.String()
}

func body(m map[string]any) map[string]any {
	b, _ := m["body"].(map[string]any)
	return b
}

func ok(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	if m["success"] != true {
		t.Fatalf("%s failed: %v", m["command"], m["message"])
	}
	return body(m)
}

func write(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestSession(t *testing.T) {
	dir := write(t, map[string]string{
		"main.ant": `import "./lib.ant" { double }

type Point = { x: int, y: int }

var p = Point { x: 1, y: 2 }
var xs = [10, 20, 30]
println("before")
var d = double(len(xs))
println(d)
`,
		"lib.ant": `export func double(n: int): int {
  var r = n * 2
  return r
}
`,
	})
	main := filepath.Join(dir, "main.ant")
	lib := filepath.Join(dir, "lib.ant")
	c := newClient(t)
	caps := ok(t, c.request("initialize", map[string]any{"adapterID": "ant"}))
	if caps["supportsConfigurationDoneRequest"] != true {
		t.Errorf("capabilities: %v", caps)
	}
	ok(t, c.request("launch", map[string]any{"program": main}))
	c.event("initialized")
	bps := ok(t, c.request("setBreakpoints", map[string]any{
		"source":      map[string]any{"path": lib},
		"breakpoints": []map[string]any{{"line": 2}, {"line": 4}},
	}))["breakpoints"].([]any)
	if b := bps[0].(map[string]any); b["verified"] != true || b["line"] != 2.0 {
		t.Errorf("breakpoint on line 2: %v", b)
	}
	if b := bps[1].(map[string]any); b["verified"] != false {
		t.Errorf("breakpoint past the body: %v", b)
	}
	ok(t, c.request("setExceptionBreakpoints", map[string]any{"filters": []string{"uncaught"}}))
	ok(t, c.request("configurationDone", nil))

	stop := c.event("stopped")
	if stop["reason"] != "breakpoint" || stop["allThreadsStopped"] != true {
		t.Fatalf("stopped: %v", stop)
	}
	if got := c.output("stdout"); got != "before\n" {
		t.Errorf("output before the stop: %q", got)
	}
	tid := stop["threadId"]
	frames := ok(t, c.request("stackTrace", map[string]any{"threadId": tid}))["stackFrames"].([]any)
	top := frames[0].(map[string]any)
	if top["name"] != "double" || top["line"] != 2.0 || top["source"].(map[string]any)["path"] != lib {
		t.Fatalf("top frame: %v", top)
	}
	if caller := frames[1].(map[string]any); caller["line"] != 8.0 {
		t.Errorf("caller frame: %v", caller)
	}

	scopes := ok(t, c.request("scopes", map[string]any{"frameId": top["id"]}))["scopes"].([]any)
	locals := scopes[0].(map[string]any)
	vars := ok(t, c.request("variables", map[string]any{"variablesReference": locals["variablesReference"]}))["variables"].([]any)
	if len(vars) != 1 || vars[0].(map[string]any)["name"] != "n" || vars[0].(map[string]any)["value"] != "3" {
		t.Errorf("locals of double: %v", vars)
	}

	// The caller's module scope expands a record and an array.
	caller := frames[1].(map[string]any)
	scopes = ok(t, c.request("scopes", map[string]any{"frameId": caller["id"]}))["scopes"].([]any)
	var module map[string]any
	for _, s := range scopes {
		if s.(map[string]any)["name"] == "Module" {
			module = s.(map[string]any)
		}
	}
	if module == nil {
		t.Fatalf("no Module scope: %v", scopes)
	}
	vars = ok(t, c.request("variables", map[string]any{"variablesReference": module["variablesReference"]}))["variables"].([]any)
	byName := map[string]map[string]any{}
	for _, v := range vars {
		byName[v.(map[string]any)["name"].(string)] = v.(map[string]any)
	}
	if p := byName["p"]; p == nil || p["type"] != "Point" || p["value"] != "Point{ x: 1, y: 2 }" {
		t.Errorf("p: %v", p)
	}
	if _, ok := byName["d"]; ok {
		t.Errorf("d is shown before its initializer ran: %v", vars)
	}
	xs := byName["xs"]
	if xs == nil || xs["indexedVariables"] != 3.0 {
		t.Fatalf("xs: %v", xs)
	}
	elems := ok(t, c.request("variables", map[string]any{"variablesReference": xs["variablesReference"], "start": 1, "count": 2}))["variables"].([]any)
	if len(elems) != 2 || elems[0].(map[string]any)["name"] != "[1]" || elems[1].(map[string]any)["value"] != "30" {
		t.Errorf("xs[1:3]: %v", elems)
	}
	if elems := ok(t, c.request("variables", map[string]any{"variablesReference": xs["variablesReference"], "start": -2, "count": -1}))["variables"].([]any); len(elems) != 3 {
		t.Errorf("xs from -2: %v", elems)
	}

	ok(t, c.request("next", map[string]any{"threadId": tid}))
	if stop := c.event("stopped"); stop["reason"] != "step" {
		t.Fatalf("after next: %v", stop)
	}
	ok(t, c.request("continue", map[string]any{"threadId": tid}))
	if code := c.event("exited")["exitCode"]; code != 0.0 {
		t.Errorf("exit code %v", code)
	}
	c.event("terminated")
	if got := c.output("stdout"); got != "before\n6\n" {
		t.Errorf("output: %q", got)
	}
	ok(t, c.request("disconnect", nil))
	if s := <-c.status; s != 0 {
		t.Errorf("status %d", s)
	}
}

func TestServeEndsWithStatus0WhenTheClientClosesAfterTerminated(t *testing.T) {
	dir := t.TempDir()
	main := filepath.Join(dir, "main.ant")
	os.WriteFile(main, []byte("println(1)\n"), 0o644)
	c := newClient(t)
	ok(t, c.request("initialize", map[string]any{"adapterID": "ant"}))
	ok(t, c.request("launch", map[string]any{"program": main}))
	c.event("initialized")
	ok(t, c.request("configurationDone", nil))
	c.event("terminated")
	c.w.(io.Closer).Close() // as nvim-dap does: no disconnect after terminated
	if s := <-c.status; s != 0 {
		t.Errorf("status %d, want 0", s)
	}
}

func TestPanicStopAndExitCode(t *testing.T) {
	dir := write(t, map[string]string{"main.ant": `var xs = [1]
println(xs[3])
`})
	c := newClient(t)
	ok(t, c.request("initialize", nil))
	ok(t, c.request("launch", map[string]any{"program": filepath.Join(dir, "main.ant")}))
	ok(t, c.request("configurationDone", nil))
	stop := c.event("stopped")
	if stop["reason"] != "exception" {
		t.Fatalf("stopped: %v", stop)
	}
	info := ok(t, c.request("exceptionInfo", map[string]any{"threadId": stop["threadId"]}))
	if !strings.Contains(info["description"].(string), "out of range") {
		t.Errorf("exceptionInfo: %v", info)
	}
	ok(t, c.request("continue", nil))
	if code := c.event("exited")["exitCode"]; code != 1.0 {
		t.Errorf("exit code %v", code)
	}
	if !strings.Contains(c.output("stderr"), "panic: index 3 out of range") {
		t.Errorf("stderr: %q", c.output("stderr"))
	}
}

func TestLaunchErrorsAndStdin(t *testing.T) {
	dir := write(t, map[string]string{
		"bad.ant":  "var = 1\n",
		"echo.ant": "println(File.readAll(Os.stdin()))\nprintln(Os.args())\n",
		"in.txt":   "hello",
	})
	c := newClient(t)
	ok(t, c.request("initialize", nil))
	if r := c.request("launch", map[string]any{"program": filepath.Join(dir, "bad.ant")}); r["success"] != false {
		t.Errorf("a program with a syntax error launched: %v", r)
	}

	c = newClient(t)
	ok(t, c.request("initialize", nil))
	ok(t, c.request("launch", map[string]any{"program": "echo.ant", "cwd": dir, "stdin": "in.txt", "args": []string{"a"}}))
	ok(t, c.request("configurationDone", nil))
	c.event("terminated")
	if got := c.output("stdout"); !strings.Contains(got, `"hello"`) {
		t.Errorf("stdout: %q", got)
	}
	if got := c.output("stdout"); !strings.Contains(got, `["a"]`) {
		t.Errorf("args: %q", got)
	}
}

func TestEvaluateAndLogpoints(t *testing.T) {
	dir := write(t, map[string]string{"main.ant": `var xs = [1, 2, 3]
var sum = 0
for x in xs {
  sum += x
}
println(sum)
`})
	main := filepath.Join(dir, "main.ant")
	c := newClient(t)
	caps := ok(t, c.request("initialize", nil))
	for _, k := range []string{"supportsEvaluateForHovers", "supportsConditionalBreakpoints", "supportsHitConditionalBreakpoints", "supportsLogPoints"} {
		if caps[k] != true {
			t.Errorf("%s: %v", k, caps[k])
		}
	}
	ok(t, c.request("launch", map[string]any{"program": main}))
	bps := ok(t, c.request("setBreakpoints", map[string]any{
		"source": map[string]any{"path": main},
		"breakpoints": []map[string]any{
			{"line": 4, "logMessage": "x is {x}"},
			{"line": 6, "condition": "sum > 5"},
			{"line": 2, "hitCondition": "sometimes"},
		},
	}))["breakpoints"].([]any)
	if b := bps[2].(map[string]any); b["verified"] != false || !strings.Contains(b["message"].(string), "hit condition") {
		t.Errorf("a bad hit condition: %v", b)
	}
	ok(t, c.request("configurationDone", nil))
	stop := c.event("stopped")
	if got := c.output("console"); got != "x is 1\nx is 2\nx is 3\n" {
		t.Errorf("logpoint output %q", got)
	}
	frame := ok(t, c.request("stackTrace", map[string]any{"threadId": stop["threadId"]}))["stackFrames"].([]any)[0].(map[string]any)
	res := ok(t, c.request("evaluate", map[string]any{"expression": "xs | Array.map({ x * sum })", "frameId": frame["id"], "context": "repl"}))
	if res["result"] != "[6, 12, 18]" || res["indexedVariables"] != 3.0 {
		t.Errorf("evaluate: %v", res)
	}
	if r := c.request("evaluate", map[string]any{"expression": "len(xs)", "frameId": frame["id"], "context": "hover"}); r["success"] != false {
		t.Errorf("hover called a function: %v", r)
	}
	if res := ok(t, c.request("evaluate", map[string]any{"expression": "sum", "frameId": frame["id"], "context": "hover"})); res["result"] != "6" {
		t.Errorf("hover: %v", res)
	}
	ok(t, c.request("continue", nil))
	c.event("terminated")
}

func TestSetVariableAndFunctionBreakpoints(t *testing.T) {
	dir := write(t, map[string]string{"main.ant": `type Point = { x: int, y: int }

func Point.sum(p: Point): int {
  var s = p.x + p.y
  return s
}

var p = Point { x: 1, y: 2 }
var scores = Map{ "ada": 1 }
var n = 10
let limit = 0
println(Point.sum(p) + n + scores["ada"] + limit)
`})
	main := filepath.Join(dir, "main.ant")
	c := newClient(t)
	caps := ok(t, c.request("initialize", nil))
	if caps["supportsSetVariable"] != true || caps["supportsFunctionBreakpoints"] != true {
		t.Errorf("capabilities: %v", caps)
	}
	ok(t, c.request("launch", map[string]any{"program": main}))
	fbs := ok(t, c.request("setFunctionBreakpoints", map[string]any{"breakpoints": []map[string]any{{"name": "Point.sum"}, {"name": "nothing"}}}))["breakpoints"].([]any)
	if b := fbs[0].(map[string]any); b["verified"] != true || b["line"] != 4.0 {
		t.Errorf("Point.sum: %v", b)
	}
	if b := fbs[1].(map[string]any); b["verified"] != false {
		t.Errorf("nothing: %v", b)
	}
	ok(t, c.request("configurationDone", nil))
	stop := c.event("stopped")
	if stop["reason"] != "function breakpoint" {
		t.Fatalf("stopped: %v", stop)
	}
	frames := ok(t, c.request("stackTrace", map[string]any{"threadId": stop["threadId"]}))["stackFrames"].([]any)
	scope := func(frame any, name string) float64 {
		for _, sc := range ok(t, c.request("scopes", map[string]any{"frameId": frame}))["scopes"].([]any) {
			if sc.(map[string]any)["name"] == name {
				return sc.(map[string]any)["variablesReference"].(float64)
			}
		}
		t.Fatalf("no %s scope", name)
		return 0
	}
	vars := func(ref any) map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, v := range ok(t, c.request("variables", map[string]any{"variablesReference": ref}))["variables"].([]any) {
			out[v.(map[string]any)["name"].(string)] = v.(map[string]any)
		}
		return out
	}
	locals := scope(frames[0].(map[string]any)["id"], "Locals")
	// a field of the parameter, which the caller's p shares
	pRef := vars(locals)["p"]["variablesReference"]
	if r := ok(t, c.request("setVariable", map[string]any{"variablesReference": pRef, "name": "y", "value": "p.x * 100"})); r["value"] != "100" {
		t.Errorf("p.y: %v", r)
	}
	// a parameter and a let are listed read-only and cannot be set
	readOnly := func(v map[string]any) bool {
		hint, _ := v["presentationHint"].(map[string]any)
		attrs, _ := hint["attributes"].([]any)
		return len(attrs) == 1 && attrs[0] == "readOnly"
	}
	if v := vars(locals); !readOnly(v["p"]) || readOnly(v["s"]) {
		t.Errorf("parameter p and var s: %v, %v", v["p"], v["s"])
	}
	if r := c.request("setVariable", map[string]any{"variablesReference": locals, "name": "p", "value": "p"}); r["success"] != false {
		t.Errorf("set the parameter p: %v", r)
	}
	module := scope(frames[1].(map[string]any)["id"], "Module")
	if v := vars(module); !readOnly(v["limit"]) || readOnly(v["n"]) {
		t.Errorf("let limit and var n: %v, %v", v["limit"], v["n"])
	}
	if r := c.request("setVariable", map[string]any{"variablesReference": module, "name": "limit", "value": "1"}); r["success"] != false {
		t.Errorf("set the let limit: %v", r)
	}
	if r := ok(t, c.request("setVariable", map[string]any{"variablesReference": module, "name": "n", "value": "n + 1"})); r["value"] != "11" {
		t.Errorf("n: %v", r)
	}
	scoresRef := vars(module)["scores"]["variablesReference"]
	ok(t, c.request("setVariable", map[string]any{"variablesReference": scoresRef, "name": "ada", "value": "5"}))
	if r := c.request("setVariable", map[string]any{"variablesReference": module, "name": "n", "value": "nope"}); r["success"] != false {
		t.Errorf("an expression that fails set n: %v", r)
	}
	ok(t, c.request("continue", nil))
	c.event("terminated")
	// sum is 1 + 100, then n is 11 and scores["ada"] is 5
	if got := c.output("stdout"); got != "117\n" {
		t.Errorf("output %q", got)
	}
}

func TestLaunchRelativeProgram(t *testing.T) {
	// Os.program is the resolved path, which still names the program once the adapter has moved
	// into its directory.
	dir := write(t, map[string]string{"main.ant": "println(1)\nprintln(Path.isAbs(Os.program()) && File.exists(Os.program()))\n"})
	parent := filepath.Dir(dir)
	rel := filepath.Join(filepath.Base(dir), "main.ant")
	wd, _ := os.Getwd()
	if err := os.Chdir(parent); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(wd) })
	c := newClient(t)
	ok(t, c.request("initialize", nil))
	ok(t, c.request("launch", map[string]any{"program": rel})) // relative to the adapter's directory, with no cwd
	ok(t, c.request("configurationDone", nil))
	c.event("terminated")
	if got := c.output("stdout"); got != "1\ntrue\n" {
		t.Errorf("stdout: %q", got)
	}
}

func TestSequenceBodyFrameIsInTheLoopsModule(t *testing.T) {
	dir := write(t, map[string]string{
		"main.ant": `import "./lib.ant" { count }

var seen = 0
for n in count {
  seen += n
  note(n)
}
println(seen)

func note(n: int) {
  if n > 1 { println("two") }
}
`,
		"lib.ant": `export func count(yield: func(int): bool) {
  for i in [1, 2] {
    if !yield(i) { return }
  }
}
`,
	})
	main := filepath.Join(dir, "main.ant")
	c := newClient(t)
	ok(t, c.request("initialize", nil))
	ok(t, c.request("launch", map[string]any{"program": main}))
	ok(t, c.request("setBreakpoints", map[string]any{"source": map[string]any{"path": main}, "breakpoints": []map[string]any{{"line": 5}}}))
	ok(t, c.request("configurationDone", nil))
	stop := c.event("stopped")
	frames := ok(t, c.request("stackTrace", map[string]any{"threadId": stop["threadId"]}))["stackFrames"].([]any)
	top := frames[0].(map[string]any)
	if top["name"] != "count" || top["line"] != 5.0 || top["source"].(map[string]any)["path"] != main {
		t.Errorf("the body's frame: %v", top)
	}
	// a call in the body: the sequence's frame below it is at the call, in the loop's module
	ok(t, c.request("setBreakpoints", map[string]any{"source": map[string]any{"path": main}, "breakpoints": []map[string]any{{"line": 11}}}))
	ok(t, c.request("continue", nil))
	stop = c.event("stopped")
	frames = ok(t, c.request("stackTrace", map[string]any{"threadId": stop["threadId"]}))["stackFrames"].([]any)
	if below := frames[1].(map[string]any); below["name"] != "count" || below["line"] != 6.0 || below["source"].(map[string]any)["path"] != main {
		t.Errorf("the frame below a call in the body: %v", below)
	}
	ok(t, c.request("setBreakpoints", map[string]any{"source": map[string]any{"path": main}, "breakpoints": []map[string]any{}}))
	ok(t, c.request("continue", nil))
	c.event("terminated")
	if got := c.output("stdout"); got != "two\n3\n" {
		t.Errorf("stdout: %q", got)
	}
}

func TestServeRejectsWhatIsNotARequestAndEndsWithStatus1(t *testing.T) {
	c := newClient(t)
	frame.Write(c.w, []byte("not json"))
	frame.Write(c.w, []byte(`{"seq": 1, "type": "event", "event": "x"}`))
	if r := c.request("nothing", nil); r["success"] != false || !strings.Contains(r["message"].(string), "does not serve") {
		t.Errorf("an unknown command: %v", r)
	}
	c.w.(io.Closer).Close() // the connection ends without disconnect
	if s := <-c.status; s != 1 {
		t.Errorf("status %d, want 1", s)
	}
}

func TestRequestsBeforeLaunchAndWhileRunning(t *testing.T) {
	dir := write(t, map[string]string{"main.ant": `var n = 0
while true {
  n += 1
}
`})
	main := filepath.Join(dir, "main.ant")
	c := newClient(t)
	ok(t, c.request("initialize", map[string]any{"linesStartAt1": false, "columnsStartAt1": false}))
	bps := ok(t, c.request("setBreakpoints", map[string]any{"source": map[string]any{"path": main}, "lines": []int{2}}))["breakpoints"].([]any)
	if b := bps[0].(map[string]any); b["verified"] != false || !strings.Contains(b["message"].(string), "not launched") {
		t.Errorf("a breakpoint before launch: %v", b)
	}
	if r := c.request("stackTrace", map[string]any{"threadId": 1}); r["success"] != false {
		t.Errorf("stackTrace before launch: %v", r)
	}
	if r := c.request("exceptionInfo", map[string]any{"threadId": 1}); r["success"] != false {
		t.Errorf("exceptionInfo before launch: %v", r)
	}
	if r := c.request("evaluate", map[string]any{"expression": "1", "frameId": 1}); r["success"] != false {
		t.Errorf("evaluate before launch: %v", r)
	}
	if threads := ok(t, c.request("threads", nil))["threads"].([]any); len(threads) != 0 {
		t.Errorf("threads before launch: %v", threads)
	}
	ok(t, c.request("setExceptionBreakpoints", map[string]any{"filters": []string{"uncaught", "all"}}))
	ok(t, c.request("terminate", nil)) // nothing to terminate yet

	if r := c.request("launch", map[string]any{"program": 7}); r["success"] != false {
		t.Errorf("launch with a malformed argument: %v", r)
	}
	if r := c.request("launch", map[string]any{}); r["success"] != false || !strings.Contains(r["message"].(string), "needs a program") {
		t.Errorf("launch without a program: %v", r)
	}
	if r := c.request("launch", map[string]any{"program": main, "stdin": filepath.Join(dir, "missing.txt")}); r["success"] != false {
		t.Errorf("launch with a missing stdin: %v", r)
	}
	if r := c.request("launch", map[string]any{"program": main, "cwd": filepath.Join(dir, "nowhere")}); r["success"] != false {
		t.Errorf("launch with a missing cwd: %v", r)
	}
	ok(t, c.request("launch", map[string]any{"program": main}))
	if r := c.request("launch", map[string]any{"program": main}); r["success"] != false || !strings.Contains(r["message"].(string), "already launched") {
		t.Errorf("a second launch: %v", r)
	}
	// lines and columns from 0: line 2 is the third line, the loop body
	bps = ok(t, c.request("setBreakpoints", map[string]any{"source": map[string]any{"path": main}, "lines": []int{2}}))["breakpoints"].([]any)
	if b := bps[0].(map[string]any); b["verified"] != true || b["line"] != 2.0 || b["column"] != 2.0 {
		t.Errorf("a breakpoint counted from 0: %v", b)
	}
	bps = ok(t, c.request("setBreakpoints", map[string]any{"source": map[string]any{"path": filepath.Join(dir, "other.ant")}, "lines": []int{0}}))["breakpoints"].([]any)
	if b := bps[0].(map[string]any); b["verified"] != false || !strings.Contains(b["message"].(string), "not a module") {
		t.Errorf("a breakpoint in another file: %v", b)
	}
	ok(t, c.request("configurationDone", nil))
	stop := c.event("stopped")
	frames := ok(t, c.request("stackTrace", map[string]any{"threadId": stop["threadId"], "startFrame": 0, "levels": 1}))["stackFrames"].([]any)
	if top := frames[0].(map[string]any); top["line"] != 2.0 {
		t.Errorf("a frame counted from 0: %v", top)
	}
	// negative paging is read as none
	if all := ok(t, c.request("stackTrace", map[string]any{"threadId": stop["threadId"], "startFrame": -1, "levels": -1}))["stackFrames"].([]any); len(all) != 1 {
		t.Errorf("stackTrace from frame -1: %v", all)
	}
	if r := c.request("scopes", map[string]any{"frameId": 99}); r["success"] != false {
		t.Errorf("scopes of no frame: %v", r)
	}
	if r := c.request("variables", map[string]any{"variablesReference": 99}); r["success"] != false {
		t.Errorf("variables of no reference: %v", r)
	}
	if r := c.request("setVariable", map[string]any{"variablesReference": 99, "name": "n", "value": "1"}); r["success"] != false {
		t.Errorf("setVariable of no reference: %v", r)
	}
	if r := c.request("exceptionInfo", map[string]any{"threadId": stop["threadId"]}); r["success"] != false {
		t.Errorf("exceptionInfo at a breakpoint: %v", r)
	}
	ok(t, c.request("setBreakpoints", map[string]any{"source": map[string]any{"path": main}, "breakpoints": []map[string]any{}}))
	ok(t, c.request("stepIn", map[string]any{"threadId": stop["threadId"]}))
	c.event("stopped")
	ok(t, c.request("stepOut", map[string]any{"threadId": stop["threadId"]})) // the module body has no caller: the program runs on
	time.Sleep(20 * time.Millisecond)
	if r := c.request("stackTrace", map[string]any{"threadId": 1}); r["success"] != false {
		t.Errorf("stackTrace while running: %v", r)
	}
	if threads := ok(t, c.request("threads", nil))["threads"].([]any); len(threads) != 1 {
		t.Errorf("threads while running: %v", threads)
	}
	ok(t, c.request("pause", map[string]any{"threadId": 1}))
	if stop := c.event("stopped"); stop["reason"] != "pause" {
		t.Errorf("after pause: %v", stop)
	}
	ok(t, c.request("terminate", nil)) // the first interrupt ends a program that did not ask for one
	if code := c.event("exited")["exitCode"]; code != 130.0 {
		t.Errorf("exit code after terminate: %v", code)
	}
	c.event("terminated")
	ok(t, c.request("disconnect", nil))
}

func TestVariablesOfEveryKind(t *testing.T) {
	dir := write(t, map[string]string{"main.ant": `type Id = int

var set = Set.of([3, 4])
var bytes = String.toBytes("hi")
var m = Map{ "k": [1] }
var id = Id(7)
var empty = []
var text = String.repeat("x", 300)
println(id)
`})
	main := filepath.Join(dir, "main.ant")
	c := newClient(t)
	ok(t, c.request("initialize", nil))
	ok(t, c.request("launch", map[string]any{"program": main}))
	// a blank line binds to the next stop point of the module body
	bps := ok(t, c.request("setBreakpoints", map[string]any{"source": map[string]any{"path": main}, "breakpoints": []map[string]any{{"line": 2}}}))["breakpoints"].([]any)
	if b := bps[0].(map[string]any); b["verified"] != true || b["line"] != 3.0 {
		t.Errorf("a breakpoint on a blank line: %v", b)
	}
	ok(t, c.request("setBreakpoints", map[string]any{"source": map[string]any{"path": main}, "breakpoints": []map[string]any{{"line": 9}}}))
	fbs := ok(t, c.request("setFunctionBreakpoints", map[string]any{"breakpoints": []map[string]any{{"name": "nothing", "condition": "1 +"}}}))["breakpoints"].([]any)
	if b := fbs[0].(map[string]any); b["verified"] != false {
		t.Errorf("a function breakpoint on nothing: %v", b)
	}
	ok(t, c.request("configurationDone", nil))
	stop := c.event("stopped")
	frame := ok(t, c.request("stackTrace", map[string]any{"threadId": stop["threadId"]}))["stackFrames"].([]any)[0].(map[string]any)
	scopes := ok(t, c.request("scopes", map[string]any{"frameId": frame["id"]}))["scopes"].([]any)
	vars := map[string]map[string]any{}
	for _, v := range ok(t, c.request("variables", map[string]any{"variablesReference": scopes[0].(map[string]any)["variablesReference"]}))["variables"].([]any) {
		vars[v.(map[string]any)["name"].(string)] = v.(map[string]any)
	}
	if v := vars["id"]; v["type"] != "Id" || v["value"] != "Id(7)" {
		t.Errorf("id: %v", v)
	}
	if v := vars["empty"]; v["variablesReference"] != 0.0 {
		t.Errorf("an empty array expands: %v", v)
	}
	if v := vars["text"]; len([]rune(v["value"].(string))) != maxValue+1 {
		t.Errorf("a long string is not cut: %d runes", len([]rune(v["value"].(string))))
	}
	readOnly := func(v map[string]any) bool {
		hint, _ := v["presentationHint"].(map[string]any)
		attrs, _ := hint["attributes"].([]any)
		return len(attrs) == 1 && attrs[0] == "readOnly"
	}
	for name, typ := range map[string]string{"set": "set", "bytes": "Bytes"} {
		v := vars[name]
		if v["type"] != typ || v["indexedVariables"] != 2.0 {
			t.Fatalf("%s: %v", name, v)
		}
		members := ok(t, c.request("variables", map[string]any{"variablesReference": v["variablesReference"], "start": 1, "count": 5}))["variables"].([]any)
		if len(members) != 1 || members[0].(map[string]any)["name"] != "[1]" || !readOnly(members[0].(map[string]any)) {
			t.Errorf("%s[1:]: %v", name, members)
		}
		if r := c.request("setVariable", map[string]any{"variablesReference": v["variablesReference"], "name": "[1]", "value": "9"}); r["success"] != false {
			t.Errorf("a member of %s was set: %v", name, r)
		}
	}
	entries := ok(t, c.request("variables", map[string]any{"variablesReference": vars["m"]["variablesReference"]}))["variables"].([]any)
	if e := entries[0].(map[string]any); e["name"] != "k" || e["value"] != "[1]" || readOnly(e) {
		t.Errorf("the map's entry: %v", entries)
	}
	ok(t, c.request("continue", nil))
	c.event("terminated")
}

func TestLaunchDeclarationFile(t *testing.T) {
	dir := write(t, map[string]string{"lib.d.ant": "func double(n: int): int\n"})
	c := newClient(t)
	ok(t, c.request("initialize", nil))
	r := c.request("launch", map[string]any{"program": filepath.Join(dir, "lib.d.ant")})
	if r["success"] != false || !strings.Contains(r["message"].(string), "declaration file") {
		t.Errorf("a declaration file launched: %v", r)
	}
}

func TestLaunchTest(t *testing.T) {
	dir := write(t, map[string]string{
		"calc.ant": `func double(n: int): int {
  n * 2
}
`,
		"calc_test.ant": `import "./calc.ant" { double }

test "double" {
  for n in [1, 2] {
    test "${n}" {
      var d = double(n)
      assert(d == n * 3)
    }
  }
}

test "other" {
  println("not run")
}
`,
	})
	c := newClient(t)
	ok(t, c.request("initialize", nil))
	ok(t, c.request("launch", map[string]any{"program": filepath.Join(dir, "calc_test.ant"), "test": "^double$/^2$"}))
	ok(t, c.request("setBreakpoints", map[string]any{
		"source":      map[string]any{"path": filepath.Join(dir, "calc_test.ant")},
		"breakpoints": []map[string]any{{"line": 7}},
	}))
	ok(t, c.request("configurationDone", nil))
	stop := c.event("stopped")
	if stop["reason"] != "breakpoint" {
		t.Fatalf("stopped: %v", stop)
	}
	frames := ok(t, c.request("stackTrace", map[string]any{"threadId": stop["threadId"]}))["stackFrames"].([]any)
	if top := frames[0].(map[string]any); top["name"] != `test "2"` || top["line"] != 7.0 {
		t.Errorf("top frame: %v", top)
	}
	ok(t, c.request("continue", nil))
	// the panic that fails a test is not caught by the program, so the debugger stops at it
	if stop := c.event("stopped"); stop["reason"] != "exception" {
		t.Fatalf("stopped: %v", stop)
	}
	ok(t, c.request("continue", nil))

	if code := c.event("exited")["exitCode"]; code != 1.0 {
		t.Errorf("exit code %v", code)
	}
	if out := c.output("stderr"); !strings.Contains(out, "--- FAIL: calc_test.ant: double/2") || !strings.Contains(out, "assertion failed: d == n * 3 (4 == 6)") {
		t.Errorf("stderr: %q", out)
	}
	if out := c.output("console"); strings.Contains(out, "other") || strings.Contains(out, "double/1") {
		t.Errorf("console ran a test -run leaves out: %q", out)
	}
}

func TestPauseInADefaultIsAtTheCall(t *testing.T) {
	for name, src := range map[string]string{
		"parameter": `var ch: Channel[int] = Channel.new()
func f(x: int | null = Channel.receive(ch)) {
  println(x)
}
f()
`,
		"field": `var ch: Channel[int] = Channel.new()
type R = { v: int | null = Channel.receive(ch) }

var r = R {}
`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := write(t, map[string]string{"main.ant": src})
			main := filepath.Join(dir, "main.ant")
			c := newClient(t)
			ok(t, c.request("initialize", nil))
			ok(t, c.request("launch", map[string]any{"program": main}))
			ok(t, c.request("configurationDone", nil))
			time.Sleep(50 * time.Millisecond)
			ok(t, c.request("pause", map[string]any{"threadId": 1}))
			c.event("stopped")
			frames := ok(t, c.request("stackTrace", map[string]any{"threadId": 1}))["stackFrames"].([]any)
			if top := frames[0].(map[string]any); top["line"] != 2.0 {
				t.Errorf("the frame running the default: %v", top)
			}
			if caller := frames[1].(map[string]any); caller["line"] != map[string]float64{"parameter": 5, "field": 4}[name] {
				t.Errorf("the caller: %v", caller)
			}
			ok(t, c.request("disconnect", nil))
		})
	}
}

// takeEvent removes and returns the event name read so far, or nil.
func (c *client) takeEvent(name string) map[string]any {
	for i, e := range c.events {
		if e["event"] == name {
			c.events = append(c.events[:i:i], c.events[i+1:]...)
			return e
		}
	}
	return nil
}

func TestPauseThenContinueAtOnce(t *testing.T) {
	dir := write(t, map[string]string{"main.ant": `var n = 0
while true {
  n += 1
}
`})
	main := filepath.Join(dir, "main.ant")
	c := newClient(t)
	ok(t, c.request("initialize", nil))
	ok(t, c.request("launch", map[string]any{"program": main}))
	ok(t, c.request("configurationDone", nil))
	c.event("thread") // the main goroutine has started
	for i := 0; i < 200; i++ {
		ok(t, c.request("pause", map[string]any{"threadId": 1}))
		ok(t, c.request("continue", map[string]any{"threadId": 1}))
		if c.takeEvent("stopped") != nil {
			continue // the continue resumed the reported stop
		}
		// The continue came before the stop was reported, so it did nothing: the program is
		// stopped once it is.
		c.event("stopped")
		if r := c.request("stackTrace", map[string]any{"threadId": 1}); r["success"] != true {
			t.Fatalf("iteration %d: stackTrace after a stopped event: %v", i, r)
		}
		ok(t, c.request("continue", map[string]any{"threadId": 1}))
		if c.takeEvent("stopped") != nil {
			t.Fatalf("iteration %d: a stopped event after the continue", i)
		}
	}
	time.Sleep(20 * time.Millisecond)
	if r := c.request("stackTrace", map[string]any{"threadId": 1}); r["success"] != false {
		t.Errorf("stackTrace while running: %v", r)
	}
	if c.takeEvent("stopped") != nil {
		t.Errorf("a stopped event while running")
	}
	ok(t, c.request("disconnect", nil))
}

func TestSecondTerminateExitsAsAnInterrupt(t *testing.T) {
	dir := write(t, map[string]string{"main.ant": `var stop = Os.interrupt()
var n = 0
while true {
  n += 1
}
`})
	main := filepath.Join(dir, "main.ant")
	c := newClient(t)
	ok(t, c.request("initialize", nil))
	ok(t, c.request("launch", map[string]any{"program": main}))
	ok(t, c.request("configurationDone", nil))
	time.Sleep(20 * time.Millisecond)
	ok(t, c.request("terminate", nil)) // the program asked for the first and runs on
	time.Sleep(20 * time.Millisecond)
	ok(t, c.request("terminate", nil))
	if code := c.event("exited")["exitCode"]; code != 130.0 {
		t.Errorf("exit code after a second terminate: %v, want 130 as ant run", code)
	}
	c.event("terminated")
	ok(t, c.request("disconnect", nil))
}

func TestBreakpointInABodyWithNoStatement(t *testing.T) {
	dir := write(t, map[string]string{"main.ant": `func empty() {
  // nothing
}
var f = func() {
}
println(1)
`})
	main := filepath.Join(dir, "main.ant")
	c := newClient(t)
	ok(t, c.request("initialize", nil))
	ok(t, c.request("launch", map[string]any{"program": main}))
	bps := ok(t, c.request("setBreakpoints", map[string]any{"source": map[string]any{"path": main}, "lines": []int{2, 5, 4}}))["breakpoints"].([]any)
	for i, want := range []any{false, false, true} {
		if b := bps[i].(map[string]any); b["verified"] != want {
			t.Errorf("breakpoint %d: %v", i, b)
		}
	}
	ok(t, c.request("disconnect", nil))
}

func TestPauseWhenNothingRuns(t *testing.T) {
	dir := write(t, map[string]string{"main.ant": "println(1)\n"})
	main := filepath.Join(dir, "main.ant")
	c := newClient(t)
	ok(t, c.request("initialize", nil))
	ok(t, c.request("launch", map[string]any{"program": main}))
	ok(t, c.request("pause", map[string]any{"threadId": 1})) // before configurationDone
	time.Sleep(20 * time.Millisecond)
	ok(t, c.request("configurationDone", nil))
	c.event("terminated")
	ok(t, c.request("pause", map[string]any{"threadId": 1})) // after terminated
	time.Sleep(20 * time.Millisecond)
	ok(t, c.request("threads", nil))
	if e := c.takeEvent("stopped"); e != nil {
		t.Errorf("a stopped event: %v", e)
	}
	ok(t, c.request("disconnect", nil))
}

// A program in a file system: its modules, the sources of breakpoints and of frames are paths
// in it, and nothing reads the operating system's files or environment.
func TestSessionFS(t *testing.T) {
	t.Setenv("ANT_DAP_FS", "host")
	fsys := fstest.MapFS{
		"app/main.ant": {Data: []byte(`import "./lib/math.ant" { double }

var total = 0
for i in [1, 2] {
  total = total + double(i)
}
println("${total} ${Os.env("ANT_DAP_FS") ?? "unset"} ${Os.env("WHO") ?? ""}")
`)},
		"app/lib/math.ant": {Data: []byte(`export func double(n: int): int {
  return n * 2
}
`)},
	}
	c := newClientFS(t, fsys)
	ok(t, c.request("initialize", map[string]any{"adapterID": "ant"}))
	ok(t, c.request("launch", map[string]any{"program": "/app/main.ant", "env": map[string]string{"WHO": "ada"}}))
	c.event("initialized")
	bps := ok(t, c.request("setBreakpoints", map[string]any{
		"source":      map[string]any{"path": "/app/lib/math.ant"},
		"breakpoints": []map[string]any{{"line": 2}},
	}))["breakpoints"].([]any)
	if b := bps[0].(map[string]any); b["verified"] != true {
		t.Fatalf("breakpoint in an imported module: %v", b)
	}
	ok(t, c.request("configurationDone", nil))

	for _, want := range []string{"0", "2"} {
		stop := c.event("stopped")
		frames := ok(t, c.request("stackTrace", map[string]any{"threadId": stop["threadId"]}))["stackFrames"].([]any)
		top, caller := frames[0].(map[string]any), frames[1].(map[string]any)
		if top["name"] != "double" || top["source"].(map[string]any)["path"] != "app/lib/math.ant" {
			t.Fatalf("top frame: %v", top)
		}
		if caller["line"] != 5.0 || caller["source"].(map[string]any)["path"] != "app/main.ant" {
			t.Fatalf("caller frame: %v", caller)
		}
		scopes := ok(t, c.request("scopes", map[string]any{"frameId": caller["id"]}))["scopes"].([]any)
		var module map[string]any
		for _, sc := range scopes {
			if sc := sc.(map[string]any); sc["name"] == "Module" {
				module = sc
			}
		}
		if module == nil {
			t.Fatalf("no Module scope: %v", scopes)
		}
		vars := ok(t, c.request("variables", map[string]any{"variablesReference": module["variablesReference"]}))["variables"].([]any)
		if v := vars[0].(map[string]any); v["name"] != "total" || v["value"] != want {
			t.Fatalf("total: %v, want %s", v, want)
		}
		ok(t, c.request("continue", map[string]any{"threadId": stop["threadId"]}))
	}
	if code := c.event("exited")["exitCode"]; code != 0.0 {
		t.Errorf("exit code: %v", code)
	}
	c.event("terminated")
	if got := c.output("stdout"); got != "6 unset ada\n" {
		t.Errorf("output: %q", got)
	}
}

// TestServeFSVendored launches a program of a project whose packages are in its ant.vendor, in an
// fs.FS, as the online editor gives one: the package loads, and nothing is fetched.
func TestServeFSVendored(t *testing.T) {
	c := newClientFS(t, os.DirFS(filepath.Join("..", "..", "testdata", "vendored")))
	ok(t, c.request("initialize", map[string]any{"adapterID": "ant"}))
	ok(t, c.request("launch", map[string]any{"program": "/app/main.ant"}))
	c.event("initialized")
	ok(t, c.request("configurationDone", nil))
	if code := c.event("exited")["exitCode"]; code != 0.0 {
		t.Errorf("exit code: %v", code)
	}
	c.event("terminated")
	if got := c.output("stdout"); got != "hello, embed\n" {
		t.Errorf("output: %q", got)
	}
}
