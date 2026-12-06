// Package check is the type checker (sections 4 through 8 and 10 of the specification). It
// walks every module of a loaded program, including code nothing calls, and reports every
// rule the specification calls a compile error.
package check

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"ant-lang.org/ast"
	"ant-lang.org/internal/codes"
	"ant-lang.org/internal/loader"
	"ant-lang.org/internal/prelude"
	"ant-lang.org/internal/resolve"
	"ant-lang.org/internal/types"
	"ant-lang.org/parser"
	"ant-lang.org/value"
)

// Diagnostic is one checker error, of the loader's shape.
type Diagnostic = loader.Diagnostic

// HostNamespace is a host namespace's parsed signatures.
type HostNamespace struct {
	Name  string
	Decls *ast.File
}

// Config adjusts the prelude a program sees, and asks for Info.
type Config struct {
	Namespaces []HostNamespace
	Removed    []string
	// Info, when set, is filled with what the checker learns (NewInfo).
	Info *Info
	// Prior is the number of errors reported before checking, by the loader: a syntax error
	// recovery read past, or an import that failed. What follows from one is not reported again.
	Prior int
}

// Program checks every module of prog and returns the errors sorted by position. A program whose
// root is a declaration file (section 10, Declaration files) has no module to check: the file's
// declarations join the prelude as a host namespace's do, and the errors are those of its
// signatures.
func Program(prog *loader.Program, cfg Config) []Diagnostic {
	c := &Checker{prog: prog, seen: map[string]bool{}, flow: flow{}, shorted: map[ast.Expr]types.Type{}, info: cfg.Info, prior: cfg.Prior}
	if c.info != nil {
		c.info.c = c
	}
	c.loadPrelude(cfg)
	if len(prog.Declared) > 0 {
		// The host's declaration files join the prelude, less the names the host provides
		// itself, whose signatures are its own (section 10, Declaration files).
		host := map[string]bool{}
		for _, ns := range cfg.Namespaces {
			host[ns.Name] = true
		}
		for _, d := range prog.Declared {
			if d.Err != nil {
				c.diags = append(c.diags, *d.Err)
				continue
			}
			c.declarationFile(d.File, host)
		}
	}
	if prog.Root != nil && prog.Root.File.Declarations {
		c.declarationFile(prog.Root.File, nil)
	} else {
		c.mods = make([]*moduleInfo, len(prog.Modules))
		for _, m := range prog.Modules {
			c.mods[m.Index] = &moduleInfo{m: m, path: m.File.Path, index: m.Index, names: map[string]*entity{}, exports: map[string]*entity{},
				decls: map[string]*entity{}, test: parser.IsTestFile(m.File.Path)}
		}
		for _, m := range prog.Modules {
			c.declareModule(c.mods[m.Index])
		}
		// The bounds of the instantiations the types mention stay pending until every signature
		// is resolved: an interface bound asks whether a type's functions satisfy it, which
		// reads their signatures and may infer a return type from a body (satisfies).
		c.resolvingTypes++
		for _, m := range prog.Modules {
			c.resolveTypes(c.mods[m.Index])
		}
		for _, m := range prog.Modules {
			c.resolveSignatures(c.mods[m.Index])
		}
		c.resolvingTypes--
		c.flushPendingBounds()
		for _, m := range prog.Modules {
			c.checkModule(c.mods[m.Index])
		}
		for _, m := range prog.Modules {
			if !m.Recovered {
				c.warnUnused(c.mods[m.Index])
			}
		}
		// loader.Settle drops those of a module with an error, which was not checked as written.
		// A module of a package in the store has none: its code is not the program's to change.
		stored := map[string]bool{}
		for _, m := range prog.Modules {
			if m.Pkg != nil {
				stored[m.File.Path] = true
			}
		}
		for _, w := range c.warns {
			if !stored[w.Path] {
				c.diags = append(c.diags, w)
			}
		}
	}
	c.info.finish(c)
	// What the check needed only while it ran; the Info keeps the checker for what it alone
	// can decide (Info.Namespace).
	c.shorted, c.flow, c.rigid, c.fn, c.pendingBounds = nil, nil, nil, nil, nil
	sort.SliceStable(c.diags, func(i, j int) bool {
		a, b := c.diags[i], c.diags[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Pos.Line != b.Pos.Line {
			return a.Pos.Line < b.Pos.Line
		}
		return a.Pos.Col < b.Pos.Col
	})
	return c.diags
}

// Checker holds the state of one check.
type Checker struct {
	// unifying holds the interface matches unifyInterface has under way.
	unifying map[ifacePair]bool
	// litSigs holds the signature of a func literal resolved before the literal is checked.
	litSigs map[*ast.FuncLit]*sig
	prog    *loader.Program
	diags   []Diagnostic
	seen    map[string]bool
	mods    []*moduleInfo
	prelude map[string]*entity
	// internal holds, by the directory of a package or "" for the program's own files, the
	// interfaces the package's internal files export, each as an error names it; built once,
	// by hiddenInterfaces.
	internal map[string]map[*types.Decl]string
	// bytes is the declaration of Bytes, built in like string: len, for, indexing and is take
	// it whether or not the host removed the namespace of its functions.
	bytes *types.Decl
	// html is the declaration of Html, the type of an HTML expression, which stays when the host
	// removes the namespace.
	html *types.Decl
	// okDecl and errDecl are the declarations of Ok and Err, whose namespace is Result (section
	// 5, Calls through .).
	okDecl, errDecl *types.Decl
	// boundOnly remembers, for each alias asked about, the bound-only interface it stands for or
	// nil (boundOnlyAlias).
	boundOnly map[*types.Decl]*types.Decl
	// preludeTypes and preludeFuncs are the built-in prelude's declarations, checked further
	// only when the prelude itself is the root (declarationFile).
	preludeTypes []*typeInfo
	preludeFuncs []*funcInfo
	// unresolved holds the type declarations whose bodies are not resolved yet, so that a type
	// argument list naming a later declaration resolves it first and can be checked at the use.
	unresolved map[*types.Decl]*typeInfo
	// typeOf holds every type declaration given to resolveTypeDecls, and resolved those whose
	// bodies are resolved; a declaration's fields are resolved one by one, so a cycle can form
	// among declarations still being resolved. comps holds the strongly connected component of
	// each settled declaration: one that reaches only resolved ones, so no later declaration
	// joins its component (component).
	typeOf   map[*types.Decl]*typeInfo
	resolved map[*types.Decl]bool
	comps    map[*types.Decl]map[*types.Decl]bool
	// selfArgsDone and cycleUnionsDone hold, as epoch+1, the settled declarations that
	// checkSelfArgs and checkCycleUnions checked, with everything they reach, since a body last
	// became invalid, which bumps epoch. Checking one of them again would find the same.
	epoch                         int
	selfArgsDone, cycleUnionsDone map[*types.Decl]int
	// argsMemo remembers, for checkArgs, the settled declarations whose instantiation with
	// distinct type parameters was found valid since argsEpoch, the epoch it was made in; a body
	// that becomes invalid can make one of them invalid. memoOK holds the settled declarations
	// the memo may hold (memoable).
	argsMemo  *types.ArgsMemo
	argsEpoch int
	memoOK    map[*types.Decl]bool
	// own holds the declarations of ownMod's types, the first ownLen of them.
	own    map[*types.Decl]bool
	ownMod *moduleInfo
	ownLen int
	// localTypes holds the types declared in blocks, made once per declaration however often
	// the block is checked.
	localTypes map[*ast.TypeDecl]*typeInfo
	// ifaces holds every interface declaration (section 4, Interfaces).
	ifaces map[*types.Decl]*ifaceInfo
	// resolvingTypes counts the resolveTypeDecls calls in progress. While it is above zero the
	// bounds of the instantiations met are checked later, in pendingBounds, once every
	// declaration of the batch is complete (checkWrittenBounds).
	resolvingTypes int
	pendingBounds  []pendingBound

	// the context of the function or initializer being checked
	mod  *moduleInfo
	fn   *fnCtx
	flow flow
	// rigid holds the type parameters of the function being checked and of those around it:
	// each stands for a type the caller chooses, so a call inside the body cannot bind it.
	rigid map[*types.ParamDecl]bool
	// hints holds, for a call being synthesized, the type its result is expected to fit, which
	// solves only what its arguments leave open (synthHinted).
	hints map[*ast.Call]types.Type
	// shorted holds, for each postfix link of a chain that a ?. may skip, the link's type when
	// nothing was null; the links after it in the chain read that type (see chainRecv).
	shorted map[ast.Expr]types.Type
	// info, when set, records what the checker learns for an editor; its methods accept nil.
	info *Info
	// prior counts the errors the loader reported before checking (Config.Prior).
	prior int
	// pathTests holds, by function and field path, where an is test tested a field path, which
	// narrows nothing (pathHint).
	pathTests map[pathTest]ast.Pos
	// warns are the warnings, kept apart from the errors (warnings.go).
	warns []Diagnostic
	// discarded holds the blocks whose value the language discards, and deferred counts the
	// defer blocks being checked, whose results are discarded on purpose.
	discarded map[*ast.Block]bool
	deferred  int
	// quiet is above 0 while the checker reads the body of a lambda it rejected for its
	// parameters: a name the body leaves undefined is one of the parameters the author meant,
	// so it is not reported.
	quiet int
}

// invalidType matches a type the checker could not determine as a message prints it: ? on its
// own, as in "got ?" or "Array[?]", never ?? or ?. of an operator.
var invalidType = regexp.MustCompile(`(^|[\s\[(,|])\?($|[\s\]),|;:])`)

// errorf reports an error at pos and returns its index, for help, fix, and related to add to,
// or -1 when it is not reported.
func (c *Checker) errorf(code codes.Code, pos ast.Pos, format string, args ...any) int {
	return c.report(code, pos, ast.Pos{}, fmt.Sprintf(format, args...))
}

// errorIn reports an error about the expression e as a whole, at its start and spanning it.
func (c *Checker) errorIn(code codes.Code, e ast.Expr, format string, args ...any) int {
	return c.report(code, ast.Start(e), e.EndPosition(), fmt.Sprintf(format, args...))
}

// help adds to the error at i, as errorf returns it, a sentence on how to fix it.
func (c *Checker) help(i int, format string, args ...any) {
	if i >= 0 {
		c.diags[i].Help = fmt.Sprintf(format, args...)
	}
}

// fix adds to the error at i an edit of the current module that removes it.
func (c *Checker) fix(i int, title string, auto bool, edits ...loader.Edit) {
	if i < 0 {
		return
	}
	for k := range edits {
		if edits[k].Path == "" {
			edits[k].Path = c.mod.path
		}
	}
	c.diags[i].Fixes = append(c.diags[i].Fixes, loader.Fix{Title: title, Auto: auto, Edits: edits})
}

// related adds to the error at i a place of the current module that explains it.
func (c *Checker) related(i int, pos ast.Pos, msg string) {
	if i >= 0 {
		c.diags[i].Related = append(c.diags[i].Related, loader.Related{Path: c.mod.path, Pos: pos, Msg: msg})
	}
}

func (c *Checker) report(code codes.Code, pos, end ast.Pos, msg string) int {
	// A message that names a type the checker could not determine follows from an error already
	// reported. With none reported, it is kept: then the checker itself went wrong, and passing
	// in silence would hide that.
	if invalidType.MatchString(msg) && (len(c.diags) > 0 || c.prior > 0) {
		return -1
	}
	// In a module recovery read past, a name may be undefined only because the declaration was
	// in what the parser dropped; it is reported once the syntax error is fixed.
	if code == codes.Undefined && c.mod != nil && c.mod.m != nil && c.mod.m.Recovered {
		return -1
	}
	path := ""
	if c.mod != nil {
		path = c.mod.path
	}
	key := fmt.Sprintf("%s:%d:%d:%s", path, pos.Line, pos.Col, msg)
	if c.seen[key] {
		return -1
	}
	c.seen[key] = true
	c.diags = append(c.diags, Diagnostic{Path: path, Pos: pos, End: end, Msg: msg, Code: code})
	return len(c.diags) - 1
}

// retract drops the error msg reported at pos, if there is one.
func (c *Checker) retract(pos ast.Pos, msg string) {
	path := ""
	if c.mod != nil {
		path = c.mod.path
	}
	c.diags = slices.DeleteFunc(c.diags, func(d Diagnostic) bool { return d.Path == path && d.Pos == pos && d.Msg == msg })
}

// ---- entities

type entityKind int

const (
	entType      entityKind = iota // a declared type, with the functions declared on it
	entNamespace                   // a prelude or host namespace
	entFunc                        // a function
	entVar                         // a module variable
	entConst                       // a namespace constant
	entModule                      // an imported module
	// entMissing is a name an import could not bind: from a module the loader could not load
	// (loader.Config Recover) or a script, or a name the module does not declare. Its uses are
	// checked no further and reported nowhere, since the import is.
	entMissing
)

// entity is a named thing in a module's top-level scope or the prelude.
type entity struct {
	name     string
	kind     entityKind
	decl     *types.Decl
	members  map[string]*entity
	fn       *funcInfo
	sig      *sig
	v        *varInfo
	typ      types.Type
	exported bool
	mod      *moduleInfo
	pos      ast.Pos
	doc      string // a namespace's section label, when it has no declaration
	// conversion marks the twelve conversion functions, which also unwrap named primitives.
	conversion value.Kind
	isConv     bool
	// isLen marks len, which takes any value with a size.
	isLen bool
	// isPrintln marks println and eprintln, which may also be called with no argument.
	isPrintln bool
	// isAssert marks assert, whose condition narrows what follows the call.
	isAssert bool
}

// sig is a function's signature: its type parameters and function type, in which the
// parameter types mention the type parameters.
type sig struct {
	tparams []*types.ParamDecl
	fn      types.Func
	// defaults marks parameters with a default value.
	defaults []bool
	// inferring is set while the return type is being inferred.
	inferring bool
	ownerName string
	name      string
	// noArgs marks println and eprintln, which may also be called with no argument.
	noArgs bool
}

func (s *sig) fullName() string {
	if s.ownerName != "" {
		return s.ownerName + "." + s.name
	}
	return s.name
}

type moduleInfo struct {
	m       *loader.Module
	path    string
	index   int
	names   map[string]*entity
	exports map[string]*entity
	vars    []*varInfo
	funcs   []*funcInfo
	types   []*typeInfo
	ifaces  []*ifaceInfo
	// script is the state of a script's body (section 10): 0 not checked, 1 in progress, 2
	// done.
	script int
	// typeRefs holds the names the module writes where a type goes, which count as uses of an
	// import (warnUnused).
	typeRefs map[string]bool
	// decls holds the module's own top-level declarations, exported or not, without the names
	// it imports.
	decls map[string]*entity
	// test marks a test file, whose imports reach every top-level declaration of a module,
	// exported or not (section 10, Tests).
	test bool
}

type typeInfo struct {
	decl *ast.TypeDecl
	t    *types.Decl
	ent  *entity
	mod  *moduleInfo
	// scope is the block a local type is declared in; nil at the top level.
	scope *scope
	// defaultsChecked is set once its field defaults are checked, which a block checked again,
	// as a lambda body may be, does not repeat.
	defaultsChecked bool
}

// ifaceInfo is an interface declaration (section 4, Interfaces) and its declaration type.
type ifaceInfo struct {
	decl *ast.InterfaceDecl
	t    *types.Decl
	ent  *entity
	mod  *moduleInfo
}

type funcInfo struct {
	decl    *ast.FuncDecl
	mod     *moduleInfo
	sig     *sig
	tparams map[string]*types.ParamDecl
	state   int
	ent     *entity
}

type varInfo struct {
	decl  *ast.VarDecl
	mod   *moduleInfo
	name  string
	typ   types.Type
	index int
	group *varGroup
	// reached is set for a script's var once the check of the script body has passed its
	// declaration, after which the body sees it as a local.
	reached bool
	// local stands for a let in the flow, so that a test narrows it as a local (section 7).
	local *local
}

// varGroup ties the names a top-level destructuring binds to one initializer.
type varGroup struct {
	decl  *ast.VarDecl
	state int
	types map[string]types.Type
	// stated is the type written for a single name while its initializer is checked: the
	// annotation, or the signature of a func literal with a return type, which a function
	// in the initializer may read to call itself (section 6).
	stated       types.Type
	selfReported bool
}

// ---- prelude

var builtinKinds = types.BuiltinKinds

// loadPrelude builds the prelude's entities from prelude.d.ant and the host namespaces.
func (c *Checker) loadPrelude(cfg Config) {
	c.prelude = map[string]*entity{}
	f, err := prelude.Decls()
	if err != nil {
		panic("prelude: " + err.Error())
	}
	c.preludeTypes, c.preludeFuncs = c.declareFile(f)
	c.bytes = c.prelude["Bytes"].decl
	c.html = c.prelude["Html"].decl
	if e, ok := c.prelude["Ok"]; ok {
		c.okDecl = e.decl
	}
	if e, ok := c.prelude["Err"]; ok {
		c.errDecl = e.decl
	}
	for _, name := range cfg.Removed {
		delete(c.prelude, name)
	}
	if _, ok := c.prelude["Bytes"]; !ok {
		// The functions go with the namespace; the type stays, as string stays without String.
		c.prelude["Bytes"] = &entity{name: "Bytes", kind: entType, decl: c.bytes, exported: true}
	}
	if _, ok := c.prelude["Html"]; !ok {
		c.prelude["Html"] = &entity{name: "Html", kind: entType, decl: c.html, exported: true}
	}
	for _, ns := range cfg.Namespaces {
		c.declareFile(ns.Decls)
	}
	c.markBuiltins()
}

// markBuiltins marks the prelude functions the checker treats specially: the conversions, len,
// println, and assert (section 11, Prelude).
func (c *Checker) markBuiltins() {
	for _, name := range []string{"int8", "int16", "int32", "int64", "uint8", "uint16", "uint32", "uint64", "float32", "float64", "int", "byte", "string", "bool"} {
		if e, ok := c.prelude[name]; ok {
			e.isConv = true
			e.conversion = builtinKinds[name]
		}
	}
	if e, ok := c.prelude["len"]; ok {
		e.isLen = true
	}
	for _, name := range []string{"println", "eprintln"} {
		if e, ok := c.prelude[name]; ok {
			e.isPrintln = true
			if e.sig != nil {
				e.sig.noArgs = true
			}
		}
	}
	if e, ok := c.prelude["assert"]; ok {
		e.isAssert = true
	}
}

// declarationFile checks a declaration file, the root of a program or a host's declaration file
// of one, for which host holds the names the host provides itself: what the file declares on
// one of those is not read. No declaration may
// take a name the prelude binds, the host namespaces included, or be declared twice; the others
// join the prelude, which resolves every type they mention, and their field and parameter
// defaults are checked as a module's are. A file named prelude.d.ant is the prelude's own
// source, or a copy of it being edited: its declarations stand in for the built-in ones, so they
// may take prelude names. The built-in prelude is declared already.
func (c *Checker) declarationFile(f *ast.File, host map[string]bool) {
	if pf, _ := prelude.Decls(); f == pf {
		// declared already: check its defaults, which also records its parameters for an editor
		for _, ti := range c.preludeTypes {
			c.checkDefaults(ti)
		}
		for _, fi := range c.preludeFuncs {
			c.checkFunc(fi)
		}
		return
	}
	isPrelude := filepath.Base(f.Path) == prelude.Path
	saved := c.mod
	c.mod = &moduleInfo{path: f.Path, names: map[string]*entity{}}
	seen := map[string]bool{}
	owners := map[string]bool{}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			owners[d.Owner] = true
		case *ast.TypeDecl:
			owners[d.Owner] = true
		case *ast.VarDecl:
			owners[d.Owner] = true
		}
	}
	kept := &ast.File{Path: f.Path, Declarations: true, NamespaceDocs: f.NamespaceDocs}
	for _, d := range f.Decls {
		var owner, name string
		var pos ast.Pos
		switch d := d.(type) {
		case *ast.FuncDecl:
			owner, name, pos = d.Owner, d.Name, d.NamePos
			if owner != "" {
				pos = d.OwnerPos
			}
		case *ast.TypeDecl:
			owner, name, pos = d.Owner, d.Name, d.NamePos
			if owner != "" {
				pos = d.OwnerPos
			}
		case *ast.VarDecl:
			nt, ok := d.Target.(*ast.NameTarget)
			if !ok || d.Owner == "" {
				continue // what recovery kept of a var that is not a constant, reported already
			}
			owner, name, pos = d.Owner, nt.Name, d.OwnerPos
		default:
			continue
		}
		top := owner
		if top == "" {
			top = name
		}
		if host[top] {
			continue
		}
		if _, bound := c.prelude[top]; bound && !isPrelude {
			c.help(c.errorf(codes.Redeclared, pos, "%s is a prelude name and cannot be redeclared", top), "%s", resolve.PreludeHelp(top))
			continue
		}
		full := name
		if owner != "" {
			full = owner + "." + name
		}
		if seen[full] {
			c.errorf(codes.Redeclared, pos, "%s is already declared", full)
			continue
		}
		if _, isFunc := d.(*ast.FuncDecl); isFunc && owner == "" && owners[name] {
			// a type may own declarations; a function cannot
			c.errorf(codes.Redeclared, pos, "%s is declared as a function and owns declarations as a namespace", name)
			continue
		}
		seen[full] = true
		kept.Decls = append(kept.Decls, d)
	}
	c.mod = saved
	decls, fns := c.declareFile(kept)
	if isPrelude {
		c.markBuiltins() // its conversions, len, and println replaced the built-in ones
	}
	for _, ti := range decls {
		c.checkDefaults(ti)
	}
	for _, fi := range fns {
		c.checkFunc(fi) // its parameters and their defaults; there is no body
	}
}

// declareFile declares the entities of a declaration file into the prelude, and returns the
// types and functions it declared, for a check of their defaults.
func (c *Checker) declareFile(f *ast.File) (decls []*typeInfo, funcs []*funcInfo) {
	saved := c.mod
	c.mod = &moduleInfo{path: f.Path, names: map[string]*entity{}}
	defer func() { c.mod = saved }()
	owner := func(name string) *entity {
		if name == "" {
			return nil
		}
		e, ok := c.prelude[name]
		if !ok {
			e = &entity{name: name, kind: entNamespace, members: map[string]*entity{}}
			c.prelude[name] = e
		}
		if e.members == nil {
			e.members = map[string]*entity{}
		}
		if doc := f.NamespaceDocs[name]; doc != "" {
			e.doc = doc
		}
		return e
	}
	// Every owner is a namespace from the start, so a signature may mention one before the
	// declaration that first names it.
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			owner(d.Owner)
		case *ast.TypeDecl:
			owner(d.Owner)
		case *ast.VarDecl:
			owner(d.Owner)
		}
	}
	// types next, so signatures can mention them
	var pending []*typeInfo
	for _, d := range f.Decls {
		td, ok := d.(*ast.TypeDecl)
		if !ok {
			continue
		}
		own := td.Owner
		decl := &types.Decl{Name: td.Name, Pos: td.Pos, Path: c.mod.path, Kind: declKind(td.Body)}
		if own != "" {
			decl.Name = own + "." + td.Name
		}
		for i := range td.TypeParams {
			pd := &types.ParamDecl{Name: td.TypeParams[i].Name}
			decl.Params = append(decl.Params, pd)
			c.info.typeParam(pd, &td.TypeParams[i], c.mod.path)
		}
		var ent *entity
		if own != "" {
			ent = &entity{name: td.Name, kind: entType, decl: decl, pos: td.Pos, exported: true}
			owner(own).members[td.Name] = ent
		} else {
			// A name is one namespace for the whole run (section 10, Namespaces): a member
			// declared before the type made it a namespace already, and the type fills it in.
			ent = owner(td.Name)
			ent.kind, ent.decl, ent.pos, ent.exported = entType, decl, td.Pos, true
			c.info.retyped(ent)
		}
		c.info.declared(ent, td, c.mod.path, own)
		pending = append(pending, &typeInfo{decl: td, t: decl, ent: ent, mod: c.mod})
	}
	c.resolveTypeDecls(pending)
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			own := d.Owner
			fi := &funcInfo{decl: d, mod: c.mod, tparams: map[string]*types.ParamDecl{}}
			fi.sig = c.signature(d, nil, own)
			for i, tp := range d.TypeParams {
				fi.tparams[tp.Name] = fi.sig.tparams[i]
			}
			funcs = append(funcs, fi)
			ent := &entity{name: d.Name, kind: entFunc, sig: fi.sig, pos: d.Pos, exported: true}
			fi.ent = ent
			c.info.declared(ent, d, c.mod.path, own)
			if own == "" {
				c.prelude[d.Name] = ent
				continue
			}
			o := owner(own)
			o.members[d.Name] = ent
			if o.decl != nil {
				if o.decl.Funcs == nil {
					o.decl.Funcs = map[string]*types.Func{}
				}
				o.decl.Funcs[d.Name] = &fi.sig.fn
			}
		case *ast.VarDecl:
			nt, ok := d.Target.(*ast.NameTarget)
			if !ok || d.Owner == "" {
				continue // what recovery kept of a var that is not a constant
			}
			ent := &entity{name: nt.Name, kind: entConst, typ: c.resolveType(d.Type, nil), pos: d.Pos, exported: true}
			c.info.declared(ent, d, c.mod.path, d.Owner)
			owner(d.Owner).members[nt.Name] = ent
		}
	}
	return pending, funcs
}

// ---- module declarations

// samePackage reports whether two modules belong to one package: the program's own files are
// one, and the files of each package in the store are another (section 10, Tests).
func samePackage(a, b *moduleInfo) bool {
	p, q := a.m.Pkg, b.m.Pkg
	return p == q || p != nil && q != nil && p.Dir == q.Dir
}

func (c *Checker) declareModule(mi *moduleInfo) {
	c.mod = mi
	f := mi.m.File
	for _, imp := range f.Imports {
		// An import of a script is reported by the loader, and binds nothing: its names are
		// missing, as those of a module that did not load.
		if imp.Module < 0 || imp.Module >= len(c.mods) || c.mods[imp.Module].m.File.Script {
			if imp.Namespace != "" {
				mi.names[imp.Namespace] = &entity{name: imp.Namespace, kind: entMissing, pos: imp.Pos}
			}
			for _, n := range imp.Names {
				mi.names[n.Alias] = &entity{name: n.Alias, kind: entMissing, pos: n.Pos}
			}
			continue
		}
		target := c.mods[imp.Module]
		// Only the target's own exported declarations are visible, and in a test file the
		// private ones of a module of its own package too (section 10, Tests): a name the
		// target imported is not re-exported.
		visible := target.exports
		if mi.test && samePackage(mi, target) {
			visible = target.decls
		}
		if imp.Namespace != "" {
			ent := &entity{name: imp.Namespace, kind: entModule, mod: target, members: visible, pos: imp.Pos}
			mi.names[imp.Namespace] = ent
			c.info.alias(imp, ent)
			continue
		}
		for j := range imp.Names {
			n := &imp.Names[j]
			ent, ok := visible[n.Name]
			if !ok {
				if private, bound := target.names[n.Name]; bound {
					c.errorf(codes.NotExported, n.Pos, "%s is not exported by %s", n.Name, imp.Path)
					// bound anyway, so that its uses are checked against what it is
					mi.names[n.Alias] = private
					continue
				}
				// A module recovery read past may have lost the declaration with the syntax
				// error, which is reported in that module.
				if !target.m.Recovered {
					c.errorf(codes.Undefined, n.Pos, "%s has no declaration %s", imp.Path, n.Name)
				}
				// missing, so that its uses are not reported again
				mi.names[n.Alias] = &entity{name: n.Alias, kind: entMissing, pos: n.Pos}
				continue
			}
			mi.names[n.Alias] = ent
			c.info.alias(n, ent)
		}
	}
	// bind makes name refer to ent, unless an earlier declaration or import of the module took
	// it: the resolver reports the redeclaration, and the uses are checked against the first, as
	// written for it, so that the one mistake is reported once.
	bind := func(name string, ent *entity, export bool) {
		if _, taken := mi.names[name]; taken {
			return
		}
		mi.names[name] = ent
		mi.decls[name] = ent
		if export {
			mi.exports[name] = ent
		}
	}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.TypeDecl:
			decl := &types.Decl{Name: d.Name, Pos: d.Pos, Path: mi.path, Kind: declKind(d.Body)}
			for i := range d.TypeParams {
				pd := &types.ParamDecl{Name: d.TypeParams[i].Name}
				decl.Params = append(decl.Params, pd)
				c.info.typeParam(pd, &d.TypeParams[i], mi.path)
			}
			ent := &entity{name: d.Name, kind: entType, decl: decl, exported: d.Export, pos: d.Pos, members: map[string]*entity{}}
			bind(d.Name, ent, d.Export)
			c.info.declared(ent, d, mi.path, "")
			mi.types = append(mi.types, &typeInfo{decl: d, t: decl, ent: ent, mod: mi})
		case *ast.InterfaceDecl:
			decl := &types.Decl{Name: d.Name, Pos: d.Pos, Path: mi.path, Kind: types.InterfaceDecl, Self: &types.ParamDecl{Name: "Self"}}
			for i := range d.TypeParams {
				pd := &types.ParamDecl{Name: d.TypeParams[i].Name}
				decl.Params = append(decl.Params, pd)
				c.info.typeParam(pd, &d.TypeParams[i], mi.path)
			}
			// Self beyond the receiver makes the interface a bound only, which its signatures
			// show as written.
			for _, f := range d.Funcs {
				for _, p := range f.Params[min(1, len(f.Params)):] {
					if mentionsSelf(p.Type) {
						decl.BoundOnly = true
					}
				}
				if mentionsSelf(f.Return) {
					decl.BoundOnly = true
				}
			}
			decl.Satisfies = c.satisfier(decl)
			ent := &entity{name: d.Name, kind: entType, decl: decl, exported: d.Export, pos: d.Pos}
			bind(d.Name, ent, d.Export)
			c.info.declared(ent, d, mi.path, "")
			ii := &ifaceInfo{decl: d, t: decl, ent: ent, mod: mi}
			mi.ifaces = append(mi.ifaces, ii)
			if c.ifaces == nil {
				c.ifaces = map[*types.Decl]*ifaceInfo{}
			}
			c.ifaces[decl] = ii
		case *ast.FuncDecl:
			fi := &funcInfo{decl: d, mod: mi}
			mi.funcs = append(mi.funcs, fi)
			if d.Owner != "" {
				continue
			}
			ent := &entity{name: d.Name, kind: entFunc, fn: fi, exported: d.Export, pos: d.Pos}
			fi.ent = ent
			bind(d.Name, ent, d.Export)
			c.info.declared(ent, d, mi.path, "")
		case *ast.VarDecl:
			group := &varGroup{decl: d}
			names := targetNames(d.Target)
			if len(names) == 0 && !f.Script {
				// var _ = f() names nothing, but its initializer is still checked, in order; a
				// script checks it with its body
				mi.vars = append(mi.vars, &varInfo{decl: d, mod: mi, name: "_", index: len(mi.vars), group: group})
			}
			for _, name := range names {
				v := &varInfo{decl: d, mod: mi, name: name.Name, index: len(mi.vars), group: group}
				mi.vars = append(mi.vars, v)
				ent := &entity{name: name.Name, kind: entVar, v: v, exported: d.Export, pos: name.Pos}
				bind(name.Name, ent, d.Export)
				c.info.declared(ent, name, mi.path, "")
			}
		}
	}
}

func targetNames(t ast.Target) []*ast.NameTarget {
	switch t := t.(type) {
	case *ast.NameTarget:
		if t.Slot.Discard {
			return nil
		}
		return []*ast.NameTarget{t}
	case *ast.RecordTarget:
		var out []*ast.NameTarget
		for _, f := range t.Fields {
			out = append(out, targetNames(f.Target)...)
		}
		return out
	case *ast.ArrayTarget:
		var out []*ast.NameTarget
		for _, e := range t.Elems {
			out = append(out, targetNames(e)...)
		}
		if t.Rest != nil {
			out = append(out, targetNames(t.Rest)...)
		}
		return out
	}
	return nil
}

// resolveTypes attaches the functions declared on a module's types and resolves the bodies of
// its type declarations and the signatures of its interfaces. The functions come first, as
// entities whose signatures are resolved on demand (sigReady): a bound met while the types are
// resolved may ask whether one of them satisfies an interface, which Program decides once every
// module's signatures are resolved, so the bounds stay pending until then.
func (c *Checker) resolveTypes(mi *moduleInfo) {
	c.mod = mi
	for _, fi := range mi.funcs {
		d := fi.decl
		if d.Owner == "" {
			continue
		}
		owner, ok := mi.names[d.Owner]
		if !ok || owner.kind != entType {
			continue // the resolver reported it
		}
		if owner.decl.Kind == types.InterfaceDecl {
			continue // the resolver reported it: an interface declares its functions in its body
		}
		if d.Export && !owner.exported {
			c.errorf(codes.NotExported, d.Pos, "%s.%s is exported but %s is not", d.Owner, d.Name, d.Owner)
		}
		ent := &entity{name: d.Name, kind: entFunc, fn: fi, exported: d.Export, pos: d.Pos}
		fi.ent = ent
		owner.members[d.Name] = ent
		c.info.declared(ent, d, mi.path, d.Owner)
	}
	c.resolveTypeDecls(mi.types)
	c.resolveInterfaces(mi)
}

// declKind is the kind a type declaration's body gives it, known before any body is resolved, so
// that a body naming a later declaration sees whether it is a record, a primitive, or an alias.
// resolveTypeDecl settles which kind of opaque type a declaration without a body is.
func declKind(body ast.Type) types.DeclKind {
	switch b := body.(type) {
	case nil:
		return types.OpaqueDecl
	case *ast.RecordType:
		return types.RecordDecl
	case *ast.TypeName:
		if _, ok := builtinKinds[b.Path[0]]; ok && len(b.Path) == 1 && len(b.Args) == 0 {
			return types.PrimitiveDecl
		}
	}
	return types.AliasDecl
}

// resolveTypeDecls resolves the bodies of type declarations in order, except those a type
// argument list already resolved. A cyclic alias, or a generic one on a cycle of aliases, is
// marked invalid as soon as its cycle is resolved, before a later declaration can expand it.
func (c *Checker) resolveTypeDecls(tis []*typeInfo) {
	if c.unresolved == nil {
		c.unresolved = map[*types.Decl]*typeInfo{}
		c.typeOf = map[*types.Decl]*typeInfo{}
		c.resolved = map[*types.Decl]bool{}
		c.comps = map[*types.Decl]map[*types.Decl]bool{}
		c.selfArgsDone = map[*types.Decl]int{}
		c.cycleUnionsDone = map[*types.Decl]int{}
	}
	for _, ti := range tis {
		c.unresolved[ti.t] = ti
		c.typeOf[ti.t] = ti
	}
	c.resolvingTypes++
	for _, ti := range tis {
		c.resolveTypeOnce(ti)
	}
	c.resolvingTypes--
	// A bound that is an alias resolved after it shows only now whether it expands to a type
	// parameter.
	for _, ti := range tis {
		c.bareBounds(ti.t.Params, ti.decl.TypeParams)
	}
	c.flushPendingBounds()
}

// flushPendingBounds checks the bounds of the instantiations met while declarations were being
// resolved, once none is.
func (c *Checker) flushPendingBounds() {
	if c.resolvingTypes > 0 {
		return
	}
	pending := c.pendingBounds
	c.pendingBounds = nil
	saved := c.mod
	for _, pb := range pending {
		c.mod = pb.mod
		c.checkWrittenBounds(pb.n, pb.pos)
	}
	c.mod = saved
}

// pendingBound is an instantiation whose bounds are checked once the declarations being resolved
// are complete: until then a record argument may lack the fields its bound asks for.
type pendingBound struct {
	n   types.Named
	pos ast.Pos
	mod *moduleInfo
}

// bareBounds reports each type parameter whose bound is itself a type parameter (section 4,
// Generics) and makes that bound invalid, so that nothing reading bounds follows it from one
// parameter to the next forever.
func (c *Checker) bareBounds(params []*types.ParamDecl, syntax []ast.TypeParam) {
	for i, p := range params {
		if p.Bound == nil {
			continue
		}
		if q, ok := types.BareBound(p.Bound); ok {
			pos := syntax[i].Pos
			if syntax[i].Bound != nil {
				pos = syntax[i].Bound.Position()
			}
			c.errorf(codes.Bound, pos, "%s", types.BareBoundError(p, q))
			p.Bound = types.Invalid{}
		}
	}
}

// checkWrittenBounds checks the arguments of n, written or inferred at pos, against the bounds of
// its declaration's parameters (section 4, Generics), now or, while type declarations are being
// resolved, once they are complete.
func (c *Checker) checkWrittenBounds(n types.Named, pos ast.Pos) {
	if c.resolvingTypes > 0 {
		c.pendingBounds = append(c.pendingBounds, pendingBound{n: n, pos: pos, mod: c.mod})
		return
	}
	if err := types.CheckBounds(n); err != nil {
		c.errorf(codes.Bound, pos, "%s: %s", types.String(n), err)
	}
}

func (c *Checker) resolveTypeOnce(ti *typeInfo) {
	if c.unresolved[ti.t] != ti {
		return
	}
	delete(c.unresolved, ti.t)
	c.resolveTypeDecl(ti)
	c.info.fieldDecl(ti.t, ti.decl)
	c.resolved[ti.t] = true
	in := c.components(ti.t)
	c.checkAliasCycle(ti, in(ti.t))
	c.checkGenericRecursive(ti, in(ti.t))
	c.checkSelfArgs(ti, in)
	c.checkUnionSelf(ti, in(ti.t))
	c.checkCycleUnions(ti, in)
}

// components finds the strongly connected components of the declarations root reaches through
// their bodies and fields as resolved so far (types.Components), and returns, for any of them,
// the declarations of its component: a reference of a declaration to itself passes through
// those alone. A settled declaration's component is kept and not searched again, so a chain of
// declarations is searched once, not once from each link.
func (c *Checker) components(root *types.Decl) (in func(*types.Decl) func(*types.Decl) bool) {
	found := map[*types.Decl]map[*types.Decl]bool{}
	settled := func(d *types.Decl) bool { return c.comps[d] != nil }
	types.Components(root, types.DeclRefs, settled, func(comp []*types.Decl, _ bool) {
		set := make(map[*types.Decl]bool, len(comp))
		for _, d := range comp {
			set[d] = true
		}
		settle := true
		for _, d := range comp {
			settle = settle && (c.resolved[d] || c.typeOf[d] == nil)
			types.DeclRefs(d, func(e *types.Decl) {
				settle = settle && (set[e] || settled(e))
			})
		}
		for _, d := range comp {
			found[d] = set
			if settle {
				c.comps[d] = set
			}
		}
	})
	return func(d *types.Decl) func(*types.Decl) bool {
		set := found[d]
		if set == nil {
			set = c.comps[d]
		}
		if set == nil {
			return nil // not reached from root: follow everything
		}
		return func(x *types.Decl) bool { return set[x] }
	}
}

// ownTypes returns the declarations of the current module's types, kept from one call to the
// next and extended by the local types declared since.
func (c *Checker) ownTypes() map[*types.Decl]bool {
	if c.ownMod != c.mod {
		c.own, c.ownMod, c.ownLen = map[*types.Decl]bool{}, c.mod, 0
	}
	for _, t := range c.mod.types[c.ownLen:] {
		c.own[t.t] = true
	}
	c.ownLen = len(c.mod.types)
	return c.own
}

// checkUnionSelf reports an alias that names itself in a union inside a body that expansion
// substitutes (types.UnionSelf), and makes its body invalid, as an alias cycle's is.
func (c *Checker) checkUnionSelf(ti *typeInfo, in func(*types.Decl) bool) {
	if msg := types.UnionSelfIn(ti.t, in); msg != "" {
		c.errorf(codes.TypeDeclaration, ti.decl.Pos, "%s", msg)
		ti.t.Body = types.Invalid{}
		c.epoch++
	}
}

// checkCycleUnions checks again the unions and instantiations of the declarations ti reaches in
// its module. A union that names a declaration of its own cycle was formed before that
// declaration's body was known, as Array[L[T] | Array[int]] in the body of L, and only now shows
// whether its members share a discriminator; so was an instantiation such as R[M] in the body of
// Z while R's fields, which name Z, were still being resolved (section 4, Unions). A declaration
// checked once everything it reaches was resolved is not checked again (cycleUnionsDone).
func (c *Checker) checkCycleUnions(ti *typeInfo, in func(*types.Decl) func(*types.Decl) bool) {
	own := c.ownTypes()
	if !own[ti.t] {
		return
	}
	reached := map[*types.Decl]bool{ti.t: true}
	order := []*types.Decl{ti.t}
	for i := 0; i < len(order); i++ {
		for _, t := range declTypes(order[i]) {
			types.Walk(t, func(t types.Type) {
				if n, ok := t.(types.Named); ok && own[n.Decl] && !reached[n.Decl] && c.cycleUnionsDone[n.Decl] != c.epoch+1 {
					reached[n.Decl] = true
					order = append(order, n.Decl)
				}
			})
		}
	}
	epoch := c.epoch
	// An alias that names itself in a union inside its body through an alias resolved after it,
	// as B does in B[T] = (func(): A | int) | null with A = B[int] when A is resolved first, is
	// found only now that every body is known; its unions would form each other without end.
	for _, d := range order {
		if msg := types.UnionSelfIn(d, in(d)); msg != "" {
			pos, _ := d.Pos.(ast.Pos)
			c.errorf(codes.TypeDeclaration, pos, "%s", msg)
			d.Body = types.Invalid{}
			c.epoch++
		}
	}
	for _, d := range order {
		check := func(t types.Type) bool {
			ok := true
			types.Walk(t, func(t types.Type) {
				if !ok {
					return
				}
				var err error
				switch x := t.(type) {
				case types.Union:
					err = types.CheckUnion(x.Members)
				case types.Named:
					if len(x.Args) > 0 {
						if err = c.checkArgs(x); err != nil {
							err = fmt.Errorf("%s: %w", types.String(x), err)
						}
					}
				}
				if err != nil {
					pos, _ := d.Pos.(ast.Pos)
					c.errorf(codes.InvalidUnion, pos, "type %s: %s", d.Name, err)
					ok = false
				}
			})
			return ok
		}
		if _, cyclic := types.AliasCycleIn(d, in(d)); cyclic {
			continue // the cycle is reported, and its unions were flattened through it
		}
		if d.Kind == types.AliasDecl && d.Body != nil && !check(d.Body) {
			d.Body = types.Invalid{}
			c.epoch++
		}
		for i, f := range d.Fields {
			if !check(f.Type) {
				d.Fields[i].Type = types.Invalid{}
				c.epoch++
			}
		}
	}
	if c.epoch == epoch {
		for _, d := range order {
			if c.comps[d] != nil {
				c.cycleUnionsDone[d] = epoch + 1
			}
		}
	}
}

// checkArgs is types.CheckArgs, remembering across calls the settled declarations found valid
// with distinct type parameters as arguments (types.ArgsMemo), so that a chain of generic
// declarations, each instantiating the one before with its own parameters, is validated once
// rather than from each of its links. The memo is dropped whenever a body becomes invalid.
func (c *Checker) checkArgs(n types.Named) error {
	if c.argsMemo == nil || c.argsEpoch != c.epoch {
		c.argsMemo = &types.ArgsMemo{Only: c.memoable}
		c.argsEpoch = c.epoch
	}
	return c.argsMemo.CheckArgs(n)
}

// memoable reports whether the memo of checkArgs may hold d: d is settled, so its body and those
// it reaches are complete, and neither its body nor those of the declarations it reaches mention
// a type parameter but their own declaration's.
func (c *Checker) memoable(d *types.Decl) bool {
	if ok, known := c.memoOK[d]; known {
		return ok
	}
	comp := c.comps[d]
	if comp == nil {
		return false // not settled yet, so not decided either
	}
	if c.memoOK == nil {
		c.memoOK = map[*types.Decl]bool{}
	}
	for e := range comp {
		c.memoOK[e] = true // a reference within the component is decided with it
	}
	ok := true
	for e := range comp {
		own := make(map[*types.ParamDecl]bool, len(e.Params))
		for _, p := range e.Params {
			own[p] = true
		}
		for _, t := range declTypes(e) {
			ok = ok && !types.MentionsOther(t, own)
		}
		types.DeclRefs(e, func(r *types.Decl) {
			ok = ok && (comp[r] || c.memoable(r))
		})
	}
	for e := range comp {
		c.memoOK[e] = ok
	}
	return ok
}

// declTypes lists the types a declaration's body consists of.
func declTypes(d *types.Decl) []types.Type {
	var out []types.Type
	if d.Kind == types.AliasDecl && d.Body != nil {
		out = append(out, d.Body)
	}
	for _, f := range d.Fields {
		out = append(out, f.Type)
	}
	return out
}

func (c *Checker) resolveTypeDecl(ti *typeInfo) {
	d, decl := ti.decl, ti.t
	sc := &scope{parent: ti.scope, tparams: map[string]*types.ParamDecl{}, typeDecl: d.Name}
	for i, tp := range d.TypeParams {
		sc.tparams[tp.Name] = decl.Params[i]
	}
	for i, tp := range d.TypeParams {
		if tp.Bound != nil {
			decl.Params[i].Bound = c.resolveBound(tp.Bound, sc)
		}
	}
	c.bareBounds(decl.Params, d.TypeParams)
	switch body := d.Body.(type) {
	case nil:
		// The prelude's own bodiless types are the exception the table of Kinds lists (section
		// 10, Declaration files): Bytes and Html are kinds of their own, and the time types,
		// the opaque types the prelude declares under Time, and Regex.Pattern carry their tag,
		// so is tests all of them by name. Every other opaque type, a host's included, is a
		// sync type, which `is` cannot test.
		inPrelude := c.mod != nil && filepath.Base(c.mod.path) == prelude.Path
		switch {
		case inPrelude && (decl.Name == "Bytes" || decl.Name == "Html"):
			decl.Kind = types.KindOpaqueDecl
			decl.Base = value.KindBytes
			if decl.Name == "Html" {
				decl.Base = value.KindHtml
			}
		case inPrelude && (strings.HasPrefix(decl.Name, "Time.") || decl.Name == "Regex.Pattern"):
			decl.Kind = types.TaggedOpaqueDecl
		default:
			decl.Kind = types.OpaqueDecl
		}
	case *ast.RecordType:
		decl.Kind = types.RecordDecl
		seen := map[string]bool{}
		for _, f := range body.Fields {
			if seen[f.Name] {
				c.errorf(codes.Redeclared, f.Pos, "%s declares the field %s twice", d.Name, f.Name)
			}
			seen[f.Name] = true
			decl.Fields = append(decl.Fields, types.Field{Name: f.Name, Type: c.resolveType(f.Type, sc), Default: f.Default != nil})
		}
	case *ast.TypeName:
		if len(body.Path) == 1 && len(body.Args) == 0 {
			if k, ok := builtinKinds[body.Path[0]]; ok {
				decl.Kind = types.PrimitiveDecl
				decl.Base = k
				return
			}
		}
		// An alias may name an interface that is a bound only and stands for it (section 4,
		// Interfaces); every use of the alias is then checked as a use of the interface.
		t := c.resolveTypeName(body, sc, true)
		if n, ok := t.(types.Named); ok && (n.Decl.Kind == types.RecordDecl || n.Decl.Kind == types.PrimitiveDecl) {
			c.errorf(codes.TypeDeclaration, d.Pos, "type %s = %s would mint a second tag for one type; declare the fields or the base type again", d.Name, n.Decl.Name)
			decl.Kind = types.AliasDecl
			decl.Body = types.Invalid{}
			return
		}
		decl.Kind = types.AliasDecl
		decl.Body = t
	default:
		decl.Kind = types.AliasDecl
		decl.Body = c.resolveType(d.Body, sc)
	}
}

// checkAliasCycle reports an alias that reaches itself without passing through a record,
// array, map, set, or function. The error goes to the member of the cycle declared first, as the
// runtime's does, whichever member a later declaration's use resolved first, and its body is
// dropped so the other members do not report the cycle again.
func (c *Checker) checkAliasCycle(ti *typeInfo, in func(*types.Decl) bool) {
	blame, msg, cyclic := types.AliasCycleErrorIn(ti.t, in)
	if !cyclic {
		return
	}
	pos, _ := blame.Pos.(ast.Pos)
	c.errorf(codes.TypeDeclaration, pos, "%s", msg)
	blame.Body = types.Invalid{}
	c.epoch++
}

// checkGenericRecursive reports a generic alias on a cycle of aliases that passes through no
// record's field (types.GenericRecursive). The error goes to the generic member of the cycle
// declared first, as the runtime's does, and its body is dropped so the other members do not
// report the cycle again.
func (c *Checker) checkGenericRecursive(ti *typeInfo, in func(*types.Decl) bool) {
	blame, msg, cyclic := types.GenericRecursiveIn(ti.t, in)
	if !cyclic {
		return
	}
	pos, _ := blame.Pos.(ast.Pos)
	c.errorf(codes.TypeDeclaration, pos, "%s", msg)
	blame.Body = types.Invalid{}
	c.epoch++
}

// checkSelfArgs reports a generic record type that refers to itself, directly or through other
// generic types, with anything but its own type parameters in order (section 4, Type
// declarations): each level of N[A, B] = { kids: Array[N[B, Box[A]]] } would be a new
// instantiation, and checking every instantiation a use reaches would never end. A cycle is
// complete once its last declaration is resolved, which is ti, so every record ti reaches,
// through aliases too, is checked again, but for those checked once everything they reach was
// resolved (selfArgsDone).
func (c *Checker) checkSelfArgs(ti *typeInfo, in func(*types.Decl) func(*types.Decl) bool) {
	reached := map[*types.Decl]bool{}
	var reach func(ts []types.Type)
	reach = func(ts []types.Type) {
		for _, t := range ts {
			types.Walk(t, func(t types.Type) {
				if n, ok := t.(types.Named); ok && !reached[n.Decl] && c.selfArgsDone[n.Decl] != c.epoch+1 {
					if body := types.DeclBody(n.Decl); len(body) > 0 {
						reached[n.Decl] = true
						reach(body)
					}
				}
			})
		}
	}
	body := types.DeclBody(ti.t)
	if len(body) == 0 {
		return
	}
	reached[ti.t] = true
	reach(body)
	type violation struct {
		decl *types.Decl
		msg  string
	}
	var bad []violation
	for d := range reached {
		if d.Kind != types.RecordDecl {
			continue
		}
		if msg := types.SelfArgsIn(d, in(d)); msg != "" {
			bad = append(bad, violation{d, msg})
		}
	}
	if len(bad) == 0 {
		for d := range reached {
			if c.comps[d] != nil {
				c.selfArgsDone[d] = c.epoch + 1
			}
		}
	}
	for _, v := range bad {
		pos, _ := v.decl.Pos.(ast.Pos) // only this module's types can still be in a cycle
		c.errorf(codes.TypeDeclaration, pos, "%s", v.msg)
		if v.decl.Kind == types.AliasDecl {
			v.decl.Body = types.Invalid{}
			c.epoch++
		}
	}
}

// resolveSignatures resolves every function's parameter and declared return types.
func (c *Checker) resolveSignatures(mi *moduleInfo) {
	c.mod = mi
	hidden := c.hiddenInterfaces(mi)
	for _, fi := range mi.funcs {
		c.resolveSignature(fi)
		if fi.decl.Export && fi.decl.Return == nil {
			c.errorf(codes.NeedsAnnotation, fi.decl.Pos, "the exported function %s must state its return type", fi.sig.fullName())
		}
		if fi.decl.Export {
			ts := append(funcTypes(fi.sig.fn), bounds(fi.sig.tparams)...)
			c.exportedInterfaces(hidden, ts, fi.decl.Pos, fi.sig.fullName(), "signature")
		}
	}
	for _, ii := range mi.ifaces {
		if !ii.ent.exported {
			continue
		}
		c.exportedInterfaces(hidden, bounds(ii.t.Params), ii.decl.Pos, ii.t.Name, "bounds")
		var ts []types.Type
		for _, name := range slices.Sorted(maps.Keys(ii.t.Funcs)) {
			ts = append(ts, funcTypes(*ii.t.Funcs[name])...)
		}
		c.exportedInterfaces(hidden, ts, ii.decl.Pos, ii.t.Name, "functions")
	}
	for _, ti := range mi.types {
		if ti.scope != nil || ti.ent == nil || !ti.ent.exported {
			continue
		}
		c.exportedInterfaces(hidden, bounds(ti.t.Params), ti.decl.Pos, ti.t.Name, "bounds")
		switch ti.t.Kind {
		case types.RecordDecl:
			var ts []types.Type
			for _, f := range ti.t.Fields {
				ts = append(ts, f.Type)
			}
			c.exportedInterfaces(hidden, ts, ti.decl.Pos, ti.t.Name, "fields")
		case types.AliasDecl:
			if ti.t.Body != nil {
				c.exportedInterfaces(hidden, []types.Type{ti.t.Body}, ti.decl.Pos, ti.t.Name, "body")
			}
		}
	}
}

// hiddenInterfaces holds the interfaces an export of the module may not name, each with how an
// error names it: those the module declares without export, and for a module that is not
// internal, the exported interfaces of the internal files of its package (section 10, Packages).
func (c *Checker) hiddenInterfaces(mi *moduleInfo) map[*types.Decl]string {
	hidden := map[*types.Decl]string{}
	for name, ent := range mi.names {
		if ent.kind == entType && ent.decl != nil && ent.decl.Kind == types.InterfaceDecl && !ent.exported {
			hidden[ent.decl] = "the private interface " + name
		}
	}
	if mi.m.Internal {
		return hidden
	}
	if c.internal == nil {
		c.internal = map[string]map[*types.Decl]string{}
		for _, mj := range c.mods {
			if mj == nil || !mj.m.Internal {
				continue
			}
			// a file of a package by the package, and never by its place in the store
			file := mj.m.Name
			if file == "" {
				file = mj.m.File.Path
			}
			for name, ent := range mj.exports {
				if ent.kind == entType && ent.decl != nil && ent.decl.Kind == types.InterfaceDecl {
					dir := packageDir(mj)
					if c.internal[dir] == nil {
						c.internal[dir] = map[*types.Decl]string{}
					}
					c.internal[dir][ent.decl] = fmt.Sprintf("the interface %s of the internal file %s", name, file)
				}
			}
		}
	}
	maps.Copy(hidden, c.internal[packageDir(mi)])
	return hidden
}

// packageDir is the directory of a module's package, or "" for a file of the program's own,
// by which samePackage tells packages apart.
func packageDir(mi *moduleInfo) string {
	if mi.m.Pkg == nil {
		return ""
	}
	return mi.m.Pkg.Dir
}

// funcTypes is a function type's parameter and result types.
func funcTypes(fn types.Func) []types.Type {
	ts := append([]types.Type{}, fn.Params...)
	if fn.Return != nil {
		ts = append(ts, fn.Return)
	}
	return ts
}

// bounds is the bounds of the type parameters that have one.
func bounds(tparams []*types.ParamDecl) []types.Type {
	var ts []types.Type
	for _, tp := range tparams {
		if tp.Bound != nil {
			ts = append(ts, tp.Bound)
		}
	}
	return ts
}

// exportedInterfaces reports each interface of hidden (hiddenInterfaces) named in ts, the types an
// export shows: an exported function's parameters, result, and bounds; an exported interface's
// functions and bounds; an exported type's fields, alias body, and bounds; or an exported
// variable's type. An importer must be able to name an interface the export asks it to satisfy
// (section 10, Modules). A private type of another kind may appear there, as data the importer
// holds but cannot name. where is the part of the export that ts is, and the result says whether
// anything was reported.
func (c *Checker) exportedInterfaces(hidden map[*types.Decl]string, ts []types.Type, pos ast.Pos, export, where string) bool {
	if len(hidden) == 0 {
		return false
	}
	reported := map[*types.Decl]bool{}
	seen := map[*types.Decl]bool{} // aliases already looked through
	var visit func(t types.Type)
	visit = func(t types.Type) {
		types.Walk(t, func(t types.Type) {
			n, ok := t.(types.Named)
			if !ok {
				return
			}
			if n.Decl.Kind == types.AliasDecl && !seen[n.Decl] {
				// an alias names what its body names: type Shapes = Array[Shape]
				seen[n.Decl] = true
				visit(types.Expand(t))
				return
			}
			if name, ok := hidden[n.Decl]; ok && !reported[n.Decl] {
				reported[n.Decl] = true
				c.errorf(codes.NotExported, pos, "%s is exported but names %s in its %s", export, name, where)
			}
		})
	}
	for _, t := range ts {
		visit(t)
	}
	return len(reported) > 0
}

// resolveSignature resolves a function's signature once, in its module.
func (c *Checker) resolveSignature(fi *funcInfo) {
	if fi.sig != nil {
		return
	}
	saved := c.mod
	c.mod = fi.mod
	defer func() { c.mod = saved }()
	var owner string
	var ownerDecl *types.Decl
	if fi.decl.Owner != "" {
		owner = fi.decl.Owner
		if ent, ok := fi.mod.names[owner]; ok && ent.kind == entType && ent.decl.Kind != types.InterfaceDecl {
			ownerDecl = ent.decl
		}
	}
	fi.sig = c.signature(fi.decl, nil, owner)
	fi.tparams = map[string]*types.ParamDecl{}
	for i, tp := range fi.decl.TypeParams {
		fi.tparams[tp.Name] = fi.sig.tparams[i]
	}
	if fi.ent != nil {
		fi.ent.sig = fi.sig
	}
	if ownerDecl != nil {
		if ownerDecl.Funcs == nil {
			ownerDecl.Funcs = map[string]*types.Func{}
		}
		ownerDecl.Funcs[fi.decl.Name] = &fi.sig.fn
	}
}

// signature resolves a function declaration's types. Its return type is nil when inferred.
func (c *Checker) signature(d *ast.FuncDecl, parent *scope, owner string) *sig {
	s := &sig{name: d.Name, ownerName: owner}
	sc := &scope{parent: parent, tparams: map[string]*types.ParamDecl{}}
	for i := range d.TypeParams {
		tp := &d.TypeParams[i]
		pd := &types.ParamDecl{Name: tp.Name}
		s.tparams = append(s.tparams, pd)
		sc.tparams[tp.Name] = pd
		if c.mod != nil {
			c.info.typeParam(pd, tp, c.mod.path)
		}
	}
	for i, tp := range d.TypeParams {
		if tp.Bound != nil {
			s.tparams[i].Bound = c.resolveBound(tp.Bound, sc)
		}
	}
	c.bareBounds(s.tparams, d.TypeParams)
	s.fn.Required = len(d.Params)
	for i, p := range d.Params {
		s.fn.Params = append(s.fn.Params, c.resolveType(p.Type, sc))
		s.fn.Names = append(s.fn.Names, p.Name)
		s.defaults = append(s.defaults, p.Default != nil)
		if p.Default != nil && s.fn.Required == len(d.Params) {
			s.fn.Required = i
		}
	}
	if d.Return != nil {
		s.fn.Return = c.resolveType(d.Return, sc)
	}
	return s
}

// ---- type resolution

// scope is a lexical scope of the checker: locals, the types a block declares, and type
// parameters.
type scope struct {
	parent  *scope
	names   map[string]*local
	types   map[string]*entity
	tparams map[string]*types.ParamDecl
	// typeDecl names the type whose body this scope resolves.
	typeDecl string
}

// lookupTypeParam finds a type parameter. outside names the type declared in a block whose
// body reaches past its own parameters to those of the enclosing function, or is "".
func (sc *scope) lookupTypeParam(name string) (p *types.ParamDecl, outside string) {
	for s := sc; s != nil; s = s.parent {
		if s.tparams != nil {
			if p, ok := s.tparams[name]; ok {
				return p, outside
			}
		}
		if s.typeDecl != "" && outside == "" {
			outside = s.typeDecl
		}
	}
	return nil, ""
}

// resolveBound resolves a type parameter's bound, which alone may be an interface that is a
// bound only (section 4, Interfaces): the whole bound, not a part of it.
func (c *Checker) resolveBound(t ast.Type, sc *scope) types.Type {
	if tn, ok := t.(*ast.TypeName); ok {
		return c.resolveTypeName(tn, sc, true)
	}
	return c.resolveType(t, sc)
}

// resolveType turns a type expression into a type, reporting unknown names and wrong
// arities.
func (c *Checker) resolveType(t ast.Type, sc *scope) types.Type {
	switch x := t.(type) {
	case nil, *ast.BadType:
		return types.Invalid{}
	case *ast.TypeName:
		return c.resolveTypeName(x, sc, false)
	case *ast.RecordType:
		var fields []types.Field
		seen := map[string]bool{}
		for _, f := range x.Fields {
			if seen[f.Name] {
				c.errorf(codes.Redeclared, f.Pos, "the field %s is listed twice", f.Name)
			}
			seen[f.Name] = true
			fields = append(fields, types.Field{Name: f.Name, Type: c.resolveType(f.Type, sc)})
		}
		return types.Record{Fields: fields}
	case *ast.FuncType:
		f := types.Func{}
		for _, p := range x.Params {
			f.Params = append(f.Params, c.resolveType(p.Type, sc))
		}
		f.Required = len(f.Params)
		f.Return = c.resolveType(x.Return, sc)
		return f
	case *ast.UnionType:
		var members []types.Type
		for _, m := range x.Members {
			members = append(members, c.resolveType(m, sc))
		}
		u, err := types.MakeUnion(members)
		if err != nil {
			hint := ""
			var dup *types.DuplicateError
			if errors.As(err, &dup) {
				if t, ok := dup.Merged(); ok {
					hint = "; write " + types.String(t)
				}
			}
			c.errorf(codes.InvalidUnion, x.Pos, "%s%s", err, hint)
			return types.Invalid{}
		}
		return u
	}
	return types.Invalid{}
}

// resolveTypeName resolves a named type. whole marks a name that is a type parameter's whole
// bound or an alias's whole body, the two places that may name an interface that is a bound only
// (section 4, Interfaces).
func (c *Checker) resolveTypeName(x *ast.TypeName, sc *scope, whole bool) types.Type {
	t := c.resolveTypeNameParts(x, sc, whole)
	if c.info != nil {
		if _, ok := c.info.TypeNames[x]; !ok && !types.IsInvalid(t) {
			// a built-in: a primitive, null, void, never, Array, Map, or Set
			c.info.TypeNames[x] = []*Object{c.info.builtinType(x.Path[0], t)}
		}
	}
	return t
}

func (c *Checker) resolveTypeNameParts(x *ast.TypeName, sc *scope, whole bool) types.Type {
	name := x.Path[0]
	if c.mod != nil {
		// a use the resolver does not see, since it binds values: an import used as a type
		if c.mod.typeRefs == nil {
			c.mod.typeRefs = map[string]bool{}
		}
		c.mod.typeRefs[name] = true
	}
	if len(x.Path) == 1 {
		if p, outside := sc.lookupTypeParam(name); p != nil {
			if outside != "" {
				c.errorf(codes.Misplaced, x.Pos, "%s is declared in a block and cannot mention %s, a type parameter of the enclosing function", outside, name)
				return types.Invalid{}
			}
			if len(x.Args) > 0 {
				c.errorf(codes.Arguments, x.Pos, "the type parameter %s takes no type arguments", name)
			}
			if c.info != nil {
				c.info.TypeNames[x] = []*Object{c.info.typeParamObject(p)}
			}
			return types.Param{Decl: p}
		}
		switch name {
		case "null":
			return types.Null{}
		case "void":
			return types.Void{}
		case "never":
			return types.Never{}
		case "Array":
			if len(x.Args) != 1 {
				c.errorf(codes.Arguments, x.Pos, "Array takes one type argument")
				return types.Invalid{}
			}
			return types.Array{Elem: c.resolveType(x.Args[0], sc)}
		case "Map":
			if len(x.Args) != 2 {
				c.errorf(codes.Arguments, x.Pos, "Map takes two type arguments")
				return types.Invalid{}
			}
			return types.Map{Key: c.resolveType(x.Args[0], sc), Val: c.resolveType(x.Args[1], sc)}
		case "Set":
			if len(x.Args) != 1 {
				c.errorf(codes.Arguments, x.Pos, "Set takes one type argument")
				return types.Invalid{}
			}
			return types.Set{Elem: c.resolveType(x.Args[0], sc)}
		}
		if k, ok := builtinKinds[name]; ok {
			if len(x.Args) > 0 {
				c.errorf(codes.Arguments, x.Pos, "%s takes no type arguments", name)
			}
			return types.Prim{Kind: k}
		}
	}
	if p, _ := sc.lookupTypeParam(name); p != nil {
		c.errorf(codes.WrongKind, x.Pos, "%s is a type parameter, not a namespace", name)
		return types.Invalid{}
	}
	l, ent := c.lookup(sc, name)
	if l != nil {
		// Types and values share one namespace (section 3): a local hides an outer type or
		// namespace in a type as in an expression, since the interpreter evaluates the name in
		// this scope.
		what := "type"
		if len(x.Path) > 1 {
			what = "namespace"
		}
		c.errorf(codes.WrongKind, x.Pos, "%s is a variable, not a %s%s", name, what, c.hiddenType(sc, l))
		return types.Invalid{}
	}
	if ent == nil {
		c.errorf(codes.Undefined, x.Pos, "unknown type %s%s", name, c.namespaceHint(name))
		return types.Invalid{}
	}
	if ent.kind == entMissing {
		return types.Invalid{}
	}
	var parts []*Object
	note := func(e *entity) {
		if c.info != nil {
			parts = append(parts, c.info.object(e))
			c.info.TypeNames[x] = parts
		}
	}
	note(ent)
	for _, part := range x.Path[1:] {
		if ent.kind == entModule {
			next := c.moduleMember(ent, part, x.Pos)
			if next == nil {
				return types.Invalid{}
			}
			ent = next
			note(ent)
			continue
		}
		if ent.members == nil {
			c.errorf(codes.Undefined, x.Pos, "%s has no type %s", ent.name, part)
			return types.Invalid{}
		}
		next, ok := ent.members[part]
		if !ok {
			c.errorf(codes.Undefined, x.Pos, "%s has no type %s", ent.name, part)
			return types.Invalid{}
		}
		ent = next
		note(ent)
	}
	if ent.kind != entType {
		if ent.kind == entNamespace {
			c.errorf(codes.WrongKind, x.Pos, "%s is a namespace, not a type", x.Path[len(x.Path)-1])
		} else {
			c.errorf(codes.WrongKind, x.Pos, "%s is not a type", x.Path[len(x.Path)-1])
		}
		return types.Invalid{}
	}
	decl := ent.decl
	asType := !whole
	if decl.Kind == types.InterfaceDecl && decl.BoundOnly && asType {
		c.errorf(codes.WrongKind, x.Pos, "%s mentions Self beyond its receiver, so it is a bound only and not a type", decl.Name)
		return types.Invalid{}
	}
	if len(x.Args) != len(decl.Params) {
		c.errorf(codes.Arguments, x.Pos, "%s takes %s, got %d", decl.Name, plural(len(decl.Params), "type argument"), len(x.Args))
		return types.Invalid{}
	}
	var args []types.Type
	for _, a := range x.Args {
		args = append(args, c.resolveType(a, sc))
	}
	if ti := c.unresolved[decl]; ti != nil && (len(args) > 0 || decl.Kind == types.AliasDecl) {
		// A later declaration: its body is needed to check the arguments here, or to form a
		// union that names the alias. One whose body is being resolved is in a cycle with this
		// use, which checkAliasCycle and checkSelfArgs cover.
		c.resolveTypeOnce(ti)
	}
	n := types.Named{Decl: decl, Args: args}
	// Substituting the arguments forms unions under the same rules, at the use, in an alias's
	// body or a record's fields and in every instantiation they reach.
	if err := c.checkArgs(n); err != nil {
		c.errorf(codes.InvalidUnion, x.Pos, "%s: %s", types.String(n), err)
		return types.Invalid{}
	}
	c.checkWrittenBounds(n, x.Pos)
	if decl.Kind == types.AliasDecl && asType {
		if ie := c.boundOnlyAlias(decl); ie != nil {
			c.errorf(codes.WrongKind, x.Pos, "%s is %s, which mentions Self beyond its receiver, so it is a bound only and not a type", decl.Name, ie.Name)
			return types.Invalid{}
		}
	}
	return n
}

// boundOnlyAlias is the interface that is a bound only which an alias stands for, through
// aliases of aliases, or nil. The bodies are followed without substituting, since whether an
// interface is a bound only does not depend on its arguments, and the answer is remembered once
// every body on the way is resolved, so that a long chain of aliases is followed once.
func (c *Checker) boundOnlyAlias(d *types.Decl) *types.Decl {
	if ie, ok := c.boundOnly[d]; ok {
		return ie
	}
	var chain []*types.Decl
	seen := map[*types.Decl]bool{}
	var found *types.Decl
	for cur := d; cur != nil && cur.Kind == types.AliasDecl && !seen[cur]; {
		seen[cur] = true
		if ie, ok := c.boundOnly[cur]; ok {
			found = ie
			break
		}
		chain = append(chain, cur)
		n, ok := cur.Body.(types.Named)
		if !ok {
			if cur.Body == nil {
				return nil // not resolved yet: nothing to remember
			}
			break
		}
		if n.Decl.Kind == types.InterfaceDecl {
			if n.Decl.BoundOnly {
				found = n.Decl
			}
			break
		}
		cur = n.Decl
	}
	if c.boundOnly == nil {
		c.boundOnly = map[*types.Decl]*types.Decl{}
	}
	for _, a := range chain {
		c.boundOnly[a] = found
	}
	return found
}

// hiddenType notes the type or namespace that the local l hides, if any, for an error.
func (c *Checker) hiddenType(sc *scope, l *local) string {
	s := sc
	for s != nil && s.names[l.name] != l {
		s = s.parent
	}
	if s == nil {
		return ""
	}
	if _, e := c.lookup(s.parent, l.name); e != nil && (e.kind == entType || e.kind == entModule || e.kind == entNamespace) {
		return "; it hides the outer " + l.name + " here"
	}
	return ""
}

// lookupEntity finds a module-level or prelude name.
func (c *Checker) lookupEntity(name string) *entity {
	if c.mod != nil {
		if e, ok := c.mod.names[name]; ok {
			return e
		}
	}
	if e, ok := c.prelude[name]; ok {
		return e
	}
	return nil
}

// ---- modules

// checkModule checks a module's initializers and function bodies.
func (c *Checker) checkModule(mi *moduleInfo) {
	c.mod = mi
	if mi.m.File.Script {
		c.checkScript(mi)
	}
	for _, ti := range mi.types {
		if ti.scope == nil {
			c.checkDefaults(ti)
		}
	}
	hidden := c.hiddenInterfaces(mi)
	reported := map[*ast.VarDecl]bool{} // one error for a declaration that binds several names
	for _, v := range mi.vars {
		t := c.varType(v, ast.Pos{}, false)
		if v.decl.Export && !reported[v.decl] && c.exportedInterfaces(hidden, []types.Type{t}, v.decl.Pos, v.name, "type") {
			reported[v.decl] = true
		}
	}
	for _, fi := range mi.funcs {
		c.checkFunc(fi)
	}
	for _, t := range mi.m.File.Tests {
		c.mod, c.fn, c.flow, c.rigid = mi, nil, flow{}, nil
		c.testBody(t, nil)
	}
}

// checkDefaults checks the field defaults of a record type against the fields' types, in the
// scope of the declaration, outside every function, with the type's own parameters rigid as in
// a generic function's body (section 4, Records).
func (c *Checker) checkDefaults(ti *typeInfo) {
	rt, ok := ti.decl.Body.(*ast.RecordType)
	if !ok || ti.t.Kind != types.RecordDecl || ti.defaultsChecked {
		return
	}
	ti.defaultsChecked = true
	savedMod, savedFn, savedFlow, savedRigid := c.mod, c.fn, c.flow, c.rigid
	c.mod = ti.mod
	c.flow = flow{}
	tparams := map[string]*types.ParamDecl{}
	for i, tp := range ti.decl.TypeParams {
		tparams[tp.Name] = ti.t.Params[i]
	}
	c.rigid = withRigid(c.rigid, tparams)
	sc := &scope{parent: ti.scope, names: map[string]*local{}, tparams: tparams, typeDecl: ti.decl.Name}
	for i, f := range rt.Fields {
		if f.Default != nil {
			c.fn = &fnCtx{kind: "init", name: "default of " + ti.decl.Name + "." + f.Name}
			c.check(f.Default, sc, ti.t.Fields[i].Type)
		}
	}
	c.mod, c.fn, c.flow, c.rigid = savedMod, savedFn, savedFlow, savedRigid
}

// checkScript checks a script's body: its top-level var initializers and statements in source
// order, as the body of a function only the runtime calls (section 10, Scripts). The script's
// vars are its locals, so they narrow like locals; its functions, nested bodies declared
// without a position, see them at their declared types, through the module's entities.
func (c *Checker) checkScript(mi *moduleInfo) {
	if mi.script != 0 {
		return
	}
	mi.script = 1
	savedMod, savedFn, savedFlow, savedRigid := c.mod, c.fn, c.flow, c.rigid
	c.mod = mi
	c.fn = &fnCtx{kind: "script", name: "the script"}
	c.flow = flow{}
	c.rigid = nil
	sc := &scope{names: map[string]*local{}}
	for _, s := range mi.m.File.Stmts {
		switch st := s.(type) {
		case *ast.VarDecl:
			c.scriptVar(st, sc)
		case ast.Expr:
			// a statement of a script's top level is discarded (section 10, Scripts)
			c.discardBranches(st)
			c.droppedResult(st, c.synth(st, sc))
		}
	}
	mi.script = 2
	c.mod, c.fn, c.flow, c.rigid = savedMod, savedFn, savedFlow, savedRigid
}

// scriptVar checks a script's top-level var as a local of the script body, and gives the
// module's entity the type it declares, for the script's functions.
func (c *Checker) scriptVar(d *ast.VarDecl, sc *scope) {
	c.varDecl(d, sc)
	for _, nt := range targetNames(d.Target) {
		ent := c.mod.names[nt.Name]
		if ent == nil || ent.kind != entVar || ent.v.decl != d {
			continue
		}
		if ent.v.typ == nil {
			if l := sc.names[nt.Name]; l != nil {
				ent.v.typ = l.typ
			}
		}
		ent.v.reached = true
	}
}

// scriptResult checks what a script body returns: void or an Err (section 10, Scripts). A call
// such as Result.err(e) takes its Ok type from the void the script stands for.
func (c *Checker) scriptResult(e ast.Expr, sc *scope) {
	what := "a script"
	if c.fn != nil && c.fn.kind == "test" {
		what = "a test"
	}
	var t types.Type
	if call, ok := e.(*ast.Call); ok {
		okT := types.Named{Decl: c.prelude["Ok"].decl, Args: []types.Type{types.Void{}}}
		errT := types.Named{Decl: c.prelude["Err"].decl, Args: []types.Type{types.Invalid{}}}
		t = c.call(call, sc, types.Union{Members: []types.Type{okT, errT}})
	} else {
		t = c.synth(e, sc)
	}
	if types.IsInvalid(t) || types.IsNever(t) {
		return
	}
	for _, m := range types.Members(t) {
		switch x := types.Expand(m).(type) {
		case types.Void, types.Never:
			continue
		case types.Named:
			if x.Decl == c.prelude["Err"].decl {
				continue
			}
			if x.Decl == c.prelude["Ok"].decl && len(x.Args) == 1 && types.Equal(x.Args[0], types.Void{}) {
				continue // Result[void, E], which is void or an Err
			}
		}
		c.errorf(codes.TypeMismatch, e.Position(), "%s returns void or an Err, not %s", what, c.typeNames(t)[0])
		return
	}
}

// varType returns a module variable's type, inferring it from its initializer on first use.
// direct says the use is in a top-level initializer outside any nested body, where only the
// variables above may be referred to (section 10).
func (c *Checker) varType(v *varInfo, pos ast.Pos, direct bool) types.Type {
	if direct && c.fn != nil && c.fn.kind == "script" && c.fn.initVar == nil && v.mod == c.mod && !v.reached {
		c.errorf(codes.DeclarationOrder, pos, "%s is declared later in the module; a top-level initializer or statement may refer only to the variables above it", v.name)
		return types.Invalid{}
	}
	if v.typ == nil && v.mod.m.File.Script && v.mod.script == 0 {
		// A script's vars take their types from the body, which a function may need first.
		c.checkScript(v.mod)
		if v.typ != nil {
			return v.typ
		}
	}
	if direct && c.fn != nil && c.fn.initVar != nil && c.fn.initVar.mod == v.mod && v.index >= c.fn.initVar.index {
		c.errorf(codes.DeclarationOrder, pos, "%s is declared later in the module; a top-level initializer or statement may refer only to the variables above it", v.name)
		return types.Invalid{}
	}
	if v.typ != nil {
		return v.typ
	}
	g := v.group
	if g.state == 1 {
		if c.fn != nil && c.fn.initVar == v {
			c.errorf(codes.DeclarationOrder, pos, "%s is read in its own initializer", v.name)
			return types.Invalid{}
		}
		if g.stated != nil {
			return g.stated
		}
		if c.inInitOf(v) {
			if !g.selfReported {
				g.selfReported = true
				c.errorf(codes.NeedsAnnotation, pos, "%s is used by a function in its own initializer; state its type, as a type on the binding or a return type on the func", v.name)
			}
			return types.Invalid{}
		}
		c.errorf(codes.NeedsAnnotation, pos, "the type of %s depends on itself; annotate it", v.name)
		return types.Invalid{}
	}
	if g.state == 2 {
		if t, ok := g.types[v.name]; ok {
			v.typ = t
			return t
		}
		return types.Invalid{}
	}
	g.state = 1
	savedMod, savedFn, savedFlow := c.mod, c.fn, c.flow
	c.mod = v.mod
	c.fn = &fnCtx{kind: "init", initVar: v, name: "initializer of " + v.name}
	if v.mod.m.File.Script {
		// The script body is in progress and has not reached v, which a function needs now:
		// its initializer is checked out of order, where try still returns from the script.
		c.fn.kind = "script"
	}
	c.flow = flow{}
	sc := &scope{names: map[string]*local{}}
	d := g.decl
	var t types.Type
	_, single := d.Target.(*ast.NameTarget)
	if d.Type != nil {
		declared := c.resolveType(d.Type, sc)
		if single {
			g.stated = declared
		}
		c.check(d.Init, sc, declared)
		t = declared
	} else {
		if fl, ok := d.Init.(*ast.FuncLit); ok && fl.Return != nil && single {
			g.stated = c.litSignature(fl, sc).fn
		}
		t = c.synth(d.Init, sc)
	}
	g.stated = nil
	g.types = map[string]types.Type{}
	c.bindTargetTypes(d.Target, t, func(name string, ty types.Type) { g.types[name] = ty })
	g.state = 2
	c.mod, c.fn, c.flow = savedMod, savedFn, savedFlow
	if ty, ok := g.types[v.name]; ok {
		v.typ = ty
		return ty
	}
	v.typ = types.Invalid{}
	return v.typ
}

// inInitOf reports whether the body being checked is nested in v's initializer.
func (c *Checker) inInitOf(v *varInfo) bool {
	for f := c.fn; f != nil; f = f.parent {
		if f.initVar == v {
			return true
		}
	}
	return false
}

// ---- functions

// fnCtx is the function, lambda, go block, defer block, or initializer being checked.
type fnCtx struct {
	parent   *fnCtx
	kind     string
	name     string
	declared types.Type
	returns  []types.Type
	// tries holds the try expressions of a body whose return type is inferred, which must
	// come out a Result, or a Result or null (section 8).
	tries   []*ast.Unary
	fi      *funcInfo
	initVar *varInfo
	loops   []*loopCtx
}

type loopCtx struct {
	// breaks holds the state at each break, which the state after the loop joins.
	breaks []flow
}

// local is a local variable or parameter. pending marks a var whose initializer is being
// checked; stated says its type was written.
type local struct {
	name    string
	typ     types.Type
	slot    ast.Slot
	ctx     *fnCtx
	pos     ast.Pos
	node    ast.Node // what declares it: a *ast.NameTarget, a *ast.Param, or a *ast.Lambda for x
	pending bool
	// unset marks a parameter with a default while the defaults up to its own are checked.
	unset  bool
	stated bool
	// selfReported says a read from a function in its own initializer was reported, which
	// is reported once.
	selfReported bool
	// hidden marks the x of a lambda of arity zero, which is not in scope (section 6).
	hidden bool
}

// checkFunc checks a declared function's body, inferring its return type when it has none.
func (c *Checker) checkFunc(fi *funcInfo) {
	if fi.state != 0 {
		return
	}
	fi.state = 1
	savedMod, savedFn, savedFlow, savedRigid := c.mod, c.fn, c.flow, c.rigid
	c.mod = fi.mod
	s := fi.sig
	ctx := &fnCtx{kind: "func", name: s.fullName(), declared: s.fn.Return, fi: fi}
	c.fn = ctx
	c.flow = flow{}
	// A declared function is top level, so only its own type parameters are rigid in it, even
	// when its return type is inferred on demand from inside another generic function's body.
	c.rigid = withRigid(nil, fi.tparams)
	sc := &scope{names: map[string]*local{}, tparams: fi.tparams}
	c.declareParams(fi.decl.Params, s, sc, ctx)
	if fi.decl.Body != nil {
		s.inferring = s.fn.Return == nil
		t := c.inferBody(fi.decl.Body, sc, ctx)
		if s.fn.Return == nil {
			s.fn.Return = t
		}
		s.inferring = false
	}
	fi.state = 2
	c.mod, c.fn, c.flow, c.rigid = savedMod, savedFn, savedFlow, savedRigid
}

// withRigid is rigid with a function's own type parameters added.
func withRigid(rigid map[*types.ParamDecl]bool, own map[string]*types.ParamDecl) map[*types.ParamDecl]bool {
	if len(own) == 0 {
		return rigid
	}
	out := make(map[*types.ParamDecl]bool, len(rigid)+len(own))
	for p := range rigid {
		out[p] = true
	}
	for _, p := range own {
		out[p] = true
	}
	return out
}

// declareParams binds parameters as locals and checks their defaults.
func (c *Checker) declareParams(params []ast.Param, s *sig, sc *scope, ctx *fnCtx) {
	for i, p := range params {
		l := &local{name: p.Name, typ: s.fn.Params[i], slot: p.Slot, ctx: ctx, pos: p.Pos, node: &params[i]}
		c.info.localObject(l, c.mod.path)
		if !p.Slot.Discard {
			sc.names[p.Name] = l
		}
	}
	// Defaults run in parameter order after the arguments (section 6), so a default may not
	// read its own parameter or a later one that has a default: when that one is omitted too,
	// it is not set yet.
	saved := c.fn
	c.fn = ctx
	for _, p := range params {
		if p.Default != nil && !p.Slot.Discard {
			sc.names[p.Name].unset = true
		}
	}
	for i, p := range params {
		if p.Default != nil {
			c.check(p.Default, sc, s.fn.Params[i])
			if !p.Slot.Discard {
				sc.names[p.Name].unset = false
			}
		}
	}
	c.fn = saved
}

// inferBody checks a function body against its declared return type, or infers one from the
// body's value and its returns.
func (c *Checker) inferBody(body *ast.Block, sc *scope, ctx *fnCtx) types.Type {
	if _, void := ctx.declared.(types.Void); void {
		c.discard(body)
	}
	if ctx.declared != nil {
		c.block(body, sc, ctx.declared)
		return ctx.declared
	}
	t := c.block(body, sc, nil)
	all := append([]types.Type{t}, ctx.returns...)
	u, err := types.Join(all...)
	if err != nil {
		c.errorf(codes.NoCommonType, body.Pos, "the returns of %s do not form a valid type: %s; annotate the return type", ctx.name, err)
		return types.Invalid{}
	}
	if _, _, isResult := resultParts(types.Without(u, types.Null{})); !isResult && !invalidResult(u) {
		// A member that failed, such as Result.ok with E unsolved, was reported where it failed.
		for _, x := range ctx.tries {
			c.errorf(codes.Try, x.Pos, "try needs an enclosing function that returns a Result, but %s returns %s", ctx.name, types.String(u))
		}
	}
	return u
}

// returnTypeOf returns a function's return type, inferring it on demand; a function whose
// inference is in progress is a recursion that needs an annotation.
func (c *Checker) returnTypeOf(ent *entity, pos ast.Pos) types.Type {
	s := ent.sig
	if s.fn.Return != nil {
		return s.fn.Return
	}
	if ent.fn == nil {
		return types.Invalid{}
	}
	if s.inferring || ent.fn.state == 1 {
		c.errorf(codes.NeedsAnnotation, pos, "%s is recursive; state its return type", s.fullName())
		return types.Invalid{}
	}
	c.checkFunc(ent.fn)
	if s.fn.Return == nil {
		return types.Invalid{}
	}
	return s.fn.Return
}
