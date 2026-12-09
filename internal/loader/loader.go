// Package loader reads a program's modules, parses and resolves them, and orders them for
// initialization (section 10).
package loader

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"

	"ant-lang.org/ast"
	"ant-lang.org/internal/codes"
	"ant-lang.org/internal/pkg"
	"ant-lang.org/internal/resolve"
	"ant-lang.org/parser"
)

// Diagnostic is a load error with its position.
type Diagnostic struct {
	Path string
	Pos  ast.Pos
	// End is where the expression the diagnostic is about ends, when it names one: Pos is then
	// its start. Else it is zero, and the span is found from Pos (diag.Span).
	End ast.Pos
	Msg string
	// Code names the rule the diagnostic reports (spec/check.md section 3).
	Code codes.Code
	// Warning marks a warning, which reports code the checker accepts (spec/check.md section 4).
	Warning bool
	// Help says how to fix it, when the message does not; Fixes are edits that would, and
	// Related are other places that explain it.
	Help    string
	Fixes   []Fix
	Related []Related
}

// Fix is a set of edits that removes a diagnostic. Auto marks one that is safe to apply unread:
// the only fix offered, and, for an error, the one edit that could be meant.
type Fix struct {
	Title string
	Auto  bool
	Edits []Edit
}

// Edit replaces the text of the module at Path from Start up to End with Text; Start == End
// inserts.
type Edit struct {
	Path       string
	Start, End ast.Pos
	Text       string
}

// Related is another place that explains a diagnostic, such as the test a field path did not
// narrow by.
type Related struct {
	Path string
	Pos  ast.Pos
	Msg  string
}

// diagKey is what tells two diagnostics apart.
type diagKey struct {
	path     string
	pos, end ast.Pos
	msg      string
	code     codes.Code
}

func (d Diagnostic) key() diagKey { return diagKey{d.Path, d.Pos, d.End, d.Msg, d.Code} }

func (d Diagnostic) String() string {
	if d.Pos.Line == 0 {
		return d.Path + ": " + d.Msg
	}
	return fmt.Sprintf("%s:%d:%d: %s", d.Path, d.Pos.Line, d.Pos.Col, d.Msg)
}

// Config says where sources come from.
type Config struct {
	// FS supplies sources by slash-separated path; nil means the operating system.
	FS fs.FS
	// Sources overrides the text of modules by path.
	Sources map[string]string
	// Mode is the parser mode for the root module, unless its path names a declaration file
	// (parser.ModeOf); imports always parse as programs.
	Mode parser.Mode
	// Extra names the prelude binds in this program, beyond the standard ones.
	Extra []string
	// Session, when set, makes the root an input of a session: its fields accumulate in this
	// scope and may be declared again.
	Session *ast.ModuleScope
	// Imports, for a session, are the imports of earlier inputs still in force: the root takes
	// them before its own, without their text, so its positions stay those of its source.
	Imports []*ast.Import
	// Recover makes Load go on past errors, for an editor: a module with syntax errors is
	// parsed as far as it goes (parser.ParseRecover), a module that cannot be read or is in a
	// cycle leaves its import's Module at -1, and the program comes back with the diagnostics
	// instead of nil. Such a program is for analysis only and must not be run. Mode is Program.
	Recover bool
	// Packages finds the packages the program imports (packages.go). Nil means that none can be
	// loaded. Beside FS it reads the project and its ant.vendor from the fs.FS.
	Packages Packages
	// Dir, for a session, is the directory whose project the inputs read the names of packages
	// through; "" is the current directory.
	Dir string
	// Loaded lists the packages a session has loaded, each of which keeps its version: an
	// input that would load another version of one, or another tree, does not load.
	Loaded []*pkg.Package
	// AtImports reports a failure of a step of loading a program with packages at each import it
	// leaves unresolved, instead of once about the file it concerns, for a language server.
	AtImports bool
	// Builtins are the built-in packages of the host that runs the program, which an import
	// binds from here and never from a store (packages.md section 12).
	Builtins []Builtin
}

// A Builtin is a built-in package of a host: its path, its version, one number, and its
// declaration file, which is the source of its one module.
type Builtin struct {
	Path, Version string
	Src           string
	// Funcs names the functions that the host implements, as Image.new or as a name alone.
	Funcs map[string]bool
}

// Module is one loaded module.
type Module struct {
	Path  string // canonical, the module's identity
	File  *ast.File
	Index int
	// Pkg is the package of the store that holds the module, or nil for a file of the program's
	// own. The files of a package are one package, and the program's own files are another
	// (section 10, Tests).
	Pkg *pkg.Package
	// Name is how a trace names a module of a package, path@version/file, which reads the same
	// on every machine; "" for a file of the program's own, which its path names.
	Name string
	// Internal marks an internal file: a directory on its path from the package root, or for a
	// file of the program's own from the directory of the project file, is named internal
	// (section 10, Packages).
	Internal bool
	// Builtin marks the module of a built-in package: its File is the package's declaration
	// file, read as a module whose every declaration is exported, and its functions have no
	// body, since the host implements them (packages.md section 12).
	Builtin bool
	// Src, Layout, and Resolve are the module's source, layout, and the resolver's findings,
	// kept when loading with Recover.
	Src     string
	Layout  *parser.Layout
	Resolve *resolve.Info
	// Recovered is set when recovery read past a syntax error of the module, so that what the
	// parser dropped, declarations among it, is missing from File.
	Recovered bool
}

// Program is a loaded module graph.
type Program struct {
	// Modules in initialization order: every module after the modules it imports, the root last.
	Modules []*Module
	Root    *Module
	// Declared is the host's declaration files of the program: those beside its root (section
	// 10, Declaration files), in the order of their names.
	Declared []*Declared
}

// Declared is a host's declaration file, parsed.
type Declared struct {
	Path string // as messages show it
	File *ast.File
	Src  string
	// Layout is kept when loading with Recover, as a module's is.
	Layout *parser.Layout
	// Names are the prelude names the file binds: the owners of its declarations and its
	// unqualified names.
	Names []string
	// Err is the file's syntax error when the load does not recover: the file then declares
	// nothing, and the program loads without it, since only the checker reads the file. Under
	// Recover the error is among the load's diagnostics, as a module's is.
	Err *Diagnostic
}

type loader struct {
	cfg      Config
	diags    []Diagnostic
	modules  []*Module
	declared []*Declared
	beside   map[string]bool // each directory searched for declaration files, and each file read
	state    map[string]int  // 1: in progress, 2: done, 3: failed to parse
	index    map[string]*Module
	files    map[string]os.FileInfo // each module file read from the OS, by key

	// The program's packages (packages.go): the roots of the load, where its project is looked
	// for, and the project once a file of its own imported a package.
	roots        []target
	placed       bool
	rootKey      string // the real path of the first root, or "" for a session
	projectRoot  string // the directory of the project file, once projectFound
	projectFound bool
	rootDisplay  string
	dir          string
	opened       bool
	project      Project
	failed       *Fault                  // the last failure of a step
	reported     map[diagKey]bool        // the failures reported
	pkgs         map[string]*pkg.Package // the packages of the load's modules, by directory
}

func newLoader(cfg Config) *loader {
	return &loader{cfg: cfg, state: map[string]int{}, index: map[string]*Module{}, files: map[string]os.FileInfo{}, beside: map[string]bool{},
		reported: map[diagKey]bool{}, pkgs: map[string]*pkg.Package{}}
}

// root notes a root of the load, and returns its key, the path messages show, and its package
// when it is a file of the store, which is read as a file of its own package.
func (l *loader) root(root string) (key, display string, p *pkg.Package) {
	key, display = l.canonical(root, "")
	l.roots = append(l.roots, target{key: key, display: display, raw: root})
	l.place(root, key, display)
	if l.cfg.Session == nil {
		p = l.locate(realPath(root))
	}
	return key, display, p
}

// Load loads the module at root and everything it imports.
func Load(root string, cfg Config) (*Program, []Diagnostic) {
	l := newLoader(cfg)
	key, display, p := l.root(root)
	l.declare(root)
	m := l.visit(key, display, root, root, Diagnostic{}, true, p)
	if len(l.diags) > 0 {
		sort.SliceStable(l.diags, func(i, j int) bool {
			if l.diags[i].Path != l.diags[j].Path {
				return false
			}
			if l.diags[i].Pos.Line != l.diags[j].Pos.Line {
				return l.diags[i].Pos.Line < l.diags[j].Pos.Line
			}
			return l.diags[i].Pos.Col < l.diags[j].Pos.Col
		})
		if !cfg.Recover || m == nil {
			return nil, l.diags
		}
	}
	return &Program{Modules: l.modules, Root: m, Declared: l.declared}, l.diags
}

// LoadRoots loads the modules at roots and everything they import as one graph, in which each
// module is loaded once however many roots reach it, so that the programs can be checked
// together. It returns every diagnostic of the load, and the program of the roots whose own
// graphs loaded without one: a root that does not load is left out, with every module that only
// it reaches. Under cfg.Recover it keeps every module that parsed, with what recovery kept of
// it, so that the program can be checked past its errors. The program has no Root. A root must
// not be a declaration file. The roots have one project: that of the first is opened for all,
// so the roots of two project files, and a script that pins packages, are loaded apart.
func LoadRoots(roots []string, cfg Config) (*Program, []Diagnostic) {
	l := newLoader(cfg)
	mods := make([]*Module, len(roots))
	// The declaration files first, since a root may be a module another root imports, and each
	// module is resolved once, with the names of them all.
	for _, r := range roots {
		l.declare(r)
	}
	type placed struct {
		key, display string
		pkg          *pkg.Package
	}
	places := make([]placed, len(roots))
	for i, r := range roots {
		key, display, p := l.root(r)
		places[i] = placed{key, display, p}
	}
	for i, r := range roots {
		mods[i] = l.visit(places[i].key, places[i].display, r, r, Diagnostic{}, true, places[i].pkg)
	}
	if len(l.diags) == 0 {
		return &Program{Modules: l.modules, Declared: l.declared}, nil
	}
	if cfg.Recover {
		return &Program{Modules: l.modules, Declared: l.declared}, dedupe(l.diags)
	}
	diags := dedupe(l.diags)
	bad := map[string]bool{}
	for _, d := range diags {
		bad[d.Path] = true
	}
	// The program keeps the modules the clean roots reach, in their order, which keeps each
	// after the modules it imports, and every one of them is numbered again by its place.
	keep := map[int]bool{}
	for _, m := range mods {
		if m != nil && l.loaded(m, bad, map[int]bool{}) {
			l.reach(m, keep)
		}
	}
	index := map[int]int{}
	var kept []*Module
	for _, m := range l.modules {
		if keep[m.Index] {
			index[m.Index] = len(kept)
			kept = append(kept, m)
		}
	}
	for _, m := range kept {
		m.Index = index[m.Index]
		for _, imp := range m.File.Imports {
			imp.Module = index[imp.Module]
		}
	}
	return &Program{Modules: kept, Declared: l.declared}, diags
}

// Beside lists the host's declaration files of the program rooted at root: the files beside it
// whose names end in .d.ant, but for prelude.d.ant, by the paths that read them, in the order of
// their names (section 10, Declaration files). A root that is a declaration file, or an input of
// a session, has none.
func Beside(root string, cfg Config) []string {
	if cfg.Session != nil || cfg.Mode != parser.Program || parser.ModeOf(root) == parser.Declarations {
		return nil
	}
	// The root is a path of the file system, or of cfg.FS, or one only cfg.Sources knows; its
	// neighbors are found the same three ways.
	dir, join := filepath.Dir(root), filepath.Join
	if cfg.FS != nil {
		dir, join = path.Dir(path.Clean(root)), path.Join
	}
	names := map[string]bool{}
	var entries []fs.DirEntry
	if cfg.FS != nil {
		entries, _ = fs.ReadDir(cfg.FS, dir)
	} else {
		entries, _ = os.ReadDir(dir)
	}
	for _, e := range entries {
		if !e.IsDir() {
			names[e.Name()] = true
		}
	}
	// a file an editor has open and not saved, or one a host gives as text
	for p := range cfg.Sources {
		if path.Dir(p) == path.Clean(filepath.ToSlash(dir)) {
			names[path.Base(p)] = true
		}
	}
	var out []string
	for name := range names {
		if parser.ModeOf(name) == parser.Declarations && name != "prelude.d.ant" {
			out = append(out, join(dir, name))
		}
	}
	sort.Strings(out)
	return out
}

// declare reads the host's declaration files of the program rooted at root, each once, and adds
// the names they bind to those the resolver takes as the prelude's. A file with a syntax error
// declares what recovery kept of it when the load recovers, and is reported with the load's
// diagnostics; else it declares nothing and carries its error for the checker (Declared.Err).
func (l *loader) declare(root string) {
	for _, p := range Beside(root, l.cfg) {
		key, display := l.canonical(p, "")
		if l.beside[key] {
			continue
		}
		l.beside[key] = true
		src, ok := l.read(key, p)
		if !ok {
			continue
		}
		d := &Declared{Path: display, Src: src}
		if l.cfg.Recover {
			var errs []*parser.Error
			d.File, d.Layout, errs = parser.ParseRecover(display, src)
			for _, pe := range errs {
				l.diags = append(l.diags, Diagnostic{Path: display, Pos: pe.Pos, End: pe.End, Msg: pe.Msg, Code: codes.Syntax, Help: pe.Help})
			}
		} else {
			f, err := parser.Parse(display, src, parser.Declarations)
			if err != nil {
				// A program runs whatever state the files beside it are in, and a host that
				// provides the names never needed the file: the checker reports the error.
				pe := err.(*parser.Error)
				d.Err = &Diagnostic{Path: display, Pos: pe.Pos, End: pe.End, Msg: pe.Msg, Code: codes.Syntax, Help: pe.Help}
				d.File = &ast.File{Path: display, Declarations: true}
				l.declared = append(l.declared, d)
				continue
			}
			d.File = f
		}
		f := d.File
		seen := map[string]bool{}
		name := func(owner, name string) {
			if owner == "" {
				owner = name
			}
			if owner != "" && !seen[owner] {
				seen[owner] = true
				d.Names = append(d.Names, owner)
			}
		}
		for _, decl := range f.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				name(decl.Owner, decl.Name)
			case *ast.TypeDecl:
				name(decl.Owner, decl.Name)
			case *ast.VarDecl:
				name(decl.Owner, "")
			}
		}
		l.declared = append(l.declared, d)
		l.cfg.Extra = append(l.cfg.Extra[:len(l.cfg.Extra):len(l.cfg.Extra)], d.Names...)
	}
}

// Unprovided reports why the program cannot run in a host: the first read, in initialization
// order, of a name that a host's declaration file declares and the host does not provide, as
// provided tells. A declaration file declares and does not implement (section 10, Declaration
// files). It is nil for a program that reads no such name.
func (p *Program) Unprovided(provided func(name string) bool) *Diagnostic {
	from := map[string]string{}
	for _, d := range p.Declared {
		for _, name := range d.Names {
			if _, seen := from[name]; !seen && !provided(name) {
				from[name] = d.Path
			}
		}
	}
	if len(from) == 0 {
		return nil
	}
	var found *Diagnostic
	for _, m := range p.Modules {
		ast.Inspect(m.File, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && found == nil && id.Ref.Kind == ast.RefPrelude && from[id.Name] != "" {
				found = &Diagnostic{Path: m.File.Path, Pos: id.Pos, End: id.End, Code: codes.Undefined, Msg: fmt.Sprintf(
					"%s is declared in %s, which does not implement it: the program runs only in a host that provides %s",
					id.Name, from[id.Name], id.Name)}
			}
			return found == nil
		})
		if found != nil {
			break
		}
	}
	return found
}

// reach adds m and every module it reaches to seen, by index.
func (l *loader) reach(m *Module, seen map[int]bool) {
	if seen[m.Index] {
		return
	}
	seen[m.Index] = true
	for _, imp := range m.File.Imports {
		l.reach(l.modules[imp.Module], seen)
	}
}

// loaded reports whether m and every module it reaches loaded without a diagnostic.
func (l *loader) loaded(m *Module, bad map[string]bool, seen map[int]bool) bool {
	if seen[m.Index] {
		return true
	}
	seen[m.Index] = true
	if bad[m.File.Path] {
		return false
	}
	for _, imp := range m.File.Imports {
		if imp.Module < 0 || !l.loaded(l.modules[imp.Module], bad, seen) {
			return false
		}
	}
	return true
}

// dedupe drops each diagnostic equal to one before it.
func dedupe(diags []Diagnostic) []Diagnostic {
	seen := map[diagKey]bool{}
	out := diags[:0:0]
	for _, d := range diags {
		if !seen[d.key()] {
			seen[d.key()] = true
			out = append(out, d)
		}
	}
	return out
}

// canonical returns a module's identity key and the path used in messages. raw is the path as
// written; importer is the raw path of the importing module, or "" for the root.
func (l *loader) canonical(raw, importer string) (key, display string) {
	joined := l.join(raw, importer)
	if l.cfg.FS != nil || l.isSource(joined) {
		return path.Clean(joined), path.Clean(joined)
	}
	abs, err := filepath.Abs(joined)
	if err != nil {
		return joined, joined
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	// A spelling the path cannot settle, another case on a case-insensitive file system or a
	// hard link, still names a file already seen.
	if info, err := os.Stat(abs); err == nil {
		for key, seen := range l.files {
			if os.SameFile(seen, info) {
				return key, joined
			}
		}
		l.files[abs] = info
	}
	return abs, joined
}

// join returns the path of the module raw names, as written in importer, the raw path of the
// importing module, or "" for the root. An absolute path names the module itself, as a file of a
// package and an import that a session keeps are named; a relative one is resolved against the
// importing file.
func (l *loader) join(raw, importer string) string {
	if importer == "" || path.IsAbs(raw) || filepath.IsAbs(raw) {
		return raw
	}
	if l.cfg.FS != nil || l.isSource(importer) {
		return path.Join(path.Dir(importer), raw)
	}
	return filepath.Join(filepath.Dir(importer), raw)
}

func (l *loader) isSource(p string) bool {
	_, ok := l.cfg.Sources[path.Clean(p)]
	return ok
}

func (l *loader) read(key, raw string) (string, bool) {
	if src, ok := l.cfg.Sources[path.Clean(raw)]; ok {
		return src, true
	}
	if src, ok := l.cfg.Sources[key]; ok {
		return src, true
	}
	var data []byte
	var err error
	if l.cfg.FS != nil {
		data, err = fs.ReadFile(l.cfg.FS, key)
	} else {
		data, err = os.ReadFile(key)
	}
	if err != nil {
		return "", false
	}
	return string(data), true
}

func (l *loader) visit(key, display, raw, written string, at Diagnostic, root bool, p *pkg.Package) *Module {
	switch l.state[key] {
	case 1:
		l.diags = append(l.diags, Diagnostic{Path: at.Path, Pos: at.Pos, Msg: fmt.Sprintf("import cycle through %s", display), Code: codes.Import})
		return nil
	case 2:
		return l.index[key]
	case 3:
		return nil // its syntax error is reported once
	}
	if !root && parser.ModeOf(display) == parser.Declarations {
		l.diags = append(l.diags, Diagnostic{Path: at.Path, Pos: at.Pos, Msg: fmt.Sprintf(
			"cannot import %q: a declaration file declares names for the prelude and cannot be imported", written), Code: codes.Import})
		return nil
	}
	src, ok := l.read(key, raw)
	if !ok {
		if root {
			l.diags = append(l.diags, Diagnostic{Path: display, Msg: "cannot read the module", Code: codes.MissingModule})
		} else {
			l.diags = append(l.diags, Diagnostic{Path: at.Path, Pos: at.Pos, Msg: fmt.Sprintf("cannot find module %q", written), Code: codes.MissingModule})
		}
		return nil
	}
	mode := parser.Program
	if root {
		mode = l.cfg.Mode
		if parser.ModeOf(display) == parser.Declarations {
			mode = parser.Declarations
		}
	}
	var f *ast.File
	var layout *parser.Layout
	recovered := false
	if l.cfg.Recover {
		var errs []*parser.Error
		f, layout, errs = parser.ParseRecover(display, src)
		recovered = len(errs) > 0
		for _, pe := range errs {
			l.diags = append(l.diags, Diagnostic{Path: display, Pos: pe.Pos, End: pe.End, Msg: pe.Msg, Code: codes.Syntax, Help: pe.Help})
		}
	} else {
		var err error
		f, err = parser.Parse(display, src, mode)
		if err != nil {
			pe := err.(*parser.Error)
			l.diags = append(l.diags, Diagnostic{Path: display, Pos: pe.Pos, End: pe.End, Msg: pe.Msg, Code: codes.Syntax, Help: pe.Help})
			l.state[key] = 3
			return nil
		}
	}
	l.state[key] = 1
	kept := 0 // the imports a session keeps in force, which come first
	if root && len(l.cfg.Imports) > 0 {
		kept = len(l.cfg.Imports)
		imports := make([]*ast.Import, 0, len(l.cfg.Imports)+len(f.Imports))
		for _, imp := range l.cfg.Imports {
			c := *imp
			imports = append(imports, &c)
		}
		f.Imports = append(imports, f.Imports...)
	}
	var info *resolve.Info
	if !f.Declarations {
		// A declaration file has no scopes to resolve: the checker reads its signatures.
		opts := resolve.Options{Extra: l.cfg.Extra}
		if root && l.cfg.Session != nil {
			opts.Session = true
			opts.Fields = l.cfg.Session
		}
		// what each name refers to, which the language server and the checker's warnings read
		opts.Info = resolve.NewInfo()
		for _, e := range resolve.Resolve(f, opts) {
			l.diags = append(l.diags, Diagnostic{Path: display, Pos: e.Pos, Msg: e.Msg, Code: e.Code, Help: e.Help})
		}
		info = opts.Info
	}
	m := &Module{Path: key, File: f, Resolve: info, Pkg: p}
	if p != nil {
		at := key
		if root {
			at = l.real(raw) // a root given as text is placed by its path
		}
		if rel, err := filepath.Rel(p.Dir, at); err == nil {
			m.Name = p.Name(filepath.ToSlash(rel))
			m.Internal = pkg.Internal(filepath.ToSlash(rel))
		}
	} else if dir := l.projectDir(); dir != "" {
		// by the real path, as the project's directory is: a file given as text, as an editor
		// gives an open one, is keyed by its path as written
		if rel, err := filepath.Rel(dir, l.real(key)); err == nil && filepath.IsLocal(rel) {
			m.Internal = pkg.Internal(filepath.ToSlash(rel))
		}
	}
	if l.cfg.Recover {
		m.Src, m.Layout = src, layout
		m.Recovered = recovered
	}
	for i, imp := range f.Imports {
		t, ok := l.target(m, imp, raw, display, i < kept)
		if !ok {
			imp.Module = -1
			continue
		}
		childDisplay := t.display
		var child *Module
		if t.builtin != nil {
			child = l.builtin(t)
		} else {
			child = l.visit(t.key, t.display, t.raw, imp.Path, Diagnostic{Path: display, Pos: imp.Pos}, false, t.pkg)
		}
		if child == nil {
			imp.Module = -1
		}
		if child != nil && parser.IsTestFile(childDisplay) {
			switch {
			case !parser.IsTestFile(display):
				l.diags = append(l.diags, Diagnostic{Path: display, Pos: imp.Pos, Msg: fmt.Sprintf(
					"cannot import %q: it is a test file, which only another test file can import", imp.Path), Code: codes.Import})
			case !samePackage(m.Pkg, child.Pkg):
				l.diags = append(l.diags, Diagnostic{Path: display, Pos: imp.Pos, Msg: fmt.Sprintf(
					"cannot import %q: it is a test file of another package, and a test file imports the test files of its own package only", imp.Path), Code: codes.Import})
			}
		}
		if child != nil && child.Internal && child.Pkg != nil && !samePackage(m.Pkg, child.Pkg) {
			l.diags = append(l.diags, Diagnostic{Path: display, Pos: imp.Pos, Msg: fmt.Sprintf(
				"cannot import %q: it is an internal file of %s, which only the package's own files import", imp.Path, child.Pkg.Path), Code: codes.Import})
		}
		if child != nil {
			imp.Module = child.Index
			if child.File.Script {
				// Reported at the import, naming the statement that made the module a script,
				// since that statement is the likelier mistake (section 10, Scripts).
				l.diags = append(l.diags, Diagnostic{Path: display, Pos: imp.Pos, Msg: fmt.Sprintf(
					"cannot import %q: it is a script, made one by the statement at %s:%d:%d, and a script cannot be imported",
					imp.Path, childDisplay, child.File.FirstStmt.Line, child.File.FirstStmt.Col), Code: codes.Import})
			}
		}
	}
	l.state[key] = 2
	m.Index = len(l.modules)
	l.modules = append(l.modules, m)
	l.index[key] = m
	return m
}

// builtin loads the module of a built-in package, once (packages.md section 12): its declaration
// file, parsed as one and then read as a module, in which every declaration is exported. What
// the file may not hold is reported in the file, as a syntax error of it is: both are mistakes
// of the host, and no program that imports the package loads.
func (l *loader) builtin(t target) *Module {
	switch l.state[t.key] {
	case 2:
		return l.index[t.key]
	case 3:
		return nil
	}
	b, display := t.builtin, t.display
	bad := func(pos ast.Pos, format string, args ...any) {
		l.diags = append(l.diags, Diagnostic{Path: display, Pos: pos, Msg: fmt.Sprintf(format, args...), Code: codes.Misplaced})
	}
	var f *ast.File
	var layout *parser.Layout
	if l.cfg.Recover {
		var errs []*parser.Error
		f, layout, errs = parser.ParseRecover(display, b.Src)
		for _, pe := range errs {
			l.diags = append(l.diags, Diagnostic{Path: display, Pos: pe.Pos, End: pe.End, Msg: pe.Msg, Code: codes.Syntax, Help: pe.Help})
		}
	} else {
		var err error
		if f, err = parser.Parse(display, b.Src, parser.Declarations); err != nil {
			pe := err.(*parser.Error)
			l.diags = append(l.diags, Diagnostic{Path: display, Pos: pe.Pos, End: pe.End, Msg: pe.Msg, Code: codes.Syntax, Help: pe.Help})
			l.state[t.key] = 3
			return nil
		}
	}
	declared := map[string]bool{}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			name := d.Name
			if d.Owner != "" {
				name = d.Owner + "." + d.Name
			}
			declared[name] = true
			if !b.Funcs[name] {
				bad(d.Pos, "the host has no function for %s: a built-in package implements every func it declares", name)
			}
			d.Export = true
		case *ast.TypeDecl:
			switch {
			case d.Owner != "":
				bad(d.Pos, "type %s.%s: a built-in package declares its types unqualified, as a module does", d.Owner, d.Name)
			case d.Body == nil:
				bad(d.Pos, "type %s has no body: a built-in package declares no opaque type", d.Name)
			}
			d.Export = true
		case *ast.VarDecl:
			bad(d.Pos, "a built-in package declares no constant: declare a function that returns the value")
		}
	}
	for _, name := range sortedKeys(b.Funcs) {
		if !declared[name] {
			bad(ast.Pos{}, "the host has a function for %s, which the file does not declare", name)
		}
	}
	// From here the file is a module: its names are resolved, since a default is an expression
	// that the program evaluates, and the checker reads its declarations as exports.
	f.Declarations = false
	opts := resolve.Options{Extra: l.cfg.Extra, Info: resolve.NewInfo()}
	for _, e := range resolve.Resolve(f, opts) {
		l.diags = append(l.diags, Diagnostic{Path: display, Pos: e.Pos, Msg: e.Msg, Code: e.Code, Help: e.Help})
	}
	m := &Module{Path: t.key, File: f, Resolve: opts.Info, Pkg: t.pkg, Builtin: true}
	if l.cfg.Recover {
		m.Src, m.Layout = b.Src, layout
	}
	l.state[t.key] = 2
	m.Index = len(l.modules)
	l.modules = append(l.modules, m)
	l.index[t.key] = m
	return m
}

func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Settle drops the diagnostics that only follow from a syntax error that recovery read past, as
// ant check and the language server report them: on a line with a syntax error, every other
// diagnostic, since the line was not read as written. It drops the warnings of a file that has an
// error too: a warning is about code the checker accepts (spec/check.md section 4).
func Settle(diags []Diagnostic) []Diagnostic {
	type line struct {
		path string
		n    int
	}
	syntax := map[line]bool{}
	broken := map[string]bool{} // the files with an error, whose warnings are dropped
	for _, d := range diags {
		if d.Code == codes.Syntax && d.Pos.Line > 0 {
			syntax[line{d.Path, d.Pos.Line}] = true
		}
		if !d.Warning {
			broken[d.Path] = true
		}
	}
	out := diags[:0:0]
	for _, d := range diags {
		if (d.Code == codes.Syntax || !syntax[line{d.Path, d.Pos.Line}]) && !(d.Warning && broken[d.Path]) {
			out = append(out, d)
		}
	}
	return out
}
