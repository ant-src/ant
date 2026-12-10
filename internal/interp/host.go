package interp

import (
	"context"
	"strings"

	"ant-lang.org/ast"
	"ant-lang.org/internal/loader"
	"ant-lang.org/value"
)

// Start creates an instance and initializes its modules, running a script root's body as Run
// does. The caller runs functions with Call and ends the instance with Close.
func Start(ctx context.Context, prog *loader.Program, cfg Config) (*Instance, error) {
	in := New(ctx, prog, cfg)
	g := in.newGoroutine(true)
	if err := in.runOn(func() { in.initModules(g) }); err != nil {
		in.Close()
		return nil, err
	}
	return in, nil
}

// runOn runs f on the calling Go goroutine, converting what ends it into an error: an Ant
// panic is reported and returned as a *PanicError.
func (in *Instance) runOn(f func()) (err error) {
	in.active.Add(1)
	defer in.active.Done()
	defer func() {
		if r := recover(); r != nil {
			err = in.endErr(r)
		}
	}()
	f()
	return nil
}

// Call calls an Ant function value with positional arguments, on the calling Go goroutine.
func (in *Instance) Call(fn value.Value, args ...value.Value) (v value.Value, err error) {
	g := in.newGoroutine(false)
	// The call has no site, so the function's body stands in for it, for a panic of the call
	// itself such as a parameter left without an argument.
	var at ast.Pos
	if f, ok := fn.(*Func); ok && f.Body != nil {
		at = f.Body.Pos
	}
	err = in.runOn(func() { v = g.callValue(fn, args, nil, at) })
	return v, err
}

// Lookup returns a top-level name of the root module.
func (in *Instance) Lookup(name string) (value.Value, bool) {
	v, ok := in.modules[in.prog.Root.Index].rec.Field(name)
	if !ok || v == value.Uninitialized {
		return nil, false
	}
	return v, true
}

// Close stops the instance: its goroutines find the flag at their next check, blocking calls
// see the cancelled context, and reports in progress get the grace period to finish.
func (in *Instance) Close() {
	in.finish(context.Canceled)
	in.stop(true)
}

// Tag returns the tag of the record type a prelude name names, as the running program has it.
// Inside a function of a built-in package, a name of a record type or an opaque type that the
// package declares is that type, which is in no prelude.
func (g *Goroutine) Tag(name string) (*value.Tag, bool) {
	if m := g.native; m != nil {
		if tag := m.tags[name]; tag != nil && (tag.Kind == value.RecordTag || tag.Kind == value.SyncTag) {
			return tag, true
		}
	}
	return RecordTag(g.in.cfg.Prelude, name)
}

// RecordTag finds the tag of a record type in a prelude table by its name, Name or Owner.Name,
// where the owner is a namespace or a type. It is false for a name that is not a record type: an
// alias, an opaque type, a named primitive, a function.
func RecordTag(prelude map[string]value.Value, name string) (*value.Tag, bool) {
	owner, member, qualified := strings.Cut(name, ".")
	v, ok := prelude[owner]
	if ok && qualified {
		switch o := v.(type) {
		case *value.Record:
			v, ok = o.Field(member)
		case *value.Tag:
			v, ok = o.Func(member)
		default:
			ok = false
		}
	}
	if tag, isTag := v.(*value.Tag); ok && isTag && tag.Kind == value.RecordTag {
		return tag, true
	}
	return nil, false
}

// Context returns the run's context, for blocking host functions.
func (g *Goroutine) Context() context.Context {
	if g.test != nil {
		return g.test.kill
	}
	return g.in.ctx
}
