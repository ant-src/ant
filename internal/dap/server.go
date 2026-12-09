// Package dap is ant dap, the debug adapter: it serves the Debug Adapter Protocol
// on a stream and runs one program under the interpreter's debugger, in its own process.
package dap

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ant-lang.org/ast"
	"ant-lang.org/internal/batch"
	"ant-lang.org/internal/builtin"
	"ant-lang.org/internal/frame"
	"ant-lang.org/internal/interp"
	"ant-lang.org/internal/lib"
	"ant-lang.org/internal/loader"
	"ant-lang.org/internal/pkg/project"
	"ant-lang.org/parser"
)

// Serve serves one debug session on in and out until the client disconnects, logging to log.
// It returns the command's exit status.
func Serve(ctx context.Context, in io.Reader, out, log io.Writer) int {
	return ServeFS(ctx, nil, in, out, log)
}

// ServeFS is Serve for a program whose modules are in fsys instead of the operating system's
// files, as where there are none, on js/wasm: the program, the sources of breakpoints and the
// stdin file are then paths in fsys, with or without a leading slash, and the environment is
// the launch's env alone. A program there imports packages from the ant.vendor beside its
// project file in fsys, and nothing is fetched (spec/packages.md section 10). A nil fsys is the
// operating system.
func ServeFS(ctx context.Context, fsys fs.FS, in io.Reader, out, log io.Writer) int {
	var packages loader.Packages
	if fsys != nil {
		packages = project.NewFS(fsys)
	}
	return serve(ctx, fsys, packages, nil, in, out, log)
}

// ServePackages is Serve for programs that import packages, which are found through packages
// and fetched when the store lacks them (spec/packages.md section 5), and the built-in packages
// of the host, builtins (section 12).
func ServePackages(ctx context.Context, packages loader.Packages, builtins []builtin.Package, in io.Reader, out, log io.Writer) int {
	return serve(ctx, nil, packages, builtins, in, out, log)
}

func serve(ctx context.Context, fsys fs.FS, packages loader.Packages, builtins []builtin.Package, in io.Reader, out, log io.Writer) int {
	s := &server{r: bufio.NewReader(in), w: out, log: log, fsys: fsys, packages: packages, builtins: builtins, lines1: true, cols1: true}
	s.out = batch.New(outputDelay, func(category string, p []byte) { s.sendOutput(category, string(p)) })
	s.ctx, s.cancel = context.WithCancel(ctx)
	defer s.cancel()
	for {
		body, err := frame.Read(s.r)
		if err != nil {
			if !errors.Is(err, frame.ErrClosed) {
				fmt.Fprintln(log, "ant dap:", err)
			}
			s.end()
			// a client may close the connection once the run has ended, without disconnect
			if errors.Is(err, frame.ErrClosed) && s.ended.Load() {
				return 0
			}
			return 1
		}
		var req request
		if err := json.Unmarshal(body, &req); err != nil || req.Type != "request" {
			fmt.Fprintln(log, "ant dap: not a request:", string(body))
			continue
		}
		if s.serve(&req) {
			return 0
		}
	}
}

type request struct {
	Seq       int             `json:"seq"`
	Type      string          `json:"type"`
	Command   string          `json:"command"`
	Arguments json.RawMessage `json:"arguments"`
}

type server struct {
	r   *bufio.Reader
	w   io.Writer
	log io.Writer
	out *batch.Writer // the program's standard output and error, sent in batches

	fsys fs.FS // where the program's modules are; nil is the operating system
	// packages finds the packages a program imports; nil loads none
	packages loader.Packages
	builtins []builtin.Package // the built-in packages of the host

	wmu sync.Mutex // one writer at a time
	seq int

	lines1, cols1 bool // the client counts lines and columns from 1

	ctx    context.Context
	cancel context.CancelFunc

	d    *interp.Debugger
	prog *loader.Program
	// tests is set when the program is a test file, whose tests the run runs;
	// testsFailed once one of them fails.
	tests       *interp.TestConfig
	testsFailed atomic.Bool
	cfg         interp.Config
	modules     map[string]*module // by absolute path
	interrupts  chan struct{}
	done        chan struct{} // closed when the run has ended
	ended       atomic.Bool   // the terminated event is sent
	started     bool

	// handles are the frames and variable containers of the current stop, reset on resume.
	hmu     sync.Mutex
	frames  []interp.StackFrame
	handles []handle
}

// module is one module of the program, with what positions and breakpoints need.
type module struct {
	file  *ast.File
	path  string // the module's path as the interpreter names it
	abs   string
	lines []string
	stops []interp.StopPoint
}

// ---- messages

func (s *server) send(v map[string]any) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.seq++
	v["seq"] = s.seq
	body, err := json.Marshal(v)
	if err != nil {
		fmt.Fprintln(s.log, "ant dap:", err)
		return
	}
	if err := frame.Write(s.w, body); err != nil {
		fmt.Fprintln(s.log, "ant dap:", err)
	}
}

func (s *server) reply(req *request, body any) {
	m := map[string]any{"type": "response", "request_seq": req.Seq, "command": req.Command, "success": true}
	if body != nil {
		m["body"] = body
	}
	s.send(m)
}

func (s *server) fail(req *request, msg string) {
	s.send(map[string]any{"type": "response", "request_seq": req.Seq, "command": req.Command, "success": false, "message": msg})
}

func (s *server) event(name string, body any) {
	m := map[string]any{"type": "event", "event": name}
	if body != nil {
		m["body"] = body
	}
	s.send(m)
}

// outputDelay is the longest the program's output waits for a batch to fill.
const outputDelay = 50 * time.Millisecond

// output sends text as an output event: the program's standard output and error in batches, so
// a print loop does not send an event per line, and anything else at once, after the batch
// that precedes it.
func (s *server) output(category, text string) {
	if category == "stdout" || category == "stderr" {
		io.WriteString(s.out.Stream(category), text)
		return
	}
	s.out.Flush()
	s.sendOutput(category, text)
}

func (s *server) sendOutput(category, text string) {
	s.event("output", map[string]any{"category": category, "output": text})
}

// ---- requests

// serve serves one request and reports whether the session is over.
func (s *server) serve(req *request) bool {
	switch req.Command {
	case "initialize":
		var args struct {
			LinesStartAt1   *bool `json:"linesStartAt1"`
			ColumnsStartAt1 *bool `json:"columnsStartAt1"`
		}
		json.Unmarshal(req.Arguments, &args)
		if args.LinesStartAt1 != nil {
			s.lines1 = *args.LinesStartAt1
		}
		if args.ColumnsStartAt1 != nil {
			s.cols1 = *args.ColumnsStartAt1
		}
		s.reply(req, map[string]any{
			"supportsConfigurationDoneRequest":  true,
			"supportsTerminateRequest":          true,
			"supportsExceptionInfoRequest":      true,
			"supportsEvaluateForHovers":         true,
			"supportsConditionalBreakpoints":    true,
			"supportsHitConditionalBreakpoints": true,
			"supportsLogPoints":                 true,
			"supportsSetVariable":               true,
			"supportsFunctionBreakpoints":       true,
			"exceptionBreakpointFilters": []map[string]any{
				{"filter": "uncaught", "label": "Uncaught panics", "default": true},
				{"filter": "all", "label": "All panics"},
			},
		})
	case "launch":
		if err := s.launch(req.Arguments); err != nil {
			s.fail(req, err.Error())
			return false
		}
		s.reply(req, nil)
		s.event("initialized", nil)
	case "setBreakpoints":
		s.setBreakpoints(req)
	case "setExceptionBreakpoints":
		var args struct {
			Filters []string `json:"filters"`
		}
		json.Unmarshal(req.Arguments, &args)
		var uncaught, all bool
		for _, f := range args.Filters {
			uncaught = uncaught || f == "uncaught"
			all = all || f == "all"
		}
		if s.d != nil {
			s.d.SetPanicFilters(uncaught, all)
		}
		s.reply(req, nil)
	case "configurationDone":
		s.reply(req, nil)
		s.start()
	case "threads":
		threads := []map[string]any{}
		if s.d != nil {
			for _, g := range s.d.Goroutines() {
				threads = append(threads, map[string]any{"id": g.ID, "name": g.Name})
			}
		}
		s.reply(req, map[string]any{"threads": threads})
	case "stackTrace":
		s.stackTrace(req)
	case "scopes":
		s.scopes(req)
	case "variables":
		s.variables(req)
	case "continue":
		reply := func() { s.reply(req, map[string]any{"allThreadsContinued": true}) }
		s.resume(reply, func() { s.d.Continue(reply) })
	case "next", "stepIn", "stepOut":
		var args struct {
			ThreadID int `json:"threadId"`
		}
		json.Unmarshal(req.Arguments, &args)
		kind := map[string]interp.StepKind{"next": interp.StepOver, "stepIn": interp.StepIn, "stepOut": interp.StepOut}[req.Command]
		reply := func() { s.reply(req, nil) }
		s.resume(reply, func() { s.d.Step(args.ThreadID, kind, reply) })
	case "pause":
		var args struct {
			ThreadID int `json:"threadId"`
		}
		json.Unmarshal(req.Arguments, &args)
		s.reply(req, nil)
		if s.started && !s.ended.Load() { // else nothing runs to pause
			s.d.Pause(args.ThreadID)
		}
	case "exceptionInfo":
		s.exceptionInfo(req)
	case "evaluate":
		s.evaluate(req)
	case "setVariable":
		s.setVariable(req)
	case "setFunctionBreakpoints":
		s.setFunctionBreakpoints(req)
	case "terminate":
		s.reply(req, nil)
		s.terminate()
	case "disconnect":
		s.end()
		s.reply(req, nil)
		return true
	default:
		s.fail(req, fmt.Sprintf("ant dap does not serve %s", req.Command))
	}
	return false
}

// resume runs f, which resumes the program, once the handles of the stop are dropped; with no
// program, it runs reply alone.
func (s *server) resume(reply, f func()) {
	if s.d == nil {
		if reply != nil {
			reply()
		}
		return
	}
	s.hmu.Lock()
	s.frames, s.handles = nil, nil
	s.hmu.Unlock()
	f()
}

// launch loads the program.
func (s *server) launch(raw json.RawMessage) error {
	var args struct {
		Program     string            `json:"program"`
		Args        []string          `json:"args"`
		Cwd         string            `json:"cwd"`
		Env         map[string]string `json:"env"`
		Stdin       string            `json:"stdin"`
		StopOnEntry bool              `json:"stopOnEntry"`
		Test        *string           `json:"test"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	if s.prog != nil {
		return errors.New("a program is already launched")
	}
	if args.Program == "" {
		return errors.New("launch needs a program")
	}
	// A relative program is resolved against cwd, which defaults to the program's directory
	//; without a cwd, a relative program is relative to the adapter's.
	cwd, program := args.Cwd, args.Program
	if s.fsys != nil {
		program = s.abs(program) // a file system has no working directory
	} else {
		if cwd == "" {
			program, _ = filepath.Abs(program)
			cwd = filepath.Dir(program)
		} else {
			cwd, _ = filepath.Abs(cwd)
			if !filepath.IsAbs(program) {
				program = filepath.Join(cwd, program)
			}
		}
		if err := os.Chdir(cwd); err != nil {
			return err
		}
	}
	prog, diags := loader.Load(program, loader.Config{Mode: parser.Program, FS: s.fsys, Packages: s.packages, Builtins: builtin.Loader(s.builtins)})
	if len(diags) > 0 {
		msgs := make([]string, len(diags))
		for i, d := range diags {
			msgs[i] = d.String()
		}
		return errors.New(strings.Join(msgs, "\n"))
	}
	if prog.Root.File.Declarations {
		return fmt.Errorf("%s: a declaration file declares names for the prelude and cannot be run", prog.Root.File.Path)
	}
	if d := prog.Unprovided(func(name string) bool { _, ok := lib.Prelude()[name]; return ok }); d != nil {
		return errors.New(d.String())
	}
	isTest := parser.IsTestFile(prog.Root.File.Path)
	if args.Test != nil && !isTest {
		return fmt.Errorf("%s: test names a test to run, and the program is not a test file", prog.Root.File.Path)
	}
	if isTest {
		s.tests = &interp.TestConfig{File: filepath.Base(program), Parallel: runtime.GOMAXPROCS(0), Report: s.testEvent}
		if args.Test != nil {
			run, err := interp.TestPattern(*args.Test)
			if err != nil {
				return fmt.Errorf("test: %s", err)
			}
			s.tests.Run = run
		}
	}
	var stdin io.Reader
	if args.Stdin != "" {
		var f io.Reader
		var err error
		if s.fsys != nil {
			f, err = s.fsys.Open(s.abs(args.Stdin))
		} else {
			f, err = os.Open(args.Stdin)
		}
		if err != nil {
			return err // before anything of the launch is kept, so that the next one can succeed
		}
		stdin = f
	}
	s.prog = prog
	s.modules = map[string]*module{}
	for _, m := range prog.Modules {
		abs := s.abs(m.File.Path)
		var src []byte
		if s.fsys != nil {
			src, _ = fs.ReadFile(s.fsys, m.File.Path)
		} else {
			src, _ = os.ReadFile(m.File.Path)
		}
		s.modules[abs] = &module{file: m.File, path: m.File.Path, abs: abs, lines: strings.Split(string(src), "\n"), stops: interp.StopPoints(m.File)}
	}

	env := map[string]string{}
	if s.fsys == nil {
		for _, kv := range os.Environ() {
			k, v, _ := strings.Cut(kv, "=")
			env[k] = v
		}
	}
	for k, v := range args.Env {
		env[k] = v
	}
	s.interrupts = make(chan struct{}, 2)
	s.d = interp.NewDebugger()
	s.d.StopOnEntry = args.StopOnEntry
	s.d.OnStop = s.stopped
	s.d.OnLog = func(text string) { s.output("console", text) }
	s.d.OnGoroutine = func(id int, started bool) {
		reason := "exited"
		if started {
			reason = "started"
		}
		s.event("thread", map[string]any{"reason": reason, "threadId": id})
	}
	s.cfg = interp.Config{
		Prelude: lib.Prelude(),
		Stdin:   stdin,
		Stdout:  writer{s, "stdout"},
		Stderr:  writer{s, "stderr"},
		Args:    args.Args,
		Program: program,
		Env: func(name string) (string, bool) {
			v, ok := env[name]
			return v, ok
		},
		Environ: func() []string {
			out := make([]string, 0, len(env))
			for k, v := range env {
				out = append(out, k+"="+v)
			}
			return out
		},
		Interrupts: s.interrupts,
		Debugger:   s.d,
		Natives:    builtin.Natives(s.builtins),
	}
	return nil
}

// testEvent reports an event of a test run as ant test -v prints it (test.md section 2): what a
// test prints on standard output, and its start and outcome on the console.
func (s *server) testEvent(e interp.TestEvent) {
	name := e.File + ": " + e.Name
	switch e.Kind {
	case interp.TestRun:
		s.output("console", "=== RUN   "+name+"\n")
	case interp.TestOutput:
		s.output("stdout", e.Output)
	case interp.TestPass:
		s.output("console", fmt.Sprintf("--- PASS: %s (%.2fs)\n", name, e.Elapsed.Seconds()))
	case interp.TestSkip:
		s.output("console", fmt.Sprintf("--- SKIP: %s (%.2fs)\n", name, e.Elapsed.Seconds()))
	case interp.TestFail:
		s.testsFailed.Store(true)
		text := fmt.Sprintf("--- FAIL: %s (%.2fs)\n", name, e.Elapsed.Seconds())
		if e.Message != "" {
			text += "    " + strings.ReplaceAll(e.Message, "\n", "\n    ") + "\n"
		}
		s.output("stderr", text)
	}
}

// writer sends what the program writes as output events.
type writer struct {
	s        *server
	category string
}

func (w writer) Write(p []byte) (int, error) {
	w.s.output(w.category, string(p))
	return len(p), nil
}

// start runs the program, once the client has configured it.
func (s *server) start() {
	if s.prog == nil || s.started {
		return
	}
	s.started = true
	s.done = make(chan struct{})
	go func() {
		var err error
		if s.tests != nil {
			err = interp.RunTests(s.ctx, s.prog, s.cfg, *s.tests)
			if err == nil && s.testsFailed.Load() {
				err = errors.New("a test failed")
			}
		} else {
			err = interp.Run(s.ctx, s.prog, s.cfg)
		}
		close(s.done)
		s.out.Flush()
		s.event("exited", map[string]any{"exitCode": exitStatus(err)})
		s.ended.Store(true)
		s.event("terminated", nil)
	}()
}

// exitStatus is the status ant run ends with for a run's error.
func exitStatus(err error) int {
	var ee *interp.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ee):
		return ee.Status
	case errors.Is(err, interp.ErrInterrupted):
		return 130
	}
	return 1
}

// terminate interrupts the program, as Ctrl-C does under ant run: the
// second interrupt cancels the run, with the same exit status.
func (s *server) terminate() {
	if !s.started {
		return
	}
	select {
	case s.interrupts <- struct{}{}:
	default:
	}
	s.resume(nil, func() { s.d.Resume() })
}

// end cancels the run, if it started, and waits for it.
func (s *server) end() {
	s.cancel()
	if !s.started {
		return
	}
	s.resume(nil, func() { s.d.Resume() })
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
	}
}

// stopped reports a stop of the run.
func (s *server) stopped(st interp.Stop) {
	s.out.Flush() // what the program wrote before the stop shows at the stop
	body := map[string]any{"reason": st.Reason, "threadId": st.Goroutine, "allThreadsStopped": true}
	if st.Panic != nil {
		body["description"] = "panic: " + st.Panic.Message
		body["text"] = st.Panic.Message
	}
	s.event("stopped", body)
}

// ---- breakpoints

func (s *server) setBreakpoints(req *request) {
	type sourceBreakpoint struct {
		Line         int    `json:"line"`
		Condition    string `json:"condition"`
		HitCondition string `json:"hitCondition"`
		LogMessage   string `json:"logMessage"`
	}
	var args struct {
		Source struct {
			Path string `json:"path"`
		} `json:"source"`
		Breakpoints []sourceBreakpoint `json:"breakpoints"`
		Lines       []int              `json:"lines"`
	}
	json.Unmarshal(req.Arguments, &args)
	asked := args.Breakpoints
	if asked == nil {
		for _, l := range args.Lines {
			asked = append(asked, sourceBreakpoint{Line: l})
		}
	}
	m := s.modules[s.abs(args.Source.Path)]
	out := make([]map[string]any, len(asked))
	var set []interp.Breakpoint
	var setAt []int // the index in out of each breakpoint set
	for i, b := range asked {
		line := b.Line
		if !s.lines1 {
			line++
		}
		switch sp, ok := bind(m, line); {
		case m == nil && s.prog == nil:
			out[i] = map[string]any{"verified": false, "line": b.Line, "message": "the program is not launched yet"}
		case m == nil:
			out[i] = map[string]any{"verified": false, "line": b.Line, "message": "the file is not a module of the program"}
		case !ok:
			out[i] = map[string]any{"verified": false, "line": b.Line, "message": "no statement here or below in the same body"}
		default:
			set = append(set, interp.Breakpoint{Pos: sp.Pos, Condition: b.Condition, HitCondition: b.HitCondition, LogMessage: b.LogMessage})
			setAt = append(setAt, i)
			out[i] = map[string]any{"verified": true, "line": s.line(sp.Pos.Line), "column": s.col(m, sp.Pos)}
		}
	}
	if m != nil {
		for k, err := range s.d.SetBreakpoints(m.path, set) {
			if err != nil {
				out[setAt[k]]["verified"] = false
				out[setAt[k]]["message"] = err.Error()
			}
		}
	}
	s.reply(req, map[string]any{"breakpoints": out})
}

func (s *server) setFunctionBreakpoints(req *request) {
	var args struct {
		Breakpoints []struct {
			Name         string `json:"name"`
			Condition    string `json:"condition"`
			HitCondition string `json:"hitCondition"`
		} `json:"breakpoints"`
	}
	json.Unmarshal(req.Arguments, &args)
	out := make([]map[string]any, len(args.Breakpoints))
	var set []interp.FunctionBreakpoint
	var setAt []int
	for i, b := range args.Breakpoints {
		out[i] = map[string]any{"verified": false, "message": fmt.Sprintf("no function %s with a statement in its body", b.Name)}
		for _, m := range s.sortedModules() {
			sp, ok := bindFunction(m, strings.TrimSpace(b.Name))
			if !ok {
				continue
			}
			set = append(set, interp.FunctionBreakpoint{Path: m.path, Breakpoint: interp.Breakpoint{Pos: sp.Pos, Condition: b.Condition, HitCondition: b.HitCondition}})
			setAt = append(setAt, i)
			if out[i]["verified"] == false {
				out[i] = map[string]any{"verified": true, "line": s.line(sp.Pos.Line), "column": s.col(m, sp.Pos), "source": map[string]any{"name": m.path, "path": m.abs}}
			}
		}
	}
	if s.d != nil {
		for k, err := range s.d.SetFunctionBreakpoints(set) {
			if err != nil {
				out[setAt[k]] = map[string]any{"verified": false, "message": err.Error()}
			}
		}
	}
	s.reply(req, map[string]any{"breakpoints": out})
}

// sortedModules lists the program's modules by path, so that responses do not depend on map order.
func (s *server) sortedModules() []*module {
	ms := make([]*module, 0, len(s.modules))
	for _, m := range s.modules {
		ms = append(ms, m)
	}
	sort.Slice(ms, func(i, j int) bool { return ms[i].abs < ms[j].abs })
	return ms
}

// bindFunction finds the first stop point of the body of the top-level function name, written
// as name or Type.name, in m.
func bindFunction(m *module, name string) (interp.StopPoint, bool) {
	for _, d := range m.file.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		full := fd.Name
		if fd.Owner != "" {
			full = fd.Owner + "." + fd.Name
		}
		if full != name {
			continue
		}
		for _, sp := range m.stops {
			if sp.Body == ast.Node(fd) {
				return sp, true
			}
		}
	}
	return interp.StopPoint{}, false
}

// bind finds the stop point a breakpoint on line binds to: the first that starts on the line,
// or else on the next line that has one, in the body the line is in.
func bind(m *module, line int) (interp.StopPoint, bool) {
	if m == nil {
		return interp.StopPoint{}, false
	}
	for _, sp := range m.stops {
		if sp.Pos.Line == line {
			return sp, true
		}
	}
	body := bodyAt(m.file, line)
	for _, sp := range m.stops {
		if sp.Pos.Line > line && sp.Body == body {
			return sp, true
		}
	}
	return interp.StopPoint{}, false
}

// bodyAt is the innermost function, lambda, go block, defer block, or test that spans line in
// f, or else f.
func bodyAt(f *ast.File, line int) ast.Node {
	var body ast.Node = f
	ast.Inspect(f, func(n ast.Node) bool {
		switch n.(type) {
		case *ast.FuncDecl, *ast.FuncLit, *ast.Lambda, *ast.Go, *ast.Defer, *ast.Test:
			if ast.Start(n).Line > line || n.EndPosition().Line < line {
				return false
			}
			body = n
		}
		return true
	})
	return body
}

// ---- positions

func (s *server) line(l int) int {
	if s.lines1 {
		return l
	}
	return l - 1
}

// col converts a byte column to the client's UTF-16 column.
func (s *server) col(m *module, p ast.Pos) int {
	c := p.Col
	if m != nil && p.Line >= 1 && p.Line-1 < len(m.lines) {
		line := m.lines[p.Line-1]
		if b := p.Col - 1; b <= len(line) {
			c = 1
			for _, r := range line[:b] {
				c++
				if r > 0xFFFF {
					c++
				}
			}
		}
	}
	if s.cols1 {
		return c
	}
	return c - 1
}

func (s *server) moduleOf(path string) *module { return s.modules[s.abs(path)] }

// abs is the key of the module at p in modules, and its path as the client names it: the
// absolute path, or with a file system the path in it.
func (s *server) abs(p string) string {
	if s.fsys != nil {
		return path.Clean(strings.TrimPrefix(filepath.ToSlash(p), "/"))
	}
	abs, _ := filepath.Abs(p)
	return abs
}
