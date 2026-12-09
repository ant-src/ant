package loader

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"ant-lang.org/ast"
	"ant-lang.org/internal/codes"
	"ant-lang.org/internal/pkg"
	"ant-lang.org/parser"
)

// Packages finds the packages a program imports (spec/packages.md section 5): the lookups of
// loading a program, behind one interface. With none, an import of a package is a missing
// module, which is all a host that gives a program its sources gets.
type Packages interface {
	// Locate reports the package that holds the file at a real path, when the file lies in the
	// store of packages, and the file's path from the package root.
	Locate(file string) (p *pkg.Package, rel string, ok bool)
	// ProjectFile is the project file of a program whose root lies in dir, a real path: the
	// ant.json there or in the nearest directory above, or "".
	ProjectFile(dir string) string
	// Open takes the steps of loading for a program, when a file of its own first imports a
	// package: it finds the project file and checks the lock, or selects for a script that has
	// none. A step that fails is a Fault.
	Open(o Opening) (Project, *Fault)
}

// An Opening is what Packages.Open is told of a program.
type Opening struct {
	// Dir is where the search for the project file starts: the directory of the root module's
	// real path, or for a session the current directory.
	Dir string
	// Root is the real path of the root module, beside which the lock of a script lies, or ""
	// for a session, which has none.
	Root string
	// Name is the root module as messages show it, for a message that names the command that
	// writes the lock of a script.
	Name string
	// Pins lists the pinned imports of the program's own files: its root and what it imports
	// by relative path, at any depth. A program with a project file is not asked.
	Pins func() []Pin
	// Show gives a file as messages show it, for a message that names the project file.
	Show func(file string) string
}

// A Project resolves the imports of one program that name a package.
type Project interface {
	// Resolve finds the file that an import path names: one written in a file of the package
	// from, or in a file of the program's own when from is nil; test says that the importing
	// file is a test file. It returns the file's real path in the store and the package that
	// holds it. Its error is an *ImportError, which is reported at the import, or a *Fault.
	Resolve(from *pkg.Package, path string, test bool) (file string, p *pkg.Package, err error)
}

// A Pin is a pinned import of one of the program's own files: the package and the version it
// writes, and where. An import that a session keeps in force has no place.
type Pin struct {
	Req  pkg.Requirement
	File string // as messages show it
	Pos  ast.Pos
}

// A Fault is a failure of a step of loading: what is wrong with a project as a whole, such as a
// lock that is out of date or a package that cannot be fetched. It is reported once, about a
// file and with no position, and the imports it leaves unresolved report nothing more.
type Fault struct {
	// File is the file it is about: an ant.json or a lock, or "" for the script at the root.
	File string
	Msg  string
}

func (f *Fault) Error() string { return f.File + ": " + f.Msg }

// An ImportError is an import of a package that cannot be resolved, reported at the import.
type ImportError struct {
	Code codes.Code // Import or MissingModule
	Msg  string
	Help string
}

func (e *ImportError) Error() string { return e.Msg }

// target is the module an import names: its key, the path messages show, the path its own
// relative imports are joined to, and its package, nil for a file of the program's own. For a
// built-in package it has the host's package, and its key names no file.
type target struct {
	key, display, raw string
	pkg               *pkg.Package
	builtin           *Builtin
}

// hostBuiltin is the built-in package of the host at a path and a version, or nil, and the
// versions of the path that the host has, lowest first.
func (l *loader) hostBuiltin(path, version string) (found *Builtin, versions []string) {
	for i := range l.cfg.Builtins {
		b := &l.cfg.Builtins[i]
		if b.Path != path {
			continue
		}
		versions = append(versions, b.Version)
		if b.Version == version {
			found = b
		}
	}
	sort.Slice(versions, func(i, j int) bool { return pkg.Compare(versions[i], versions[j]) < 0 })
	return found, versions
}

// builtinTarget is the module of a built-in package that an import reached, bound from the host
// that runs the program (packages.md section 12). A host that has no such package at that
// version is a missing module, reported at the import with the versions it has.
func (l *loader) builtinTarget(imp *ast.Import, p *pkg.Package, fail func(codes.Code, string, string) (target, bool)) (target, bool) {
	b, versions := l.hostBuiltin(p.Path, p.Version)
	if b == nil {
		has := ""
		for i, v := range versions {
			sep := "; it has "
			if i > 0 {
				sep = " and "
			}
			has += sep + p.Path + "@" + v
		}
		return fail(codes.MissingModule, fmt.Sprintf(
			"cannot import %q: the host that runs the program has no built-in package %s@%s%s", imp.Path, p.Path, p.Version, has), "")
	}
	if have, ok := l.pkgs[p.Dir]; ok {
		p = have
	} else {
		l.pkgs[p.Dir] = p
	}
	file := pkg.BuiltinFile(p.Path, p.Version)
	return target{key: file, display: file, raw: file, pkg: p, builtin: b}, true
}

// pinHelp offers the pin of a built-in package to an import that names it where no project file
// gives the name a version: the highest version the host has.
func (l *loader) pinHelp(form pkg.Import) string {
	if form.Form != pkg.Named || !form.Builtin() {
		return ""
	}
	_, versions := l.hostBuiltin(form.Name, "")
	if len(versions) == 0 {
		return ""
	}
	return fmt.Sprintf("write %q, which pins the built-in package in a program with no project file", form.Name+"@"+versions[len(versions)-1])
}

// place notes the first root of the load: the program whose project the loader opens.
func (l *loader) place(root, key, display string) {
	if l.placed {
		return
	}
	l.placed = true
	l.rootDisplay = display
	if l.cfg.FS != nil {
		// In a host's fs.FS the root is placed by its path there, from which the project file
		// is looked for up to the root of the file system (packages.md section 10).
		if l.cfg.Session == nil {
			l.rootKey = key
			l.dir = path.Dir(key)
		}
		return
	}
	if l.cfg.Session != nil {
		// A session has no root module: it reads names as a file in the current directory
		// would, also for a file that :load evaluates.
		dir := l.cfg.Dir
		if dir == "" {
			dir, _ = os.Getwd()
		}
		l.dir = realPath(dir)
		return
	}
	// A module given as text is placed by its path, as a file there would be.
	l.rootKey = key
	if !filepath.IsAbs(key) || l.isSource(root) {
		l.rootKey = realPath(root)
	}
	l.dir = filepath.Dir(l.rootKey)
}

// projectDir is the directory of the program's project file, from which a file of the program's
// own is internal (section 10, Packages), or "" when there is none.
func (l *loader) projectDir() string {
	if !l.projectFound {
		l.projectFound = true
		if l.cfg.Packages != nil && l.dir != "" {
			if file := l.cfg.Packages.ProjectFile(l.dir); file != "" && l.cfg.FS != nil {
				l.projectRoot = path.Dir(file)
			} else if file != "" {
				l.projectRoot = filepath.Dir(file)
			}
		}
	}
	return l.projectRoot
}

// realPath is p as an absolute path with its links resolved, or those of its directory when
// there is no such file.
// real is the path of a file that rules of place are decided by: its real path on the disk, or
// its path in a host's fs.FS, which has no links and whose paths are already clean.
func (l *loader) real(p string) string {
	if l.cfg.FS != nil {
		return path.Clean(strings.TrimPrefix(p, "/"))
	}
	return realPath(p)
}

func realPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	if real, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		return filepath.Join(real, filepath.Base(abs))
	}
	return abs
}

// locate is the package of the store that holds the file at a real path, or nil.
func (l *loader) locate(key string) *pkg.Package {
	if l.cfg.Packages == nil || l.cfg.FS == nil && !filepath.IsAbs(key) {
		return nil
	}
	p, _, ok := l.cfg.Packages.Locate(key)
	if !ok {
		return nil
	}
	// one value for each package of a load, so that two modules of it compare by it
	if have, ok := l.pkgs[p.Dir]; ok {
		return have
	}
	l.pkgs[p.Dir] = p
	return p
}

// open takes the steps of loading for the program, once. It is nil when a step failed, which
// is reported.
func (l *loader) open() Project {
	if !l.opened {
		l.opened = true
		o := Opening{Dir: l.dir, Root: l.rootKey, Pins: l.pins, Show: l.show}
		if o.Root != "" {
			o.Name = l.rootDisplay
		}
		proj, fault := l.cfg.Packages.Open(o)
		if fault != nil {
			l.fault(fault)
		} else {
			l.project = proj
		}
	}
	return l.project
}

// fault reports a failure of a step of loading once, about a file and with no position.
func (l *loader) fault(f *Fault) {
	l.failed = f
	if l.cfg.AtImports {
		return
	}
	file := l.rootDisplay
	if f.File != "" {
		file = l.show(f.File)
	}
	d := Diagnostic{Path: file, Msg: f.Msg, Code: codes.MissingModule}
	if !l.reported[d.key()] {
		l.reported[d.key()] = true
		l.diags = append(l.diags, d)
	}
}

// atImport reports the failure of a step at an import that it leaves unresolved, for a language
// server: a diagnostic about another file would not be seen.
func (l *loader) atImport(display string, imp *ast.Import) {
	if !l.cfg.AtImports || l.failed == nil {
		return
	}
	msg := l.failed.Msg
	if l.failed.File != "" {
		msg = l.show(l.failed.File) + ": " + msg
	}
	l.diags = append(l.diags, Diagnostic{Path: display, Pos: imp.PathPos, End: imp.PathEnd, Msg: msg, Code: codes.MissingModule})
}

// show is the path of a file as messages show it: from the current directory when the root was
// given by a relative path, as the paths of the program's modules then are.
func (l *loader) show(file string) string {
	if filepath.IsAbs(l.rootDisplay) || !filepath.IsAbs(file) {
		return file
	}
	cwd, err := os.Getwd()
	if err != nil {
		return file
	}
	if rel, err := filepath.Rel(realPath(cwd), file); err == nil {
		return rel
	}
	return file
}

// names reports whether written, a relative path, names a file from the module at raw.
func (l *loader) names(written, raw string) bool {
	key, _ := l.canonical(written, raw)
	if l.cfg.FS != nil || l.isSource(l.join(written, raw)) {
		_, ok := l.read(key, l.join(written, raw))
		return ok
	}
	info, err := os.Stat(key)
	return err == nil && info.Mode().IsRegular()
}

// target finds the module an import of m names, by the form of its path (section 10,
// Packages). kept marks an import that a session keeps in force, which names its module by the
// path it was loaded from and is resolved already. It is false when the import cannot be
// resolved, which is reported.
func (l *loader) target(m *Module, imp *ast.Import, raw, display string, kept bool) (target, bool) {
	fail := func(code codes.Code, msg, help string) (target, bool) {
		l.diags = append(l.diags, Diagnostic{Path: display, Pos: imp.Pos, Msg: msg, Code: code, Help: help})
		return target{}, false
	}
	if kept {
		// A session keeps a built-in package by the path that names its module.
		if path, version, ok := pkg.BuiltinOfFile(imp.Path); ok {
			return l.builtinTarget(imp, pkg.NewBuiltin(path, version), fail)
		}
		key, disp := l.canonical(imp.Path, "")
		return target{key: key, display: disp, raw: imp.Path, pkg: l.locate(key)}, true
	}
	form, err := pkg.ParseImport(imp.Path)
	if err != nil {
		fe := err.(*pkg.FormError)
		help := ""
		if fe.Offer != "" && l.names(fe.Offer, raw) {
			help = fmt.Sprintf("write %q for the file beside this one", fe.Offer)
		}
		return fail(codes.Import, fe.Msg, help)
	}
	if form.Form == pkg.Relative {
		key, disp := l.canonical(imp.Path, raw)
		p := m.Pkg
		if p == nil {
			p = l.locate(key)
		} else if rel, err := filepath.Rel(p.Dir, key); err != nil || !filepath.IsLocal(rel) {
			return fail(codes.Import, fmt.Sprintf(
				"cannot import %q: the path leaves the package %s, and a file of a package imports the files of its package and, by name, its dependencies",
				imp.Path, p.Path), "")
		}
		return target{key: key, display: disp, raw: l.join(imp.Path, raw), pkg: p}, true
	}
	if l.cfg.Packages == nil {
		// With no store and no project file to read, a pin of a built-in package still binds.
		if form.Form == pkg.Pinned && form.Builtin() {
			return l.builtinTarget(imp, pkg.NewBuiltin(form.Path, form.Version), fail)
		}
		return fail(codes.MissingModule, fmt.Sprintf(
			"cannot import %q: packages cannot be loaded here: the host that runs the program gives it no store of packages", imp.Path), l.pinHelp(form))
	}
	proj := l.open()
	if proj == nil {
		l.atImport(display, imp)
		return target{}, false
	}
	file, p, err := proj.Resolve(m.Pkg, imp.Path, parser.IsTestFile(display))
	switch err := err.(type) {
	case nil:
	case *Fault:
		l.fault(err)
		l.atImport(display, imp)
		return target{}, false
	case *ImportError:
		help := err.Help
		if help == "" && err.Code == codes.MissingModule && m.Pkg == nil {
			help = l.pinHelp(form)
		}
		if help == "" && err.Code == codes.MissingModule && m.Pkg == nil && l.names("./"+imp.Path, raw) {
			help = fmt.Sprintf("write %q for the file beside this one", "./"+imp.Path)
		}
		return fail(err.Code, err.Msg, help)
	default:
		return fail(codes.MissingModule, err.Error(), "")
	}
	// A package that a session has loaded keeps its version for the session. It is the same
	// package wherever its directory is, so ant vendor may move it between the store and a
	// project's ant.vendor (packages.md section 10): the file is then taken from the directory
	// the session loaded, so that no module is loaded twice. When that directory no longer
	// holds the file, the input does not load: loading it from the other directory would make a
	// second package of the one the session has.
	for _, have := range l.cfg.Loaded {
		if have.Path != p.Path || have.Version != p.Version || have.Hash != p.Hash || have.Dir == p.Dir {
			continue
		}
		rel, err := filepath.Rel(p.Dir, file)
		moved := filepath.Join(have.Dir, rel)
		if err != nil || !l.isSource(moved) && !l.exists(moved) {
			return fail(codes.Import, fmt.Sprintf(
				"cannot import %q: the session loaded %s %s from %s, which no longer holds it: :reset starts a new session",
				imp.Path, p.Path, p.Version, have.Dir), "")
		}
		file, p = moved, have
		break
	}
	if have, ok := l.pkgs[p.Dir]; ok {
		p = have
	} else {
		l.pkgs[p.Dir] = p
	}
	for _, have := range l.cfg.Loaded {
		if have.Path == p.Path && have.Line() == p.Line() && (have.Version != p.Version || have.Hash != p.Hash) {
			was, now := have.Version, p.Version
			if was == now {
				was, now = was+" with the hash "+have.Hash, "the hash "+p.Hash
			}
			return fail(codes.Import, fmt.Sprintf(
				"cannot import %q: the session has loaded %s at %s, and this input needs %s: a package keeps its version for a session, and :reset starts a new one",
				imp.Path, p.Path, was, now), "")
		}
	}
	if p.Builtin() {
		return l.builtinTarget(imp, p, fail)
	}
	key, disp := l.canonical(file, "")
	return target{key: key, display: disp, raw: file, pkg: p}, true
}

// A Scanner reads the imports of files without parsing them whole, each file once, to tell
// which programs pin packages in their imports.
type Scanner struct {
	l     *loader
	files map[string]*scanned
}

// scanned is what a Scanner keeps of a file: the pins it writes, and the files it imports by
// relative path.
type scanned struct {
	pins     []Pin
	relative []target
}

// NewScanner makes a Scanner that reads sources as cfg says.
func NewScanner(cfg Config) *Scanner {
	return &Scanner{l: newLoader(cfg), files: map[string]*scanned{}}
}

// Pins lists the pinned imports of the own files of the program rooted at root: the root and
// what it imports by relative path, at any depth. A file of a package is not one of them.
func (s *Scanner) Pins(root string) []Pin {
	key, display := s.l.canonical(root, "")
	return s.pins([]target{{key: key, display: display, raw: root}})
}

// Group names the roots that root is loaded with, when packages can be loaded: the roots that
// have its project file. A script that pins packages is a program of its own, since two scripts
// may pin differently, and the roots that import no package and have no project file are one
// group, named "".
func (s *Scanner) Group(root string) string {
	l := s.l
	if l.cfg.Packages == nil {
		return ""
	}
	real, dir := "", ""
	if l.cfg.FS != nil {
		real, _ = l.canonical(root, "")
		dir = path.Dir(real)
	} else {
		real = realPath(root)
		dir = filepath.Dir(real)
	}
	if p := l.locate(real); p != nil {
		return "package " + p.Dir
	}
	if file := l.cfg.Packages.ProjectFile(dir); file != "" {
		return "project " + file
	}
	if len(s.Pins(root)) > 0 {
		return "script " + real
	}
	return ""
}

func (s *Scanner) pins(queue []target) []Pin {
	var out []Pin
	seen := map[string]bool{}
	for len(queue) > 0 {
		t := queue[0]
		queue = queue[1:]
		if seen[t.key] {
			continue
		}
		seen[t.key] = true
		f := s.scan(t)
		out = append(out, f.pins...)
		queue = append(queue, f.relative...)
	}
	return out
}

func (s *Scanner) scan(t target) *scanned {
	if f, ok := s.files[t.key]; ok {
		return f
	}
	f := &scanned{}
	s.files[t.key] = f
	if s.l.locate(t.key) != nil {
		return f
	}
	src, ok := s.l.read(t.key, t.raw)
	if !ok {
		return f
	}
	for _, ip := range parser.ImportPaths(src) {
		form, err := pkg.ParseImport(ip.Path)
		switch {
		case err != nil:
		case form.Form == pkg.Relative:
			key, display := s.l.canonical(ip.Path, t.raw)
			f.relative = append(f.relative, target{key: key, display: display, raw: s.l.join(ip.Path, t.raw)})
		case form.Form == pkg.Pinned:
			f.pins = append(f.pins, Pin{Req: form.Pin(), File: t.display, Pos: ip.Pos})
		}
	}
	return f
}

// pins lists the pinned imports of the own files of the load's programs. For a session, the
// files that its imports in force name are files of its own, and each package it has loaded is
// a pin as well, since a package that is loaded keeps its version.
func (l *loader) pins() []Pin {
	s := &Scanner{l: l, files: map[string]*scanned{}}
	queue := append([]target(nil), l.roots...)
	for _, imp := range l.cfg.Imports {
		key, display := l.canonical(imp.Path, "")
		queue = append(queue, target{key: key, display: display, raw: imp.Path})
	}
	pins := s.pins(queue)
	for _, p := range l.cfg.Loaded {
		pins = append(pins, Pin{Req: pkg.Requirement{Path: p.Path, Version: p.Version}})
	}
	return pins
}

// samePackage reports whether two modules belong to one package: the program's own files are
// one, and the files of a package in the store are another.
func samePackage(a, b *pkg.Package) bool {
	return a == b || a != nil && b != nil && a.Dir == b.Dir
}

// exists reports whether name is a file, of the host's fs.FS or of the disk.
func (l *loader) exists(name string) bool {
	var info fs.FileInfo
	var err error
	if l.cfg.FS != nil {
		info, err = fs.Stat(l.cfg.FS, strings.TrimPrefix(filepath.ToSlash(name), "/"))
	} else {
		info, err = os.Stat(name)
	}
	return err == nil && !info.IsDir()
}
