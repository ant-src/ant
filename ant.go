// Package ant loads, runs, and checks programs written in Ant.
//
// Load parses a program and every module it imports into an immutable Program, which can be run
// any number of times, concurrently. Program.Run executes it with the options given and returns
// nil when the script ends, a *ResultError when it returns an Err, a *PanicError when the main
// goroutine panics, or an *ExitError when the program calls Os.exit. Program.Check runs the type checker and returns its diagnostics.
//
// The library reads sources through an fs.FS, writes only to the writers it is given, takes its
// standard input, arguments and environment from options, and never exits the process. An
// interrupt reaches a program through WithInterrupts: the first goes to the context Os.interrupt
// returns when the program asked for one, and otherwise, or at the second, the run ends as it
// does when the context given to Run is cancelled.
//
// A program imports its own files by relative path. It imports packages, by name through a
// project file or pinned at a version, only when the host gives it a store of them with
// WithStore: the library then reads the ant.json above the program and runs git to fetch what
// the store lacks, which a host that runs programs it does not trust leaves out. A built-in
// package, written in Go and compiled into the host, is one the host gives with WithPackage: a
// program imports it as it imports any package, and nothing is fetched for it.
//
// # Calling across the boundary
//
// Program.Start initializes a program and returns an Instance, so a host loads a library, whose
// initialization runs no statements, and calls into it: its Func
// method finds a top-level function, which Func.Call calls with positional arguments, and its
// Value method reads a top-level var or a type's tag. WithNamespace gives a program a set of Go
// functions that Ant code reaches as Name.function, declared in Ant notation so the checker
// can type the calls. A Session evaluates inputs one at a time on a persistent module.
//
// # Values
//
// Ant values cross the boundary as value.Value, which is a Go interface value holding one of
// these representations:
//
//	Ant                         Go
//	int, int64                  int64
//	int8 … int32, uint8 … uint64, byte   the Go integer type of that width (byte is uint8)
//	float32, float64            float32, float64
//	string                      string
//	Bytes                       *value.Bytes  (value.NewBytes adopts, value.CopyBytes copies; View, Snapshot)
//	bool                        bool
//	null, void                  value.Null, value.Void
//	Array[T]                    *value.Array  (value.NewArray, Values, Get, Set, Push)
//	Map[K, V]                   *value.Map    (value.NewMap, Get, Set, Keys, Entries)
//	Set[T]                      *value.Set    (value.NewSet, Has, Add, Remove, Values)
//	a record                    *value.Record (value.NewRecord with its *value.Tag, Field, SetField)
//	a named primitive type      *value.Tagged (Tag and Payload)
//	Result[T, E], Error         records built by value.Ok, value.Err, and value.ErrorValue or,
//	                            from a Go error and with its kind, value.ErrorOf
//	Entry[K, V], Indexed[T]     records built by value.Entry and value.Indexed
//	a function                  an opaque value.Callable: pass it back to Func.Call or Runtime.Call
//	a type                      *value.Tag, from Instance.Value("Name"), Runtime.Tag or Program.Tag
//	Time.Instant                value.Time: value.NewInstant from a time.Time, value.GoTime to one
//	Time.Duration               value.Time: value.NewDuration from a time.Duration, value.GoDuration to one
//	another time value          an opaque value.Time: its String is the RFC 9557 form; pass it back
//	a Regex.Pattern             *value.Regex, from value.NewRegex: its String is the literal form
//	a sync object, Channel, Context  an opaque value.Sync: pass it back
//
// A record's tag comes from the program, which holds one for each record type: the instance has
// those the root module declares, and the Example_call test builds a Point that way; Runtime.Tag
// and Program.Tag have those of the prelude, a host namespace's among them, as the
// Example_namespace test builds a Kv.Pair. A host function receives its arguments in the order its signature
// lists them, already of these representations, and returns a value of them; an error it
// returns becomes an Ant panic with the error's message. value.Render renders any value the way
// String.from does.
package ant

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"ant-lang.org/internal/builtin"
	"ant-lang.org/internal/check"
	"ant-lang.org/internal/interp"
	"ant-lang.org/internal/loader"
	"ant-lang.org/internal/pkg/project"
	"ant-lang.org/internal/pkg/store"
	"ant-lang.org/parser"
	"ant-lang.org/value"
)

type config struct {
	fsys    fs.FS
	sources map[string]string
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer
	args    []string
	program string
	env     func(name string) (string, bool)
	environ func() []string
	// host namespaces added and prelude namespaces removed
	namespaces []Namespace
	removed    []string
	interrupts <-chan struct{}
	foreground func() func(os.Signal) bool
	// packages finds the packages a program imports, when WithStore gave a store of them.
	packages *packages
	// builtins are the built-in packages that WithPackage gave, and builtinErr what is wrong
	// with one of them.
	builtins   []builtin.Package
	builtinErr error
}

// packages is the store that WithStore gave, behind functions, so that a program which never
// calls WithStore, as the wasm build, links nothing that fetches.
type packages struct {
	with    func(log io.Writer) loader.Packages // logging its fetches
	offline func() loader.Packages              // never fetching
	reset   func()                              // forgetting what was read of the projects
}

func defaultConfig() config {
	return config{stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr, env: os.LookupEnv}
}

func (c config) with(opts []Option) config {
	for _, opt := range opts {
		opt(&c)
	}
	return c
}

// run is the interpreter's configuration for a run, an instance, or a session.
func (c config) run(prelude map[string]value.Value) interp.Config {
	return interp.Config{
		Prelude: prelude, Stdin: c.stdin, Stdout: c.stdout, Stderr: c.stderr,
		Args: c.args, Program: c.program, Env: c.env, Environ: c.environ, Interrupts: c.interrupts,
		Foreground: c.foreground, Natives: builtin.Natives(c.builtins),
	}
}

// An Option configures Load, Run, or both. Options given to Run override those given to Load.
type Option func(*config)

// WithFS reads sources from fsys instead of the operating system. Paths are then fs.FS paths:
// slash-separated and relative to the root of fsys. A program there imports packages from the
// ant.vendor beside its project file, the ant.json in its directory or the nearest above, up to
// the root of fsys, with its lock, all read from fsys; nothing is fetched (packages.md section
// 10). Embed a directory with //go:embed all:dir, since a package may hold a file whose name
// begins with . or _.
func WithFS(fsys fs.FS) Option { return func(c *config) { c.fsys = fsys } }

// WithStore lets Load, Check and a session load the packages a program imports (packages.md):
// they read the project file of the program, the ant.json in its directory or above, and its
// lock, take the packages from the store in dir, and fetch what the store lacks with git, which
// runs with the environment of the process. A fetch says so in one line on the writer of
// WithStderr. Without the option a program imports files by relative path only, and an import
// of a package is an error. Beside WithFS it does nothing: a program in an fs.FS reads its
// packages from its ant.vendor.
//
// The loads that are given one Option value share what it read: a project file and its lock are
// checked once, so a command that loads many programs of one project reads them once. A session
// reads them again at each input.
func WithStore(dir string) Option {
	ps := project.New(store.New(dir))
	p := &packages{
		with:    func(log io.Writer) loader.Packages { return ps.With(log) },
		offline: func() loader.Packages { return ps.Offline() },
		reset:   ps.Reset,
	}
	return func(c *config) { c.packages = p }
}

// DefaultStore is the store of packages of the ant command: the directory the environment
// variable ANT_STORE names, or ant/store in the user's directory for caches.
func DefaultStore() (string, error) { return store.DefaultDir() }

// loading is what a load reads packages through: the fs.FS of WithFS, which holds a project's
// ant.vendor and fetches nothing, the store of WithStore, or nil without either.
func (c config) loading() loader.Packages {
	switch {
	case c.fsys != nil:
		return project.NewFS(c.fsys)
	case c.packages == nil:
		return nil
	}
	return c.packages.with(c.stderr)
}

// analyzing is the same for analysis, which never fetches.
func (c config) analyzing() loader.Packages {
	switch {
	case c.fsys != nil:
		return project.NewFS(c.fsys)
	case c.packages == nil:
		return nil
	}
	return c.packages.offline()
}

// WithSource supplies the text of the module at path, overriding whatever the file system
// holds, so a program can be loaded from a string.
func WithSource(path, src string) Option {
	return func(c *config) {
		if c.sources == nil {
			c.sources = map[string]string{}
		}
		c.sources[path] = src
	}
}

// WithStdin sets what Os.stdin reads. The default is os.Stdin.
func WithStdin(r io.Reader) Option { return func(c *config) { c.stdin = r } }

// WithStdout sets where print, println and Os.stdout write. The default is os.Stdout.
func WithStdout(w io.Writer) Option { return func(c *config) { c.stdout = w } }

// WithStderr sets where panic reports are written. The default is os.Stderr.
func WithStderr(w io.Writer) Option { return func(c *config) { c.stderr = w } }

// WithArgs sets what Os.args returns.
func WithArgs(args []string) Option { return func(c *config) { c.args = args } }

// WithProgram sets what Os.program returns. The default is the path given to Load; the ant
// command gives the argument of ant run path@version, which names a package and not a file.
func WithProgram(name string) Option { return func(c *config) { c.program = name } }

// WithEnv sets what Os.env consults. The default is os.LookupEnv. Os.environ and the
// environment a child of a Cmd inherits stay the process's; WithEnvironment replaces all three.
func WithEnv(lookup func(name string) (string, bool)) Option {
	return func(c *config) { c.env = lookup }
}

// WithInterrupts delivers interrupts to a run, an instance, or a session, one per value the host
// sends on c. The first goes to the context Os.interrupt returns, when the program has called it
// and the context is not done, so the program can drain and exit; otherwise, and for a program
// that never called it, an interrupt ends the run, and Run, the Func.Call or the Session.Eval in
// progress returns ErrInterrupted. The ant command sends one per Ctrl-C or SIGTERM.
func WithInterrupts(c <-chan struct{}) Option { return func(cfg *config) { cfg.interrupts = c } }

// WithForeground tells the host when Cmd.run has a child in the foreground: hold is called as the
// child starts, and the function it returns as the child exits, with the signal that ended it or
// nil. That function reports whether the run gets an interrupt for it, which Cmd.run delivers
// before it returns, as WithInterrupts would. The ant command holds back Ctrl-C meanwhile, which
// the child gets from the terminal, and passes it on only when the child died of it. Without it
// Cmd.run holds nothing back.
func WithForeground(hold func() (release func(ended os.Signal) (interrupt bool))) Option {
	return func(cfg *config) { cfg.foreground = hold }
}

// ErrInterrupted is what Run returns when an interrupt ended the run: one the program had not
// asked for, or the second. ExitStatus gives it 130, as a shell gives a process a signal ended.
var ErrInterrupted = interp.ErrInterrupted

// WithEnvironment gives the run its whole environment: what Os.env and Os.environ see, and
// what a child of a Cmd inherits when it is given no env of its own.
func WithEnvironment(vars map[string]string) Option {
	return func(c *config) {
		c.env = func(name string) (string, bool) { v, ok := vars[name]; return v, ok }
		c.environ = func() []string {
			out := make([]string, 0, len(vars))
			for k, v := range vars {
				out = append(out, k+"="+v)
			}
			sort.Strings(out)
			return out
		}
	}
}

// A Program is a loaded, parsed, and resolved module graph. It is immutable.
type Program struct {
	prog    *loader.Program
	cfg     config
	prelude map[string]value.Value
	nsDecls []check.HostNamespace
}

// Load parses the module at path and every module it imports. It returns a *LoadError when a
// module has a syntax error, cannot be found, takes part in an import cycle, or is a script that
// another module imports. A path ending in .d.ant is a declaration file (section 10, Declaration
// files), which Check checks and Run refuses.
func Load(path string, opts ...Option) (*Program, error) {
	cfg := defaultConfig()
	cfg.program = path // what Os.program() returns, unless WithProgram says otherwise
	cfg = cfg.with(opts)
	table, extra, nsDecls, err := cfg.prelude()
	if err != nil {
		return nil, &LoadError{Diagnostics: []Diagnostic{{Message: err.Error()}}}
	}
	prog, diags := loader.Load(path, loader.Config{
		FS: cfg.fsys, Sources: cfg.sources, Mode: parser.Program, Extra: extra, Packages: cfg.loading(),
		Builtins: builtin.Loader(cfg.builtins),
	})
	if len(diags) > 0 {
		return nil, &LoadError{Diagnostics: convert(diags)}
	}
	return &Program{prog: prog, cfg: cfg, prelude: table, nsDecls: nsDecls}, nil
}

func convert(diags []loader.Diagnostic) []Diagnostic {
	out := make([]Diagnostic, len(diags))
	for i, d := range diags {
		out[i] = Diagnostic{
			Pos:      Position{Path: d.Path, Line: d.Pos.Line, Col: d.Pos.Col},
			End:      Position{Path: d.Path, Line: d.End.Line, Col: d.End.Col},
			Message:  d.Msg,
			Code:     string(d.Code),
			Severity: severity(d),
			Help:     d.Help,
		}
		for _, f := range d.Fixes {
			fix := Fix{Title: f.Title, Auto: f.Auto}
			for _, e := range f.Edits {
				fix.Edits = append(fix.Edits, Edit{Start: Position{Path: e.Path, Line: e.Start.Line, Col: e.Start.Col},
					End: Position{Path: e.Path, Line: e.End.Line, Col: e.End.Col}, Text: e.Text})
			}
			out[i].Fixes = append(out[i].Fixes, fix)
		}
		for _, r := range d.Related {
			out[i].Related = append(out[i].Related, Related{Pos: Position{Path: r.Path, Line: r.Pos.Line, Col: r.Pos.Col}, Message: r.Msg})
		}
	}
	return out
}

// Run executes the program: it initializes every module in dependency order, the root last, which
// for a script runs its body. It returns nil when the script ends, a *ResultError when it returns
// an Err, a *PanicError when the main goroutine panics, an *ExitError
// when the program calls Os.exit, and ctx.Err() when the context is cancelled first.
//
// It returns a *LoadError, and runs nothing, for a program that cannot run: one whose root is a
// test file or a declaration file, or which reads a name that only a host's declaration file
// declares (section 10, Declaration files). Load accepts such a program because Check checks it.
//
// A panic and a returned Err are the program's own output, and the run writes them to its
// standard error. Any other error is returned and not written: a host that wants it shown
// prints it.
func (p *Program) Run(ctx context.Context, opts ...Option) error {
	if err := p.runnable(); err != nil {
		return err
	}
	return convertRunError(interp.Run(ctx, p.prog, p.cfg.with(opts).run(p.prelude)))
}

// runnable is the *LoadError Run, Start and Test return for a program that cannot run: a root
// that is a declaration file (section 10, Declaration files), which declares names and holds
// nothing to run, though Check checks one, or a program that reads a name which only a host's
// declaration file declares.
func (p *Program) runnable() error {
	if root := p.prog.Root; root != nil && parser.IsTestFile(root.File.Path) {
		return &LoadError{Diagnostics: []Diagnostic{{Pos: Position{Path: root.File.Path},
			Message: "a test file holds tests, which ant test runs, and cannot be run"}}}
	}
	if root := p.prog.Root; root != nil && root.File.Declarations {
		return &LoadError{Diagnostics: []Diagnostic{{Pos: Position{Path: root.File.Path},
			Message: "a declaration file declares names for the prelude and cannot be run"}}}
	}
	if d := p.prog.Unprovided(func(name string) bool { _, ok := p.prelude[name]; return ok }); d != nil {
		return &LoadError{Diagnostics: convert([]loader.Diagnostic{*d})}
	}
	return nil
}

// Check type-checks every module of the program, including code nothing calls, and returns the
// errors sorted by position. A program with no diagnostics is well typed.
func (p *Program) Check() []Diagnostic {
	return convert(loader.Settle(check.Program(p.prog, check.Config{Namespaces: p.nsDecls, Removed: p.cfg.removed})))
}

// Check checks the programs rooted at paths together: the module at each path and every module
// it imports, each module once however many paths reach it. A path ending in .d.ant is a
// declaration file, checked on its own. With WithStore, the paths that have one project file are
// checked together, and a script that pins packages in its imports is a program of its own. A
// program that does not load, as Load reports, is not checked, and its load errors are returned
// in its place; the others are still checked. Check returns every error sorted by path and
// position, and whether every program loaded.
func Check(paths []string, opts ...Option) (diags []Diagnostic, loaded bool) {
	cfg := defaultConfig().with(opts)
	_, extra, nsDecls, err := cfg.prelude()
	if err != nil {
		return []Diagnostic{{Message: err.Error()}}, false
	}
	loaded = true
	// file names a file whatever way it is spelled, as it was given or as it was found.
	file := func(p string) string {
		if cfg.fsys == nil {
			if abs, err := filepath.Abs(p); err == nil {
				return abs
			}
		}
		return path.Clean(filepath.ToSlash(p))
	}
	var roots, declarations []string
	for _, p := range paths {
		if parser.ModeOf(p) == parser.Declarations {
			declarations = append(declarations, p)
		} else {
			roots = append(roots, p)
		}
	}
	// Recovery keeps checking past a syntax error, so that every error of a file is reported in
	// one run; a load error still makes the program one that cannot be loaded.
	lcfg := loader.Config{FS: cfg.fsys, Sources: cfg.sources, Mode: parser.Program, Extra: extra, Recover: true, Packages: cfg.loading(),
		Builtins: builtin.Loader(cfg.builtins)}
	// The roots are checked together, but for those with a host's declaration files beside
	// them (section 10, Declaration files): their prelude is their own, so the roots of each
	// such directory are a group, and a module two groups reach is checked in each. The roots
	// of a project are a group too, and so is a script that pins packages, since each reads
	// the names and the versions of packages its own way (packages.md section 5).
	var keys []string
	groups := map[string][]string{}
	checked := map[string]bool{} // the declaration files checked already
	scanner := loader.NewScanner(lcfg)
	for _, root := range roots {
		beside := loader.Beside(root, lcfg)
		for _, p := range beside {
			checked[file(p)] = true
		}
		key := strings.Join(beside, "\x00") + "\x00\x00" + scanner.Group(root)
		if _, ok := groups[key]; !ok {
			keys = append(keys, key)
		}
		groups[key] = append(groups[key], root)
	}
	for _, key := range keys {
		prog, lds := loader.LoadRoots(groups[key], lcfg)
		loaded = loaded && len(lds) == 0
		if len(prog.Modules) > 0 {
			lds = append(lds, check.Program(prog, check.Config{Namespaces: nsDecls, Removed: cfg.removed, Prior: len(lds)})...)
		}
		diags = append(diags, convert(loader.Settle(lds))...)
	}
	// A declaration file is checked on its own, once, unless a program it is beside had it
	// checked, which reports the same errors.
	for _, p := range declarations {
		if checked[file(p)] {
			continue
		}
		checked[file(p)] = true
		prog, err := Load(p, opts...)
		if err != nil {
			diags = append(diags, loadDiagnostics(err)...)
			loaded = false
			continue
		}
		diags = append(diags, prog.Check()...)
	}
	sort.SliceStable(diags, func(i, j int) bool {
		a, b := diags[i].Pos, diags[j].Pos
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Col < b.Col
	})
	// A module two groups reach is checked with each: what they agree on is reported once.
	type key struct {
		path          string
		pos, end      Position
		message, code string
	}
	seenDiag := map[key]bool{}
	diags = slices.DeleteFunc(diags, func(d Diagnostic) bool {
		k := key{file(d.Pos.Path), Position{Line: d.Pos.Line, Col: d.Pos.Col}, Position{Line: d.End.Line, Col: d.End.Col}, d.Message, d.Code}
		dup := seenDiag[k]
		seenDiag[k] = true
		return dup
	})
	return diags, loaded
}

func loadDiagnostics(err error) []Diagnostic {
	var le *LoadError
	if errors.As(err, &le) && len(le.Diagnostics) > 0 {
		return le.Diagnostics
	}
	return []Diagnostic{{Message: err.Error()}}
}

// severity is "warning" for a warning and "error" for everything else.
func severity(d loader.Diagnostic) string {
	if d.Warning {
		return "warning"
	}
	return "error"
}

// Errors is the diagnostics of diags that are errors, without the warnings.
func Errors(diags []Diagnostic) []Diagnostic {
	var out []Diagnostic
	for _, d := range diags {
		if d.Severity != "warning" {
			out = append(out, d)
		}
	}
	return out
}
