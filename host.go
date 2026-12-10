package ant

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"ant-lang.org/ast"
	"ant-lang.org/internal/builtin"
	"ant-lang.org/internal/check"
	"ant-lang.org/internal/interp"
	"ant-lang.org/internal/lib"
	"ant-lang.org/parser"
	"ant-lang.org/value"
)

// Runtime is what a host function sees of the running program.
type Runtime interface {
	// Call calls an Ant function value with positional arguments.
	//
	// Whatever ends the call early unwinds through the host function as a Go panic: an Ant
	// panic, Os.exit, and the end of a run that was cancelled or interrupted. Use defer for
	// cleanup, and let the panic go on: the run ends as it would have without the host function.
	// When a library stands between the call and the host function and recovers panics, as an
	// event loop does to restore a terminal, it would keep the unwinding from the run. Recover
	// first, in the callback the library calls, keep the value, have the library return, and
	// panic with the value again in the host function:
	//
	//	var unwound any
	//	loop.OnEvent(func(e Event) {
	//		defer func() {
	//			if r := recover(); r != nil {
	//				unwound = r
	//				loop.Stop()
	//			}
	//		}()
	//		rt.Call(handler, toValue(e))
	//	})
	//	loop.Run()
	//	if unwound != nil {
	//		panic(unwound)
	//	}
	//
	// Call is for one caller at a time, while the host function that was given the Runtime has
	// not returned. It may be called from another Go goroutine that the host function waits
	// for, and what unwinds does so on that goroutine, to be carried back the same way. Two
	// calls at once on one Runtime are a data race.
	Call(fn value.Value, args ...value.Value) value.Value
	// Context is the run's context; blocking host functions should observe it.
	Context() context.Context
	// Tag returns the tag of a record type of the prelude, for value.NewRecord: a type one of
	// the program's namespaces declares, as "Db.Row", or one of the standard library's, as
	// "Cmd.Output". A record takes part in is and in field access only under the tag the
	// program holds, so one made with value.NewTag is of no type the program knows. It is false
	// for a name that is not a record type. In a function of a built-in package (Package), the
	// name of a record type the package declares, as "Row", is that type, and so is the name of
	// an opaque type it declares, whose values the package makes as value.Opaque.
	Tag(name string) (*value.Tag, bool)
}

// A HostFunc is a Go function Ant code can call. It receives its arguments positionally, in
// the order its signature lists them. An error it returns becomes an Ant panic with the
// error's message; a nil result is void. Every string in the result that is not UTF-8 is
// decoded as value.Text does, in place, since an Ant string holds only scalar values; binary
// data travels as *value.Bytes, which is kept as it is. Bytes a host function returns are the
// caller's, as the standard library's are: make them with value.CopyBytes, or with value.NewBytes
// from a slice the host gives up. Bytes it receives it only reads during the call, or copies with
// Snapshot.
type HostFunc func(rt Runtime, args []value.Value) (value.Value, error)

// Namespace is a set of host functions and types that Ant code reaches as Name.function, the
// way it reaches the standard library.
type Namespace struct {
	// Name is the namespace's name, bound in every module like a prelude name.
	Name string
	// Signatures declares the functions and types as a declaration file does (section 10,
	// Declaration files), every name qualified by the namespace, though without constants or
	// field defaults, which only the standard library fills, for example:
	//
	//	func Db.query(sql: string, args: Array[string]): Result[Array[Db.Row], Error]
	//	type Db.Row = Map[string, string]
	//
	// The checker types calls from them; the runtime takes parameter names from them. Kept in
	// a declaration file beside the script, and embedded from it, they are also what ant check
	// and an editor read for the script with no host running; the host's own, given here, are
	// then the ones its programs use (section 10, Declaration files).
	Signatures string
	// Funcs maps each function's name, without the namespace, to its implementation.
	Funcs map[string]HostFunc
}

// WithNamespace adds a host namespace to a program.
func WithNamespace(ns Namespace) Option {
	return func(c *config) { c.namespaces = append(c.namespaces, ns) }
}

// A Package is a built-in package: a package written in Go and compiled into the host, which a
// program imports by its path at a version, as it imports any package (packages.md section 12).
// Unlike a Namespace it is in no prelude. A program requires it in its ant.json, or pins it in
// the import where it has no project file, and reads it as a module:
//
//	import "example.com/db@1" { Db }
//
// Nothing is fetched for it, and it needs no store: WithPackage alone lets a program import it.
// A host has only the packages it was given, those of the ant command too, each of which is a
// Go package under ant-lang.org/builtin that holds a Package:
//
//	ant.Load(path, ant.WithPackage(image.Package))
type Package struct {
	// Path is the package's path. A host's own has a host name the host owns and one or more
	// segments, as example.com/db. Only a package of the ant command is ant/ and one word, as
	// ant/image.
	Path string
	// Version is the version, one number: a program requires Path@Version. Two versions of a
	// path are two packages, which a host may have side by side. From 1 on a version only
	// grows, and a changed API is the next one; 0 makes no promise.
	Version int
	// Signatures is the package's declaration file (section 10, Declaration files), the source
	// of its one module. Every declaration is an export, written as a module writes it and
	// without a body, so the names are unqualified and a function is on a type of the file or
	// on none:
	//
	//	type Row = { id: int, name: string }
	//	type Db = { path: string }
	//	func Db.open(path: string): Result[Db, Error]
	//	func Db.query(db: Db, sql: string, limit: int = 100): Array[Row]
	//
	// A default of a field or of a parameter is evaluated by the program, as a module's is. The
	// file declares no constant. A type without a body, as `type Conn`, is opaque: its values
	// are value.Opaque, which only the package makes. ant check, ant doc and an editor read it.
	Signatures string
	// Funcs maps each function to its implementation, by the name it is declared under: Db.open
	// for a function on a type, or the name alone. A function receives one argument for each
	// parameter, a default among them. Inside it, Runtime.Tag finds a record type of the
	// package by its name, as Tag("Row").
	Funcs map[string]HostFunc
}

// WithPackage gives a program a built-in package to import. A package of a path and a version
// given twice is the later one. Load, Check and NewSession report a path that is not one, and a
// load reports, in the declaration file, a function with no implementation or the reverse.
func WithPackage(p Package) Option {
	lowered, err := builtin.Of(p.Path, p.Version, p.Signatures, p.Funcs)
	return func(c *config) {
		if err != nil {
			c.builtinErr = err
			return
		}
		kept := make([]builtin.Package, 0, len(c.builtins)+1)
		for _, b := range c.builtins {
			if b.Path != lowered.Path || b.Version != lowered.Version {
				kept = append(kept, b)
			}
		}
		c.builtins = append(kept, lowered)
	}
}

// WithoutNamespaces removes prelude namespaces from a program, such as File or Http, so a
// script cannot reach them. Removing Os removes Cmd too, since a Cmd runs with the process's
// streams and environment.
func WithoutNamespaces(names ...string) Option {
	return func(c *config) {
		for _, name := range names {
			c.removed = append(c.removed, name)
			c.removed = append(c.removed, goesWith[name]...)
		}
	}
}

// goesWith lists the prelude names a removed namespace takes with it.
var goesWith = map[string][]string{"Os": {"Cmd"}}

// build parses a namespace's signatures and binds its functions.
func (ns Namespace) build() (value.Value, *ast.File, error) {
	f, err := parser.Parse("namespace "+ns.Name, ns.Signatures, parser.Declarations)
	if err != nil {
		return nil, nil, fmt.Errorf("namespace %s: %v", ns.Name, err)
	}
	var fields []string
	var vals []value.Value
	seen := map[string]bool{}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Owner != ns.Name {
				return nil, nil, fmt.Errorf("namespace %s: func %s must be declared as %s.%s", ns.Name, d.Name, ns.Name, d.Name)
			}
			impl, ok := ns.Funcs[d.Name]
			if !ok {
				return nil, nil, fmt.Errorf("namespace %s: no implementation for %s", ns.Name, d.Name)
			}
			params := make([]string, len(d.Params))
			for i, p := range d.Params {
				params[i] = p.Name
			}
			optional := 0
			for i := len(d.Params) - 1; i >= 0 && d.Params[i].Default != nil; i-- {
				optional++
			}
			fields = append(fields, d.Name)
			vals = append(vals, &interp.Builtin{Name: ns.Name + "." + d.Name, Params: params, Optional: optional, Fn: hostBuiltin(impl)})
			seen[d.Name] = true
		case *ast.TypeDecl:
			if d.Owner != ns.Name {
				return nil, nil, fmt.Errorf("namespace %s: type %s must be declared as %s.%s", ns.Name, d.Name, ns.Name, d.Name)
			}
			if rt, ok := d.Body.(*ast.RecordType); ok && slices.ContainsFunc(rt.Fields, func(f ast.FieldType) bool { return f.Default != nil }) {
				// only the standard library fills field defaults natively
				return nil, nil, fmt.Errorf("namespace %s: type %s.%s gives a field a default, which a host namespace cannot fill", ns.Name, ns.Name, d.Name)
			}
			fields = append(fields, d.Name)
			vals = append(vals, interp.TypeValue(d, nil))
		case *ast.VarDecl:
			return nil, nil, fmt.Errorf("namespace %s: a host namespace declares no constants; declare a function that returns the value", ns.Name)
		default:
			return nil, nil, fmt.Errorf("namespace %s: only func and type declarations are allowed", ns.Name)
		}
	}
	for name := range ns.Funcs {
		if !seen[name] {
			return nil, nil, fmt.Errorf("namespace %s: %s has no signature", ns.Name, name)
		}
	}
	tag := value.NewTag(ns.Name, value.RecordTag, fields)
	tag.Namespace = value.PreludeNamespace
	return value.NewRecord(tag, vals), f, nil
}

func hostBuiltin(impl HostFunc) func(*interp.Goroutine, []value.Value) value.Value {
	return func(g *interp.Goroutine, args []value.Value) value.Value {
		v, err := impl(g, args)
		if err != nil {
			g.Panic("%s", strings.TrimSpace(err.Error()))
		}
		if v == nil {
			return value.Void
		}
		return value.TextIn(v) // text from the host is outside text (section 11, String)
	}
}

// prelude builds the table of prelude names for a program: the standard library, less the
// removed namespaces, plus the host namespaces. It reports what is wrong with what the host
// gave: a namespace, or a built-in package.
func (c config) prelude() (map[string]value.Value, []string, []check.HostNamespace, error) {
	if c.builtinErr != nil {
		return nil, nil, nil, c.builtinErr
	}
	table := make(map[string]value.Value, len(lib.Prelude())+len(c.namespaces))
	for k, v := range lib.Prelude() {
		table[k] = v
	}
	for _, name := range c.removed {
		delete(table, name)
	}
	var extra []string
	var decls []check.HostNamespace
	for _, ns := range c.namespaces {
		v, f, err := ns.build()
		if err != nil {
			return nil, nil, nil, err
		}
		table[ns.Name] = v
		extra = append(extra, ns.Name)
		decls = append(decls, check.HostNamespace{Name: ns.Name, Decls: f})
	}
	return table, extra, decls, nil
}

// Tag returns the tag of a record type of the program's prelude, as Runtime.Tag does, for a
// host that builds the arguments of a Func.Call outside any host function. The tags of a
// namespace's types are made anew by each Load, so two programs given the same Namespace
// do not share them.
func (p *Program) Tag(name string) (*value.Tag, bool) { return interp.RecordTag(p.prelude, name) }

// An Instance is a started program: its modules are initialized and its functions can be
// called from Go until Close.
type Instance struct {
	in *interp.Instance
}

// Start initializes the program's modules, the root last, and returns an Instance to call into.
// A root that is a script runs its body here, as Run would; a library runs only its
// initializers. The options given to Load apply, and options given here override them. It
// returns a *LoadError for a program that cannot run, as Run does.
func (p *Program) Start(ctx context.Context, opts ...Option) (*Instance, error) {
	if err := p.runnable(); err != nil {
		return nil, err
	}
	in, err := interp.Start(ctx, p.prog, p.cfg.with(opts).run(p.prelude))
	if err != nil {
		return nil, convertRunError(err)
	}
	return &Instance{in: in}, nil
}

// Func returns a top-level function of the root module, or false when there is none.
func (in *Instance) Func(name string) (*Func, bool) {
	v, ok := in.in.Lookup(name)
	if !ok {
		return nil, false
	}
	if _, ok := v.(value.Callable); !ok {
		return nil, false
	}
	return &Func{in: in.in, v: v, name: name}, true
}

// Value returns a top-level value of the root module, such as a var or a type's tag.
func (in *Instance) Value(name string) (value.Value, bool) { return in.in.Lookup(name) }

// Close stops the instance's goroutines.
func (in *Instance) Close() { in.in.Close() }

// A Func is an Ant function callable from Go.
type Func struct {
	in   *interp.Instance
	v    value.Value
	name string
}

// Call calls the function with positional arguments. An Ant panic comes back as a
// *PanicError, after being reported to the instance's stderr; Os.exit as an *ExitError.
// Strings in the arguments that are not UTF-8 are decoded as value.Text does, in place.
func (f *Func) Call(args ...value.Value) (value.Value, error) {
	for i, a := range args {
		args[i] = value.TextIn(a) // text from the host is outside text (section 11, String)
	}
	v, err := f.in.Call(f.v, args...)
	if err != nil {
		return nil, convertRunError(err)
	}
	return v, nil
}

// Value returns the function as an Ant value, for passing to other calls.
func (f *Func) Value() value.Value { return f.v }

func convertRunError(err error) error {
	switch e := err.(type) {
	case nil:
		return nil
	case *interp.PanicError:
		trace := make([]Frame, len(e.Trace))
		for i, f := range e.Trace {
			trace[i] = Frame{Function: f.Function, Pos: Position{Path: f.Path, Line: f.Pos.Line, Col: f.Pos.Col}}
		}
		return &PanicError{Message: e.Message, Trace: trace}
	case *interp.ExitError:
		return &ExitError{Status: e.Status}
	case *interp.ResultError:
		return &ResultError{Message: e.Message}
	}
	return err
}
