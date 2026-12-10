package interp

import (
	"fmt"
	"slices"
	"strings"
	"sync/atomic"

	"ant-lang.org/ast"
	"ant-lang.org/value"
)

// ctl is how control leaves an expression: normally, or by return, break, or continue.
type ctl int

const (
	ctlNone ctl = iota
	ctlReturn
	ctlBreak
	ctlContinue
)

// loopUnwind carries a return out of a for body that a sequence function is running. Each run
// of a loop raises and catches its own, by identity, so when a body re-enters the same loop, as a
// recursive call does, each run catches only its own return.
type loopUnwind struct {
	v value.Value
}

// evalValue evaluates a top-level initializer. The parser rules out return, break, continue and
// try there, so the panic is only a guard.
func (g *Goroutine) evalValue(e ast.Expr, env *Env) value.Value {
	v, c := g.eval(e, env)
	if c != ctlNone {
		g.panicf(e.Position(), "try met %s in a top-level initializer, which has no function to return it from", value.Render(v))
	}
	return v
}

func (g *Goroutine) evalStmts(stmts []ast.Stmt, env *Env) (value.Value, ctl) {
	var last value.Value = value.Void
	debug := g.d != nil
	for _, s := range stmts {
		if debug {
			g.stopPoint(env, ast.Start(s))
		}
		switch st := s.(type) {
		case *ast.VarDecl:
			v, c := g.eval(st.Init, env)
			if c != ctlNone {
				return v, c
			}
			g.bind(st.Target, v, env)
			last = value.Void
		case *ast.TypeDecl:
			last = value.Void // bound when the block started
		case ast.Expr:
			v, c := g.eval(st, env)
			if c != ctlNone {
				return v, c
			}
			last = v
		}
	}
	return last, ctlNone
}

func (g *Goroutine) evalBlock(b *ast.Block, env *Env) (value.Value, ctl) {
	if b.Scope != nil {
		env = newEnv(b.Scope, env)
	}
	if len(b.Types) > 0 {
		g.in.bindLocalTypes(b, env)
	}
	if !b.HasDefer {
		return g.evalStmts(b.Stmts, env)
	}
	return g.evalDeferBlock(b, env, nil)
}

// evalDeferBlock runs a block that registers deferred blocks, and runs them in reverse order
// when the block exits, whether normally, by control transfer, or by a panic. A panic in a
// deferred block replaces the one in progress. before, when set, runs as the block exits, ahead
// of its deferred blocks: a test's body cancels its context there (section 12, Running a test).
func (g *Goroutine) evalDeferBlock(b *ast.Block, env *Env, before func()) (v value.Value, c ctl) {
	frame := &deferFrame{}
	g.defers = append(g.defers, frame)
	defer func() {
		g.defers = g.defers[:len(g.defers)-1]
		if before != nil {
			before()
		}
		r := recover()
		if _, exiting := r.(*exitSignal); exiting {
			panic(r)
		}
		for i := len(frame.list) - 1; i >= 0; i-- {
			if p := g.runDeferred(frame.list[i]); p != nil {
				if _, skip := p.(*skipSignal); skip && r != nil {
					continue // Test.skip is not a panic: what is unwinding goes on (section 11, Test)
				}
				if _, exiting := p.(*exitSignal); exiting {
					panic(p) // Os.exit in a deferred block runs none of the rest
				}
				r = p
			}
		}
		if r != nil {
			panic(r)
		}
	}()
	return g.evalStmts(b.Stmts, env)
}

func (g *Goroutine) runDeferred(d deferred) (p any) {
	defer func() { p = recover() }()
	g.evalBlock(d.body, newEnv(&d.scope.BlockScope, d.env))
	return nil
}

// eval evaluates an expression. It is one function, with no wrapper around the switch, because
// every expression of a program passes through it: a second call on the way costs about a tenth
// of a run.
func (g *Goroutine) eval(e ast.Expr, env *Env) (value.Value, ctl) {
	if rec := g.rec; rec != nil && rec.at != e {
		return g.evalRecorded(e, env) // an assert's condition (assert.go)
	}
	switch e := e.(type) {
	case *ast.Ident:
		return g.ident(e, env), ctlNone
	case *ast.IntLit:
		if e.Typed != nil {
			return e.Typed, ctlNone
		}
		return e.Value, ctlNone
	case *ast.FloatLit:
		if e.Typed != nil {
			return e.Typed, ctlNone
		}
		return e.Value, ctlNone
	case *ast.StringLit:
		return e.Value, ctlNone
	case *ast.RegexLit:
		return e.Pattern, ctlNone
	case *ast.DurationLit:
		return e.Value, ctlNone
	case *ast.BoolLit:
		return e.Value, ctlNone
	case *ast.NullLit:
		return value.Null, ctlNone
	case *ast.VoidLit:
		return value.Void, ctlNone
	case *ast.Html:
		return g.html(e, env)
	case *ast.Template:
		var sb strings.Builder
		for _, p := range e.Parts {
			if p.Expr == nil {
				sb.WriteString(p.Text)
				continue
			}
			v, c := g.eval(p.Expr, env)
			if c != ctlNone {
				return v, c
			}
			sb.WriteString(value.Render(v))
		}
		return sb.String(), ctlNone
	case *ast.RecordLit:
		return g.recordLit(e, env)
	case *ast.MapLit:
		m := value.NewMap()
		for _, en := range e.Entries {
			k, c := g.eval(en.Key, env)
			if c != ctlNone {
				return k, c
			}
			v, c := g.eval(en.Value, env)
			if c != ctlNone {
				return v, c
			}
			m.Set(k, v)
		}
		return m, ctlNone
	case *ast.ArrayLit:
		elems := make([]value.Value, 0, len(e.Elems))
		for _, el := range e.Elems {
			v, c := g.eval(el.Value, env)
			if c != ctlNone {
				return v, c
			}
			if el.Spread {
				arr, ok := v.(*value.Array)
				if !ok {
					g.panicf(el.Value.Position(), "a spread in an array literal needs an array, got %s", value.Describe(v))
				}
				elems = append(elems, arr.Values()...)
			} else {
				elems = append(elems, v)
			}
		}
		return value.NewArray(elems), ctlNone
	case *ast.Lambda:
		return &Func{Body: e.Body, Scope: e.Scope, Env: env, Lambda: true}, ctlNone
	case *ast.FuncLit:
		return &Func{Params: e.Params, Body: e.Body, Scope: e.Scope, Env: env}, ctlNone
	case *ast.Field, *ast.Index, *ast.Call:
		v, c, _ := g.postfix(e, env)
		return v, c
	case *ast.Unary:
		return g.unary(e, env)
	case *ast.Binary:
		return g.binary(e, env)
	case *ast.Is:
		return g.is(e, env)
	case *ast.TypeExpr:
		return g.typeExpr(e, env), ctlNone
	case *ast.Assign:
		return g.assign(e, env)
	case *ast.Select:
		return g.selectExpr(e, env)
	case *ast.If:
		cond, c := g.eval(e.Cond, env)
		if c != ctlNone {
			return cond, c
		}
		b, ok := cond.(bool)
		if !ok {
			g.panicf(e.Cond.Position(), "an if condition must be a bool, got %s", value.Describe(cond))
		}
		if b {
			return g.evalBlock(e.Then, env)
		}
		switch el := e.Else.(type) {
		case *ast.If:
			return g.eval(el, env)
		case *ast.Block:
			return g.evalBlock(el, env)
		}
		return value.Void, ctlNone
	case *ast.While:
		for {
			g.check()
			cond, c := g.eval(e.Cond, env)
			if c != ctlNone {
				return cond, c
			}
			b, ok := cond.(bool)
			if !ok {
				g.panicf(e.Cond.Position(), "a while condition must be a bool, got %s", value.Describe(cond))
			}
			if !b {
				return value.Void, ctlNone
			}
			v, c := g.evalBlock(e.Body, env)
			switch c {
			case ctlBreak:
				return value.Void, ctlNone
			case ctlReturn:
				return v, c
			}
		}
	case *ast.For:
		return g.forLoop(e, env)
	case *ast.Go:
		body, scope := e.Body, e.Scope
		path, pos := env.mod.path, e.Pos
		g.spawn(path, pos, func(ng *Goroutine) {
			if ng.d != nil {
				ng.enterAnt()
			}
			// the block is the goroutine's root frame, so its panics report a position
			ng.push("go block", path, pos)
			defer ng.pop()
			genv := newEnv(&scope.BlockScope, env)
			genv.frame = ng.stack[len(ng.stack)-1].id
			ng.evalBlock(body, genv)
		})
		return value.Void, ctlNone
	case *ast.Test:
		g.subtest(e, env)
		return value.Void, ctlNone
	case *ast.Defer:
		if len(g.defers) == 0 {
			g.panicf(e.Pos, "defer outside a block")
		}
		top := g.defers[len(g.defers)-1]
		top.list = append(top.list, deferred{body: e.Body, scope: e.Scope, env: env})
		return value.Void, ctlNone
	case *ast.Return:
		if e.Value == nil {
			return value.Void, ctlReturn
		}
		v, c := g.eval(e.Value, env)
		if c != ctlNone {
			return v, c
		}
		return v, ctlReturn
	case *ast.Break:
		return nil, ctlBreak
	case *ast.Continue:
		return nil, ctlContinue
	case *ast.Block:
		return g.evalBlock(e, env)
	case *ast.Placeholder:
		g.panicf(e.Pos, "a ... placeholder cannot run")
	}
	g.panicf(e.Position(), "internal error: cannot evaluate %T", e)
	return nil, ctlNone
}

// ---- names

func (g *Goroutine) ident(e *ast.Ident, env *Env) value.Value {
	switch e.Ref.Kind {
	case ast.RefLocal:
		v := env.up(e.Ref.Depth).get(ast.Slot{Index: e.Ref.Index, Shared: e.Ref.Shared})
		if v == value.Uninitialized {
			g.panicf(e.Pos, "%s is read before its initializer has run", e.Name)
		}
		return v
	case ast.RefModule:
		v := env.mod.get(e.Ref.Index)
		if v == value.Uninitialized {
			g.panicf(e.Pos, "%s is read before its initializer has run", e.Name)
		}
		return v
	case ast.RefImport:
		return g.importValue(env, e.Ref, e.Pos)
	case ast.RefPrelude:
		v, ok := g.in.cfg.Prelude[e.Name]
		if !ok {
			g.panicf(e.Pos, "%s is not available in this run", e.Name)
		}
		return v
	case ast.RefDiscard:
		// in a session, _ reads the result of the last input that had one (section 10)
		if v, ok := g.in.lastResult(); ok {
			return v
		}
		g.panicf(e.Pos, "_ cannot be read")
	}
	g.panicf(e.Pos, "%s is not defined", e.Name)
	return nil
}

func (g *Goroutine) assignIdent(e *ast.Ident, v value.Value, env *Env) {
	switch e.Ref.Fixed {
	case ast.Assignable:
	case ast.FixedLet:
		g.panicf(e.Pos, "assignment to let name %s", e.Name)
	default:
		g.panicf(e.Pos, "assignment to let name %s, %s", e.Name, e.Ref.Fixed.What())
	}
	switch e.Ref.Kind {
	case ast.RefLocal:
		target := env.up(e.Ref.Depth)
		slot := ast.Slot{Index: e.Ref.Index, Shared: e.Ref.Shared}
		if target.get(slot) == value.Uninitialized {
			g.panicf(e.Pos, "%s is assigned before its initializer has run", e.Name)
		}
		target.set(slot, v)
	case ast.RefModule:
		if env.mod.get(e.Ref.Index) == value.Uninitialized {
			g.panicf(e.Pos, "%s is assigned before its initializer has run", e.Name)
		}
		env.mod.set(e.Ref.Index, v)
	case ast.RefImport:
		ir := env.mod.importAt(e.Ref.Index)
		if ir.namespace {
			g.panicf(e.Pos, "cannot assign to the namespace %s", e.Name)
		}
		if ir.rec.Tag.Fixed[e.Ref.Name] {
			g.panicf(e.Pos, "assignment to let name %s of %s", e.Name, ir.rec.Tag.Name)
		}
		if !ir.rec.SetField(e.Ref.Name, v) {
			g.panicf(e.Pos, "%s has no export %s", ir.rec.Tag.Name, e.Ref.Name)
		}
	case ast.RefPrelude:
		g.panicf(e.Pos, "cannot assign to the prelude name %s", e.Name)
	case ast.RefDiscard:
	default:
		g.panicf(e.Pos, "%s is not defined", e.Name)
	}
}

// ---- postfix chains

// postfix evaluates a field read, index, or call, skipping the rest of the chain after a ?.
// that met null. The third result reports that skip to the next link; a chain in parentheses
// never reports one.
func (g *Goroutine) postfix(e ast.Expr, env *Env) (value.Value, ctl, bool) {
	switch x := e.(type) {
	case *ast.Field:
		recv, c, skip := g.postfix(x.X, env)
		if c != ctlNone {
			return recv, c, false
		}
		if skip || (x.Optional && recv == value.Null) {
			return value.Null, ctlNone, !x.Grouped
		}
		return g.field(recv, x.Name, x.Pos), ctlNone, false
	case *ast.Index:
		recv, c, skip := g.postfix(x.X, env)
		if c != ctlNone {
			return recv, c, false
		}
		if skip || (x.Optional && recv == value.Null) {
			return value.Null, ctlNone, !x.Grouped
		}
		idx, c := g.eval(x.Index, env)
		if c != ctlNone {
			return idx, c, false
		}
		return g.index(recv, idx, x.Pos), ctlNone, false
	case *ast.Call:
		if x.Assert != nil {
			v, c := g.assert(x, env)
			return v, c, false
		}
		args := make([]value.Value, 0, len(x.Args))
		var names []string
		rest := x.Args
		if x.Pipe {
			v, c := g.eval(x.Args[0].Value, env)
			if c != ctlNone {
				return v, c, false
			}
			if x.Stage && g.d != nil {
				g.stagePoint(env, x.Bar, v)
			}
			args = append(args, v)
			rest = x.Args[1:]
		}
		var fn value.Value
		var skip bool
		if fld, ok := x.Fn.(*ast.Field); ok && !fld.Grouped {
			// A call through a dot: the field when the receiver has one, else the function of
			// the receiver's namespace with the receiver first (section 5, Calls through .). In
			// parentheses, (x.f)(), it is a field read.
			recv, c, skipped := g.postfix(fld.X, env)
			if c != ctlNone {
				return recv, c, false
			}
			if skipped || (fld.Optional && recv == value.Null) {
				return value.Null, ctlNone, !x.Grouped
			}
			var withRecv bool
			fn, withRecv = g.member(recv, fld.Name, fld.Pos)
			if withRecv {
				args = append([]value.Value{recv}, args...)
				if g.rec != nil {
					g.rec.keep(fld.X, recv) // an assert shows the receiver as an argument
				}
			}
		} else {
			var c ctl
			fn, c, skip = g.postfix(x.Fn, env)
			if c != ctlNone {
				return fn, c, false
			}
		}
		if skip || (x.Optional && fn == value.Null) {
			return value.Null, ctlNone, !x.Grouped
		}
		for _, a := range rest {
			v, c := g.eval(a.Value, env)
			if c != ctlNone {
				return v, c, false
			}
			if a.Name != "" && names == nil {
				names = make([]string, len(args), len(x.Args)+1)
			}
			args = append(args, v)
			if names != nil {
				names = append(names, a.Name)
			}
		}
		return g.callValue(fn, args, names, x.Pos), ctlNone, false
	default:
		v, c := g.eval(e, env)
		return v, c, false
	}
}

func (g *Goroutine) field(recv value.Value, name string, pos ast.Pos) value.Value {
	switch x := recv.(type) {
	case *value.Record:
		v, ok := x.Field(name)
		if !ok {
			g.panicf(pos, "%s has no field %s", x.Tag.Name, name)
		}
		if v == value.Uninitialized {
			g.panicf(pos, "%s is read before its initializer has run", name)
		}
		return v
	case *value.Tag:
		fn, ok := x.Func(name)
		if !ok {
			g.panicf(pos, "%s has no function %s", x.Name, name)
		}
		return fn
	case *value.Constructor:
		fn, ok := x.Tag.Func(name)
		if !ok {
			g.panicf(pos, "%s has no function %s", x.Tag.Name, name)
		}
		return fn
	}
	g.panicf(pos, "%s is not a record, so it has no field %s", value.Describe(recv), name)
	return nil
}

// member finds what a call x.name(...) calls (section 5, Calls through .): the field name of
// recv when it has one, as field reads it, or else the function name of recv's namespace, which
// the call passes recv to first, as the second result reports. A tag, a constructor, a module
// record or a prelude namespace holds its functions as fields, so a miss on one is field's panic.
func (g *Goroutine) member(recv value.Value, name string, pos ast.Pos) (value.Value, bool) {
	if r, ok := recv.(*value.Record); ok {
		if v, ok := r.Field(name); ok {
			if v == value.Uninitialized {
				g.panicf(pos, "%s is read before its initializer has run", name)
			}
			return v, false
		}
	} else if _, isTag := recv.(*value.Tag); isTag {
		return g.field(recv, name, pos), false
	} else if _, isCtor := recv.(*value.Constructor); isCtor {
		return g.field(recv, name, pos), false
	}
	ns := g.namespaceOf(recv)
	if ns == nil {
		if _, ok := recv.(*value.Record); ok {
			return g.field(recv, name, pos), false
		}
		g.panicf(pos, "%s has no field or function %s", value.Describe(recv), name)
	}
	var fn value.Value
	var ok bool
	switch x := ns.(type) {
	case *value.Record:
		fn, ok = x.Field(name)
	case *value.Tag:
		fn, ok = x.Func(name)
	}
	if !ok {
		g.panicf(pos, "%s has no field or function %s", value.Describe(recv), name)
	}
	return fn, true
}

// namespaceOf is the namespace a call through a dot reads a function from for a value (section
// 5, Calls through .): the tag of a value of a user type, which holds the functions declared on
// it, or the prelude namespace the table of section 5 gives a built-in value, nil for a number,
// bool, null or void, which have none, and nil for a record that is itself a namespace.
func (g *Goroutine) namespaceOf(recv value.Value) value.Value {
	prelude := g.in.cfg.Prelude
	named := func(name string) value.Value {
		if i := strings.IndexByte(name, '.'); i > 0 {
			if ns, ok := prelude[name[:i]]; ok {
				return ns // a type a prelude namespace declares, Time.Instant or File.Handle
			}
		}
		if ns, ok := prelude[name]; ok {
			return ns
		}
		return nil
	}
	switch x := recv.(type) {
	case *value.Record:
		if x.Tag == value.OkTag || x.Tag == value.ErrTag {
			return prelude["Result"]
		}
		if x.Tag.Namespace != value.NotNamespace {
			// The field read says what is missing. A module's tag is named by its path, which
			// is no type's name, though Os.ant reads like one.
			return nil
		}
		if ns := named(x.Tag.Name); ns != nil {
			return ns
		}
		if x.Tag.Body != nil {
			return x.Tag // a user type, whose tag holds its functions
		}
		return nil // a record of no named type
	case *value.Tagged:
		if ns := named(x.Tag.Name); ns != nil {
			return ns
		}
		return x.Tag
	case string:
		return prelude["String"]
	case *value.Array:
		return prelude["Array"]
	case *value.Map:
		return prelude["Map"]
	case *value.Set:
		return prelude["Set"]
	case *value.Bytes:
		return prelude["Bytes"]
	case *value.Html:
		return prelude["Html"]
	case *value.Regex:
		return prelude["Regex"]
	case value.Time:
		return named(x.TimeType())
	case *value.Opaque:
		return x.Tag // an opaque type of a built-in package, whose tag holds its functions
	case value.Sync:
		name := x.SyncName()
		if ns := named(name); ns != nil {
			return ns
		}
		return prelude[name]
	case value.Callable:
		return prelude["Iter"] // a sequence (section 11, Iter)
	case value.TypeValue, value.Declaration, *value.Reflected:
		return prelude["Reflect"]
	}
	return nil
}

func (g *Goroutine) index(recv, idx value.Value, pos ast.Pos) value.Value {
	switch x := recv.(type) {
	case *value.Array:
		i, ok := idx.(int64)
		if !ok {
			g.panicf(pos, "an array index must be an int, got %s", value.Describe(idx))
		}
		v, ok := x.Get(int(i))
		if !ok {
			g.panicf(pos, "index %d out of range for an array of length %d", i, x.Len())
		}
		return v
	case *value.Map:
		v, ok := x.Get(idx)
		if !ok {
			return value.Null
		}
		return v
	case *value.Bytes:
		i, ok := idx.(int64)
		if !ok {
			g.panicf(pos, "an index of Bytes must be an int, got %s", value.Describe(idx))
		}
		c, ok := x.Get(int(i))
		if !ok {
			g.panicf(pos, "index %d out of range for Bytes of length %d", i, x.Len())
		}
		return c
	}
	g.panicf(pos, "%s is not an array, a map, or Bytes, so it cannot be indexed", value.Describe(recv))
	return nil
}

// ---- calls

// Call calls an Ant function value from a builtin.
func (g *Goroutine) Call(fn value.Value, args ...value.Value) value.Value {
	if g.d != nil {
		g.enterAnt()
		defer g.leaveAnt()
	}
	return g.callValue(fn, args, nil, g.pos)
}

func (g *Goroutine) callValue(fn value.Value, args []value.Value, names []string, pos ast.Pos) value.Value {
	g.check()
	switch f := fn.(type) {
	case *Func:
		if f.Native != nil {
			return g.callNative(f, args, names, pos)
		}
		return g.callFunc(f, args, names, pos)
	case *Builtin:
		return g.callBuiltin(f, args, names, pos)
	case *value.Constructor:
		if len(args) != 1 || names != nil {
			g.panicf(pos, "the constructor %s takes exactly one positional argument", f.Tag.Name)
		}
		if value.KindOf(args[0]) != f.Tag.Base {
			g.panicf(pos, "%s needs %s, got %s", f.Tag.Name, withArticle(f.Tag.Base.String()), value.Describe(args[0]))
		}
		return &value.Tagged{Tag: f.Tag, Payload: args[0]}
	}
	if t, isType := fn.(*value.Tag); isType {
		g.panicf(pos, "%s is a type, not a function", t.Name) // as ant check says
	}
	g.panicf(pos, "%s is not a function and cannot be called", value.Describe(fn))
	return nil
}

func (g *Goroutine) push(name, path string, pos ast.Pos) {
	if len(g.stack) >= maxDepth {
		g.panicf(pos, "call depth exceeded %d", maxDepth)
	}
	f := frame{Frame: Frame{Function: name, Path: path, Pos: pos}, rec: g.rec}
	if d := g.d; d != nil {
		f.id = d.frames.Add(1)
	}
	g.stack = append(g.stack, f)
	g.rec = nil // a called function holds no part of the condition being recorded
}

func (g *Goroutine) pop() {
	n := len(g.stack) - 1
	g.rec = g.stack[n].rec
	g.stack = g.stack[:n]
}

func (g *Goroutine) callFunc(f *Func, args []value.Value, names []string, pos ast.Pos) value.Value {
	// The arguments are matched to parameters before the frame is pushed, so that an arity
	// panic is reported at the call site, in the caller, with no frame of the callee. A call
	// with no caller, a host's call, has only the callee's frame to name. A callback a builtin
	// calls on a goroutine of its own, as Parallel.map does, is matched in a frame of the
	// builtin's caller at its call, so the panic names that call, as Array.map's does.
	root := len(g.stack) == 0
	spawned := root && g.startFunc != ""
	at := pos
	if spawned {
		g.push(g.startFunc, g.startPath, g.startPos)
		at, root = g.startPos, false
	}
	if root {
		g.push(f.FuncName(), f.Env.mod.path, pos)
		defer g.pop()
	}
	// exact is the common call: positional arguments, one for every parameter, which binds in
	// order and needs no matching.
	exact := !f.Lambda && names == nil && len(args) == len(f.Params)
	var slots []int // the parameter each argument fills
	var filled []bool
	if f.Lambda {
		if names != nil {
			g.panicf(at, "a lambda takes no named arguments")
		}
		if len(args) > 1 {
			g.panicf(at, "a lambda takes at most one argument, got %d", len(args))
		}
	} else if !exact {
		slots, filled = g.matchParams(f, args, names, at)
	}
	if spawned {
		g.pop()
	}
	if !root {
		g.push(f.FuncName(), f.Env.mod.path, pos)
		defer g.pop()
	}
	env := newEnv(&f.Scope.BlockScope, f.Env)
	if g.d != nil {
		env.frame = g.stack[len(g.stack)-1].id
	}
	switch {
	case f.Lambda:
		x := value.Void
		if len(args) == 1 {
			x = args[0]
		}
		env.set(f.Scope.X, x)
	case exact:
		for i, a := range args {
			env.set(f.Params[i].Slot, a)
		}
	default:
		for i, a := range args {
			env.set(f.Params[slots[i]].Slot, a)
		}
		for i := range f.Params {
			if filled[i] {
				continue
			}
			p := &f.Params[i]
			v, c := g.eval(p.Default, env)
			if c == ctlReturn {
				return v // a try in the default returned the Err from the callee
			}
			env.set(p.Slot, v)
		}
	}
	v, _ := g.evalBlock(f.Body, env)
	return v
}

// callNative calls a function of a built-in package (packages.md section 12). Its arguments are
// matched and its defaults evaluated as callFunc does for a declared function, so a caller
// cannot tell the two apart, and the Go function then runs as a builtin does: with no frame of
// its own, so that its panic is reported at the call.
func (g *Goroutine) callNative(f *Func, args []value.Value, names []string, pos ast.Pos) value.Value {
	if names != nil || len(args) != len(f.Params) {
		slots, filled := g.matchParams(f, args, names, pos)
		env := newEnv(&f.Scope.BlockScope, f.Env)
		ordered := make([]value.Value, len(f.Params))
		for i, a := range args {
			ordered[slots[i]] = a
			env.set(f.Params[slots[i]].Slot, a)
		}
		for i := range f.Params {
			if filled[i] {
				continue
			}
			p := &f.Params[i]
			v, c := g.eval(p.Default, env)
			if c == ctlReturn {
				return v // a try in the default returned the Err from the callee
			}
			env.set(p.Slot, v)
			ordered[i] = v
		}
		args = ordered
	}
	if d := g.d; d != nil {
		if n := len(g.stack); n > 0 && !g.stack[n-1].atStop {
			d.mu.Lock()
			g.stack[n-1].at = pos
			d.mu.Unlock()
		}
		g.leaveAnt()
		defer g.enterAnt()
	}
	savedPos, savedNative := g.pos, g.native
	g.pos, g.native = pos, f.Env.mod
	defer func() { g.pos, g.native = savedPos, savedNative }()
	return f.Native(g, args)
}

// matchParams matches a call's arguments to f's parameters, the positional ones first and then
// the named ones, and panics on an argument too many, an unknown or repeated name, or a required
// parameter left unfilled. It returns the parameter of each argument and which were filled.
func (g *Goroutine) matchParams(f *Func, args []value.Value, names []string, pos ast.Pos) (slots []int, filled []bool) {
	slots = make([]int, len(args))
	filled = make([]bool, len(f.Params))
	np := 0
	for i := range args {
		if names != nil && names[i] != "" {
			break
		}
		np++
	}
	if np > len(f.Params) {
		required := 0
		for _, p := range f.Params {
			if p.Default == nil {
				required++
			}
		}
		if required < len(f.Params) {
			g.panicf(pos, "%s takes %d to %d arguments, got %d", f.FuncName(), required, len(f.Params), np)
		}
		g.panicf(pos, "%s takes %s, got %d", f.FuncName(), plural(len(f.Params), "argument"), np)
	}
	for i := 0; i < np; i++ {
		slots[i] = i
		filled[i] = true
	}
	for i := np; i < len(args); i++ {
		idx := -1
		for j := range f.Params {
			if f.Params[j].Name == names[i] {
				idx = j
				break
			}
		}
		if idx < 0 {
			g.panicf(pos, "%s has no parameter %s", f.FuncName(), names[i])
		}
		if filled[idx] {
			g.panicf(pos, "the parameter %s is given twice", names[i])
		}
		slots[i] = idx
		filled[idx] = true
	}
	for i := range f.Params {
		if !filled[i] && f.Params[i].Default == nil {
			g.panicf(pos, "%s needs an argument for %s", f.FuncName(), f.Params[i].Name)
		}
	}
	return slots, filled
}

func (g *Goroutine) callBuiltin(f *Builtin, args []value.Value, names []string, pos ast.Pos) value.Value {
	if d := g.d; d != nil {
		// A frame waiting in its first builtin before any stop point, as a parameter's or a
		// field's default runs, is at the call.
		if n := len(g.stack); n > 0 && !g.stack[n-1].atStop {
			d.mu.Lock()
			g.stack[n-1].at = pos
			d.mu.Unlock()
		}
		g.leaveAnt()
		defer g.enterAnt()
	}
	if names != nil || len(args) != len(f.Params) {
		params := g.matchBuiltin(f.Name, f.Params, f.Optional, names, len(args), pos)
		ordered := make([]value.Value, len(f.Params))
		for i, a := range args {
			ordered[params[i]] = a
		}
		args = ordered
	}
	saved := g.pos
	g.pos = pos
	defer func() { g.pos = saved }()
	return f.Fn(g, args)
}

// matchBuiltin matches n arguments, named by names or all positional when names is nil, to the
// parameters of a builtin whose last optional ones may be left out. It returns the parameter
// each argument fills, and panics on an argument too many, an unknown or repeated name, or a
// required parameter left unfilled.
func (g *Goroutine) matchBuiltin(name string, params []string, optional int, names []string, n int, pos ast.Pos) []int {
	if names == nil {
		if n < len(params)-optional || n > len(params) {
			if optional > 0 {
				g.panicf(pos, "%s takes %d to %d arguments, got %d", name, len(params)-optional, len(params), n)
			}
			g.panicf(pos, "%s takes %s, got %d", name, plural(len(params), "argument"), n)
		}
		slots := make([]int, n)
		for i := range slots {
			slots[i] = i
		}
		return slots
	}
	slots := make([]int, n)
	filled := make([]bool, len(params))
	for i := range n {
		idx := i
		if names[i] == "" {
			if i >= len(params) {
				g.panicf(pos, "%s takes %s, got %d", name, plural(len(params), "argument"), n)
			}
		} else {
			idx = slices.Index(params, names[i])
			if idx < 0 {
				g.panicf(pos, "%s has no parameter %s", name, names[i])
			}
			if filled[idx] {
				g.panicf(pos, "the parameter %s is given twice", names[i])
			}
		}
		slots[i] = idx
		filled[idx] = true
	}
	for i, ok := range filled {
		if !ok && i < len(params)-optional {
			g.panicf(pos, "%s needs an argument for %s", name, params[i])
		}
	}
	return slots
}

// ---- literals

func (g *Goroutine) recordLit(e *ast.RecordLit, env *Env) (value.Value, ctl) {
	head, c := g.eval(e.Head, env)
	if c != ctlNone {
		return head, c
	}
	tag, ok := head.(*value.Tag)
	if !ok || tag.Kind != value.RecordTag {
		name := value.Describe(head)
		if ok {
			name = tag.Name
		}
		g.panicf(e.Pos, "%s is not a record type, so it has no literal", name)
	}
	vals := make([]value.Value, len(tag.Fields))
	for _, en := range e.Entries {
		if en.Spread != nil {
			v, c := g.eval(en.Spread, env)
			if c != ctlNone {
				return v, c
			}
			src, ok := v.(*value.Record)
			if !ok {
				g.panicf(en.Pos, "a spread in a record literal needs a record, got %s", value.Describe(v))
			}
			for i, name := range src.Tag.Fields {
				idx, ok := tag.FieldIndex(name)
				if !ok {
					g.panicf(en.Pos, "%s has no field %s", tag.Name, name)
				}
				vals[idx] = src.Get(i)
			}
			continue
		}
		v, c := g.eval(en.Value, env)
		if c != ctlNone {
			return v, c
		}
		idx, ok := tag.FieldIndex(en.Name)
		if !ok {
			g.panicf(en.Pos, "%s has no field %s", tag.Name, en.Name)
		}
		vals[idx] = v
	}
	g.fillDefaults(tag, vals, e.Pos)
	return value.NewRecord(tag, vals), ctlNone
}

// fillDefaults gives each field still without a value its default, in declaration order, each
// evaluated afresh in the scope of the type's declaration as if called from the literal at pos
// (section 12, Record literal).
func (g *Goroutine) fillDefaults(tag *value.Tag, vals []value.Value, pos ast.Pos) {
	for i, v := range vals {
		if v != nil {
			continue
		}
		d, ok := g.fieldDefault(tag, i, pos)
		if !ok {
			g.panicf(pos, "%s literal is missing the field %s", tag.Name, tag.Fields[i])
		}
		vals[i] = d
	}
}

// HasDefault reports whether field i of a record tag declares a default.
func HasDefault(tag *value.Tag, i int) bool {
	switch d := tag.Defaults.(type) {
	case *fieldDefaults:
		return d.exprs[i] != nil
	case NativeDefaults:
		return d[i] != nil
	}
	return false
}

// FillDefaults fills each nil slot of vals from the tag's defaults, as a record literal at the
// current call does; a field without a default panics. It is how Reflect.makeRecord fills the
// fields it was not given.
func (g *Goroutine) FillDefaults(tag *value.Tag, vals []value.Value) {
	g.fillDefaults(tag, vals, g.pos)
}

// fieldDefault evaluates the default of field i of a record tag afresh, as a literal at pos
// would (section 4, Field defaults), or reports that the field has none.
func (g *Goroutine) fieldDefault(tag *value.Tag, i int, pos ast.Pos) (value.Value, bool) {
	switch d := tag.Defaults.(type) {
	case *fieldDefaults:
		if d.exprs[i] != nil {
			return g.evalDefault(tag.Name+"."+tag.Fields[i], d.exprs[i], d.env, pos), true
		}
	case NativeDefaults:
		if d[i] != nil {
			return d[i](), true
		}
	}
	return nil, false
}

// evalDefault evaluates a field default as a call, so a default that builds its own type
// reaches the call-depth limit (section 12, Runtime panics).
func (g *Goroutine) evalDefault(field string, e ast.Expr, env *Env, pos ast.Pos) value.Value {
	g.push("default of "+field, env.mod.path, pos)
	defer g.pop()
	return g.evalValue(e, env)
}

// ---- operators

func (g *Goroutine) unary(e *ast.Unary, env *Env) (value.Value, ctl) {
	v, c := g.eval(e.X, env)
	if c != ctlNone {
		return v, c
	}
	switch e.Op {
	case "-":
		r, err := value.Neg(v)
		if err != nil {
			g.panicf(e.Pos, "%s", err)
		}
		return r, ctlNone
	case "!":
		b, ok := v.(bool)
		if !ok {
			g.panicf(e.Pos, "! needs a bool, got %s", value.Describe(v))
		}
		return !b, ctlNone
	case "try":
		rec, ok := v.(*value.Record)
		if ok && rec.Tag == value.OkTag {
			return rec.Get(0), ctlNone
		}
		if ok && rec.Tag == value.ErrTag {
			return value.Err(rec.Get(0)), ctlReturn
		}
		g.panicf(e.Pos, "try needs an Ok or an Err, got %s", value.Describe(v))
	}
	g.panicf(e.Pos, "internal error: unary %s", e.Op)
	return nil, ctlNone
}

func (g *Goroutine) binary(e *ast.Binary, env *Env) (value.Value, ctl) {
	l, c := g.eval(e.X, env)
	if c != ctlNone {
		return l, c
	}
	switch e.Op {
	case "&&", "||":
		lb, ok := l.(bool)
		if !ok {
			g.panicf(e.Pos, "%s needs a bool on the left, got %s", e.Op, value.Describe(l))
		}
		if (e.Op == "&&") != lb {
			return lb, ctlNone
		}
		r, c := g.eval(e.Y, env)
		if c != ctlNone {
			return r, c
		}
		rb, ok := r.(bool)
		if !ok {
			g.panicf(e.Pos, "%s needs a bool on the right, got %s", e.Op, value.Describe(r))
		}
		return rb, ctlNone
	case "??":
		if l != value.Null {
			return l, ctlNone
		}
		return g.eval(e.Y, env)
	}
	r, c := g.eval(e.Y, env)
	if c != ctlNone {
		return r, c
	}
	return g.arith(e.Op, l, r, e.Pos), ctlNone
}

func (g *Goroutine) arith(op string, l, r value.Value, pos ast.Pos) value.Value {
	switch op {
	case "==":
		return value.Equal(l, r)
	case "!=":
		return !value.Equal(l, r)
	case "<", "<=", ">", ">=":
		b, err := value.Compare(op, l, r)
		if err != nil {
			g.panicf(pos, "%s", err)
		}
		return b
	}
	v, err := value.Binary(op, l, r)
	if err != nil {
		g.panicf(pos, "%s", err)
	}
	return v
}

func (g *Goroutine) is(e *ast.Is, env *Env) (value.Value, ctl) {
	v, c := g.eval(e.X, env)
	if c != ctlNone {
		return v, c
	}
	if e.Kind != "" {
		k, _ := value.KindByName(e.Kind)
		return value.KindOf(v) == k, ctlNone
	}
	t, c := g.eval(e.Path, env)
	if c != ctlNone {
		return t, c
	}
	switch tag := t.(type) {
	case *value.Tag:
		if tag.Kind == value.TimeTag {
			tv, ok := v.(value.Time)
			return ok && tv.TimeType() == tag.Name, ctlNone
		}
		if tag.Kind == value.RegexTag {
			_, ok := v.(*value.Regex)
			return ok, ctlNone
		}
		if tag.Kind != value.RecordTag {
			g.panicf(e.Pos, "is needs a record type, a named primitive type, a time type or Regex.Pattern; %s is not one", tag.Name)
		}
		r, ok := v.(*value.Record)
		return ok && r.Tag == tag, ctlNone
	case *value.Constructor:
		tv, ok := v.(*value.Tagged)
		return ok && tv.Tag == tag.Tag, ctlNone
	}
	g.panicf(e.Pos, "the right side of is must be a type, got %s", value.Describe(t))
	return nil, ctlNone
}

// ---- assignment

// assign evaluates the target's receiver and index, then for a compound assignment its current
// value, then the right side, and stores (section 5).
func (g *Goroutine) assign(e *ast.Assign, env *Env) (value.Value, ctl) {
	if t, ok := e.Target.(*ast.AssignArray); ok {
		places, cv, c := g.places(t, env)
		if c != ctlNone {
			return cv, c
		}
		v, c := g.eval(e.Value, env)
		if c != ctlNone {
			return v, c
		}
		g.storePlaces(places, v)
		return value.Void, ctlNone
	}
	r, cv, c := g.placeOf(e.Target.(ast.Expr), env)
	if c != ctlNone {
		return cv, c
	}
	var cur value.Value
	if e.Op != "=" {
		cur = g.load(&r)
	}
	v, c := g.eval(e.Value, env)
	if c != ctlNone {
		return v, c
	}
	if e.Op != "=" {
		v = g.arith(e.Op[:len(e.Op)-1], cur, v, e.Pos) // "+=" -> "+"
	}
	g.store(&r, v)
	return value.Void, ctlNone
}

func (g *Goroutine) setField(recv value.Value, name string, v value.Value, pos ast.Pos) {
	rec, ok := recv.(*value.Record)
	if !ok {
		g.panicf(pos, "%s is not a record, so it has no field %s", value.Describe(recv), name)
	}
	if rec.Tag.Namespace != value.NotNamespace {
		if rec.Tag.Namespace == value.PreludeNamespace { // fixed, and every run shares the library's part
			g.panicf(pos, "cannot assign to %s.%s: %s is a prelude namespace", rec.Tag.Name, name, rec.Tag.Name)
		}
		if rec.Tag.Fixed[name] { // only a module record has lets
			g.panicf(pos, "assignment to let name %s of %s", name, rec.Tag.Name)
		}
	}
	if !rec.SetField(name, v) {
		g.panicf(pos, "%s has no field %s", rec.Tag.Name, name)
	}
}

func (g *Goroutine) setIndex(recv, idx, v value.Value, pos ast.Pos) {
	switch x := recv.(type) {
	case *value.Array:
		i, ok := idx.(int64)
		if !ok {
			g.panicf(pos, "an array index must be an int, got %s", value.Describe(idx))
		}
		if !x.Set(int(i), v) {
			g.panicf(pos, "index %d out of range for an array of length %d", i, x.Len())
		}
	case *value.Map:
		x.Set(idx, v)
	case *value.Bytes:
		i, ok := idx.(int64)
		if !ok {
			g.panicf(pos, "an index of Bytes must be an int, got %s", value.Describe(idx))
		}
		c, ok := v.(uint8)
		if !ok {
			g.panicf(pos, "a byte of Bytes must be a byte, got %s", value.Describe(v))
		}
		if !x.Set(int(i), c) {
			g.panicf(pos, "index %d out of range for Bytes of length %d", i, x.Len())
		}
	default:
		g.panicf(pos, "%s is not an array, a map, or Bytes, so it cannot be indexed", value.Describe(recv))
	}
}

// place is an evaluated assignment target of a destructuring assignment: a leaf ref, or nested
// places and an optional rest.
type place struct {
	ref    *ref
	nested []place
	rest   *ref
	pos    ast.Pos
}

// places evaluates the sub-expressions of every position, left to right, before the right
// side is evaluated. When one transfers control, as a try does, the second result is the value
// it carries.
func (g *Goroutine) places(t *ast.AssignArray, env *Env) (place, value.Value, ctl) {
	p := place{pos: t.Pos}
	for _, el := range t.Elems {
		switch x := el.(type) {
		case *ast.AssignArray:
			np, v, c := g.places(x, env)
			if c != ctlNone {
				return p, v, c
			}
			p.nested = append(p.nested, np)
		default:
			r, v, c := g.placeOf(x.(ast.Expr), env)
			if c != ctlNone {
				return p, v, c
			}
			p.nested = append(p.nested, place{ref: &r})
		}
	}
	if t.Rest != nil {
		r, v, c := g.placeOf(t.Rest, env)
		if c != ctlNone {
			return p, v, c
		}
		p.rest = &r
	}
	return p, nil, ctlNone
}

// ref is an assignment target whose receiver and index are evaluated, so that a compound
// assignment reads and writes the same place.
type ref struct {
	target    ast.Expr // an *ast.Ident, *ast.Field, or *ast.Index
	env       *Env
	recv, idx value.Value
}

// placeOf evaluates a target's receiver and index. When one transfers control, as a try does,
// the second result is the value it carries.
func (g *Goroutine) placeOf(e ast.Expr, env *Env) (ref, value.Value, ctl) {
	switch x := e.(type) {
	case *ast.Ident:
		return ref{target: x, env: env}, nil, ctlNone
	case *ast.Field:
		recv, c := g.eval(x.X, env)
		if c != ctlNone {
			return ref{}, recv, c
		}
		return ref{target: x, recv: recv}, nil, ctlNone
	case *ast.Index:
		recv, c := g.eval(x.X, env)
		if c != ctlNone {
			return ref{}, recv, c
		}
		idx, c := g.eval(x.Index, env)
		if c != ctlNone {
			return ref{}, idx, c
		}
		return ref{target: x, recv: recv, idx: idx}, nil, ctlNone
	}
	g.panicf(e.Position(), "internal error: not a place")
	return ref{}, nil, ctlNone
}

// load reads the place r names.
func (g *Goroutine) load(r *ref) value.Value {
	switch x := r.target.(type) {
	case *ast.Ident:
		return g.ident(x, r.env)
	case *ast.Field:
		return g.field(r.recv, x.Name, x.Pos)
	case *ast.Index:
		return g.index(r.recv, r.idx, x.Pos)
	}
	panic("internal error: not a place")
}

// store writes v to the place r names.
func (g *Goroutine) store(r *ref, v value.Value) {
	switch x := r.target.(type) {
	case *ast.Ident:
		g.assignIdent(x, v, r.env)
	case *ast.Field:
		g.setField(r.recv, x.Name, v, x.Pos)
	case *ast.Index:
		g.setIndex(r.recv, r.idx, v, x.Pos)
	default:
		panic("internal error: not a place")
	}
}

func (g *Goroutine) storePlaces(p place, v value.Value) {
	arr, ok := v.(*value.Array)
	if !ok {
		g.panicf(p.pos, "a destructuring assignment needs an array, got %s", value.Describe(v))
	}
	vals := arr.Values()
	if len(vals) < len(p.nested) {
		g.panicf(p.pos, "a destructuring needs %s, got %d", plural(len(p.nested), "element"), len(vals))
	}
	for i, np := range p.nested {
		if np.ref != nil {
			g.store(np.ref, vals[i])
		} else {
			g.storePlaces(np, vals[i])
		}
	}
	if p.rest != nil {
		g.store(p.rest, value.NewArray(vals[len(p.nested):]))
	}
}

// bind binds a var or for target.
func (g *Goroutine) bind(t ast.Target, v value.Value, env *Env) {
	switch t := t.(type) {
	case *ast.NameTarget:
		if t.Slot.Module {
			env.mod.set(t.Slot.Index, v)
			if t.Slot.Fixed == ast.FixedLet && env.mod.grow != nil {
				if env.mod.bound == nil {
					env.mod.bound = map[string]bool{}
				}
				env.mod.bound[t.Name] = true
			}
			return
		}
		env.set(t.Slot, v)
	case *ast.RecordTarget:
		rec, ok := v.(*value.Record)
		if !ok {
			g.panicf(t.Pos, "a record destructuring needs a record, got %s", value.Describe(v))
		}
		for _, f := range t.Fields {
			fv, ok := rec.Field(f.Name)
			if !ok {
				g.panicf(f.Pos, "%s has no field %s", rec.Tag.Name, f.Name)
			}
			g.bind(f.Target, fv, env)
		}
	case *ast.ArrayTarget:
		arr, ok := v.(*value.Array)
		if !ok {
			g.panicf(t.Pos, "an array destructuring needs an array, got %s", value.Describe(v))
		}
		vals := arr.Values()
		if len(vals) < len(t.Elems) {
			g.panicf(t.Pos, "a destructuring needs %s, got %d", plural(len(t.Elems), "element"), len(vals))
		}
		for i, el := range t.Elems {
			g.bind(el, vals[i], env)
		}
		if t.Rest != nil {
			g.bind(t.Rest, value.NewArray(vals[len(t.Elems):]), env)
		}
	}
}

// ---- loops

func (g *Goroutine) forLoop(e *ast.For, env *Env) (value.Value, ctl) {
	iter, c := g.eval(e.Iter, env)
	if c != ctlNone {
		return iter, c
	}
	// runOn runs the body once; stop reports a break or a return.
	runOn := func(v value.Value) (value.Value, ctl, bool) {
		ienv := env
		if e.Scope != nil {
			ienv = newEnv(e.Scope, env)
		}
		g.bind(e.Target, v, ienv)
		rv, rc := g.evalBlock(e.Body, ienv)
		switch rc {
		case ctlBreak:
			return nil, ctlNone, true
		case ctlReturn:
			return rv, ctlReturn, true
		}
		return nil, ctlNone, false
	}
	if seq, ok := iter.(value.Callable); ok {
		return g.forSeq(e, env.mod.path, seq, runOn)
	}
	var rv value.Value
	rc := ctlNone
	visit := func(v value.Value) bool {
		g.check()
		var stop bool
		rv, rc, stop = runOn(v)
		return !stop
	}
	if !each(iter, visit) {
		g.panicf(e.Iter.Position(), "for needs an array, a map, a set, a string, Bytes, or a function, got %s", value.Describe(iter))
	}
	if rc != ctlNone {
		return rv, rc
	}
	return value.Void, ctlNone
}

// each calls visit with each element of a collection, as for visits them (section 12), until
// visit returns false. It reports false when v is not an array, a map, a set, a string, or Bytes.
func each(v value.Value, visit func(value.Value) bool) bool {
	switch x := v.(type) {
	case *value.Array:
		for i := 0; i < x.Len(); i++ {
			v, ok := x.Get(i)
			if !ok || !visit(v) {
				break
			}
		}
	case *value.Map:
		var cursor uint64
		for {
			k, v, seq, ok := x.Next(cursor)
			if !ok || !visit(value.Entry(k, v)) {
				break
			}
			cursor = seq
		}
	case *value.Set:
		var cursor uint64
		for {
			v, seq, ok := x.Next(cursor)
			if !ok || !visit(v) {
				break
			}
			cursor = seq
		}
	case *value.Bytes:
		for i := 0; ; i++ {
			c, ok := x.Get(i)
			if !ok || !visit(c) {
				break
			}
		}
	case string:
		for _, r := range x {
			if !visit(string(r)) {
				break
			}
		}
	default:
		return false
	}
	return true
}

// forSeq runs a for loop over a sequence, whose body, in the module at path, runs on top of the
// frame that calls yield.
func (g *Goroutine) forSeq(e *ast.For, path string, seq value.Value, run func(value.Value) (value.Value, ctl, bool)) (rv value.Value, rc ctl) {
	u := &loopUnwind{}
	defer func() {
		if r := recover(); r != nil {
			if r == u {
				rv, rc = u.v, ctlReturn
				return
			}
			panic(r)
		}
	}()
	g.runSeq(seq, e.Pos, func(v value.Value) bool {
		if n := len(g.stack); n > 0 {
			// The frame's positions are in the body's module while the body runs.
			f := &g.stack[n-1]
			saved := f.body
			f.body = path
			defer func() { g.stack[n-1].body = saved }()
		}
		if g.d != nil {
			// yield is a builtin, so the body comes back into Ant code, on top of the frame that
			// called yield; its stop points move that frame's position, which is put back after.
			g.enterAnt()
			defer g.leaveAnt()
			if n := len(g.stack); n > 0 {
				top := g.stack[n-1]
				defer func() {
					f := &g.stack[len(g.stack)-1]
					f.env, f.at, f.piped, f.atStop = top.env, top.at, top.piped, top.atStop
				}()
			}
		}
		rv, c, stop := run(v)
		if c == ctlReturn {
			u.v = rv
			panic(u)
		}
		return !stop
	})
	return value.Void, ctlNone
}

// RunSeq runs a sequence as for does, with push as the loop body: it reports whether the
// consumer wants more (section 12, for).
func (g *Goroutine) RunSeq(seq value.Value, push func(value.Value) bool) {
	if g.d != nil {
		g.enterAnt()
		defer g.leaveAnt()
	}
	g.runSeq(seq, g.pos, push)
}

// runSeq calls seq with a yield that runs push. push runs only on g, where a return in a for
// body can reach the loop's function, so only g touches active and bodyPanic. A yield from
// another goroutine panics there and sets elsewhere, which makes the run panic at its next yield,
// at a return out of push, or once the sequence returns. Whatever leaves push, or the
// sequence, ends the run, so a yield kept past it panics.
func (g *Goroutine) runSeq(seq value.Value, at ast.Pos, push func(value.Value) bool) {
	active := true
	refused := false // the body asked for no more: yield returned false
	var elsewhere atomic.Bool
	var bodyPanic *AntPanic // a panic that ended a run of push
	yield := &Builtin{Name: "yield", Params: []string{"x"}, Fn: func(g2 *Goroutine, args []value.Value) value.Value {
		if g2 != g {
			elsewhere.Store(true)
			g2.Panic(yieldElsewhere)
		}
		if !active && refused {
			g.Panic(yieldAfterFalse)
		}
		if !active {
			g.Panic(yieldAfterEnd)
		}
		if elsewhere.Load() {
			g.Panic("%s", seqYieldedElsewhere)
		}
		defer func() {
			// A panic can reach the loop only through the sequence, so a sequence that catches it
			// and returns still makes the loop panic. A return out of the body after a yield from
			// elsewhere panics in its place, so the loop never ends as though it saw every element.
			if r := recover(); r != nil {
				active = false
				if p, ok := r.(*AntPanic); ok {
					bodyPanic = p
				} else if _, ok := r.(*loopUnwind); ok && elsewhere.Load() {
					g.Panic("%s", seqYieldedElsewhere)
				}
				panic(r)
			}
		}()
		active = push(args[0])
		refused = !active
		return active
	}}
	defer func() { active, refused = false, false }()
	g.callValue(seq, []value.Value{yield}, nil, at)
	if bodyPanic != nil {
		g.panicf(at, "%s: %s", seqCaughtBody, bodyPanic.Message)
	}
	if elsewhere.Load() {
		g.panicf(at, "%s", seqYieldedElsewhere)
	}
}

// yieldAfterFalse is the panic of a yield called again after it returned false, and yieldAfterEnd
// that of a yield called after its loop ended (section 12, for).
const (
	yieldAfterFalse = "yield called again after it returned false; a sequence must return when yield returns false"
	yieldAfterEnd   = "yield called after its loop ended"
)

// yieldElsewhere is the panic of a yield called on a goroutine other than its loop's, where a
// return in the body could not reach the loop's function (section 12, for).
const yieldElsewhere = "yield called on a goroutine other than its loop's"

// seqCaughtBody begins the panic of a sequence that returned after a panic left a run of the
// loop body, which it must have caught (section 12, for).
const seqCaughtBody = "the sequence returned after a panic in the loop body"

// seqYieldedElsewhere is the panic of a loop whose sequence returned after calling yield on
// another goroutine (section 12, for).
const seqYieldedElsewhere = "the sequence called yield on a goroutine other than the loop's"

// withArticle puts "a" or "an" before a kind name: "an int", "a string", "a uint16".
func withArticle(name string) string {
	if strings.ContainsRune("aeio", rune(name[0])) {
		return "an " + name
	}
	return "a " + name
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
