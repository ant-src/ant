// Package project applies packages to a program: it finds the program's project file, checks its
// lock or selects for a script, and gives the loader the file that each import of a package
// names (spec/packages.md section 5). It also holds the four commands that write an ant.json or
// a lock (section 6).
package project

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"ant-lang.org/internal/codes"
	"ant-lang.org/internal/loader"
	"ant-lang.org/internal/pkg"
	"ant-lang.org/internal/pkg/store"
)

// Packages finds the packages of programs in a store: it is the loader's Packages. Its methods
// may be called from several goroutines.
type Packages struct {
	Store *store.Store
	sh    *shared
	// files is where projects, locks and ant.vendor are read: the disk, or a host's fs.FS.
	files files
	// fetcher fetches what the store lacks: the store's Fetch. It is nil for a host's fs.FS,
	// which fetches nothing. It is a function and not an interface, so that a host that never
	// fetches links nothing that does: a method that an interface names is kept.
	fetcher func(path, version, want string) (*pkg.Package, error)
}

// shared is what the copies of a Packages share (With, Offline): what was read of each project
// file, which is checked once until Reset, and the ant.json of each package of the store.
type shared struct {
	mu        sync.Mutex
	projects  map[string]*opened
	manifests map[string]*manifest
	// vendors maps the real directory of each ant.vendor that a project opened to its project
	// file, so that a file of one is known when ant.vendor is a link.
	vendors map[string]string
	// isFile caches whether a path beside an ant.vendor is a project file.
	isFile map[string]bool
}

type opened struct {
	project *project
	fault   *loader.Fault
}

type manifest struct {
	m   *pkg.Manifest
	err error
}

// New finds packages in a store.
func New(s *store.Store) *Packages {
	return &Packages{Store: s, sh: &shared{}, files: disk{}, fetcher: s.Fetch}
}

// NewFS finds packages in a host's fs.FS, whose paths are slash paths from its root: a program
// there reads its project file, its lock and its ant.vendor from the file system, and nothing is
// fetched (packages.md section 10).
func NewFS(fs fs.FS) *Packages {
	s := store.New("")
	s.Offline = true
	return &Packages{Store: s, sh: &shared{}, files: fsys{fs}}
}

// With is the same Packages writing its fetches to log.
func (ps *Packages) With(log io.Writer) *Packages {
	s := ps.Store.With(log)
	f := ps.fetcher
	if f != nil {
		f = s.Fetch
	}
	return &Packages{Store: s, sh: ps.sh, files: ps.files, fetcher: f}
}

// Offline is the same Packages that never fetches, as the language server reads: a package the
// store lacks is then a fault whose message names ant check.
func (ps *Packages) Offline() *Packages {
	s := ps.Store.With(nil)
	s.Offline = true
	f := ps.fetcher
	if f != nil {
		f = s.Fetch
	}
	return &Packages{Store: s, sh: ps.sh, files: ps.files, fetcher: f}
}

// Reset forgets what was read of the projects and of the repositories, so that the next program
// reads them again: a REPL does at each input.
func (ps *Packages) Reset() {
	ps.sh.mu.Lock()
	ps.sh.projects, ps.sh.manifests, ps.sh.vendors, ps.sh.isFile = nil, nil, nil, nil
	ps.sh.mu.Unlock()
	ps.Store.Reset()
}

// Latest is the version that path@latest names for ant run: the highest release among the
// repository's tags, or the highest prerelease when there is no release.
func (ps *Packages) Latest(path string) (string, error) {
	versions, err := ps.Store.Versions(path)
	if err != nil {
		return "", err
	}
	v, ok := pkg.Highest(versions, "")
	if !ok {
		return "", fmt.Errorf("%s has no version: none of its tags is v and a version, as v1.2.0", path)
	}
	return v, nil
}

// Tree is the tree of a version that ant run path@version runs, by rules 2 to 4 of the hash of
// a lock line (packages.md section 6): the one tree the store holds, or one that is fetched.
// When the store holds several, the tag was moved: the version is fetched again, and a warning
// names the hashes.
func (ps *Packages) Tree(path, version string) (*pkg.Package, error) {
	t := &trees{ps: ps, ask: true, warn: ps.Store.Log}
	return t.tree(path, version)
}

// Locate reports the package that holds the file at a real path: a tree of a project's
// ant.vendor, or of the store.
func (ps *Packages) Locate(file string) (*pkg.Package, string, bool) {
	if p, rel, _, ok := ps.vendored(file); ok {
		return p, rel, true
	}
	return ps.Store.Locate(file)
}

// ProjectFile is the project file of a program whose root lies in dir, a real path: the ant.json
// there or in the nearest directory above, or "" when there is none. For a directory of a tree
// of a project's ant.vendor, it is that project's file, and not the tree's own ant.json.
func (ps *Packages) ProjectFile(dir string) string {
	if _, _, file, ok := ps.vendored(ps.files.join(dir, "_")); ok {
		return file
	}
	return ps.projectFile(dir)
}

// projectFile is the search for a project file from dir upwards, on the disk or in a host's
// fs.FS.
func (ps *Packages) projectFile(dir string) string {
	if _, onDisk := ps.files.(disk); onDisk {
		return ProjectFile(dir)
	}
	// In a host's fs.FS the search stops at its root, and no directory is one for temporary
	// files.
	for {
		file := ps.files.join(dir, pkg.ManifestName)
		if info, err := ps.files.stat(file); err == nil && info.Mode().IsRegular() {
			return file
		}
		var ok bool
		if dir, ok = ps.files.up(dir); !ok {
			return ""
		}
	}
}

// vendored finds the tree of a project's ant.vendor that holds the file at a real path, the
// innermost one, and the project file beside that ant.vendor (packages.md section 10). It is
// decided from the path, before a project file is looked for, so the tree's own ant.json is not
// taken for one; the disk is read only beside a segment named ant.vendor. An ant.vendor that is
// a link is known once a project that has it was opened.
func (ps *Packages) vendored(file string) (p *pkg.Package, rel, projectFile string, ok bool) {
	sep := ps.files.sep()
	if strings.Contains(file, sep+pkg.VendorName+sep) || strings.HasPrefix(file, pkg.VendorName+sep) {
		elems := strings.Split(file, sep)
		for i := len(elems) - 2; i >= 0; i-- {
			if elems[i] != pkg.VendorName {
				continue
			}
			dir := strings.Join(elems[:i], sep)
			switch {
			case dir == "" && i == 0:
				dir = "." // the root of a host's fs.FS
			case dir == "":
				dir = sep
			case filepath.VolumeName(dir) == dir:
				dir += sep // the root of a drive, C:\, and not the drive's current directory
			}
			if p, rel, ok := ps.files.locate(ps.files.join(dir, pkg.VendorName), file); ok {
				if pf := ps.files.join(dir, pkg.ManifestName); ps.isProjectFile(pf) {
					return p, rel, pf, true
				}
			}
		}
	}
	ps.sh.mu.Lock()
	defer ps.sh.mu.Unlock()
	for root, pf := range ps.sh.vendors {
		if p, rel, ok := ps.files.locate(root, file); ok {
			return p, rel, pf, true
		}
	}
	return nil, "", "", false
}

func (ps *Packages) isProjectFile(file string) bool {
	ps.sh.mu.Lock()
	defer ps.sh.mu.Unlock()
	if is, ok := ps.sh.isFile[file]; ok {
		return is
	}
	info, err := ps.files.stat(file)
	is := err == nil && info.Mode().IsRegular()
	if ps.sh.isFile == nil {
		ps.sh.isFile = map[string]bool{}
	}
	ps.sh.isFile[file] = is
	return is
}

// vendorOf is a project's ant.vendor, beside its project file, or nil when it has none. Its
// real directory is noted, so that Locate knows its files when it is a link.
func (ps *Packages) vendorOf(projectFile string) *vendorDir {
	dir := ps.files.join(ps.files.dir(projectFile), pkg.VendorName)
	info, err := ps.files.stat(dir)
	if err != nil || !info.IsDir() {
		return nil
	}
	v := &vendorDir{dir: dir, files: ps.files}
	if real := ps.files.real(dir); real != dir {
		ps.sh.mu.Lock()
		if ps.sh.vendors == nil {
			ps.sh.vendors = map[string]string{}
		}
		ps.sh.vendors[real] = projectFile
		ps.sh.mu.Unlock()
	}
	return v
}

// ProjectFile is the project file of a program whose root lies in dir, a real path: the ant.json
// there or in the nearest directory above, or "" when there is none. An ant.json directly in the
// system's directory for temporary files is not one, and the search goes on above it: any user
// of a machine can write that file.
func ProjectFile(dir string) string {
	for {
		file := filepath.Join(dir, pkg.ManifestName)
		if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() && !IsTempDir(dir) {
			return file
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// IsTempDir reports whether dir is a directory of the system for temporary files: the one Go's
// os.TempDir gives, which the environment may name, or /tmp or /var/tmp, which every user can
// write where they exist. They are compared as files, since such a directory is reached through
// a link on macOS.
func IsTempDir(dir string) bool {
	info, err := os.Stat(dir)
	if err != nil {
		return false
	}
	for _, tmp := range []string{os.TempDir(), "/tmp", "/var/tmp"} {
		if t, err := os.Stat(tmp); err == nil && os.SameFile(t, info) {
			return true
		}
	}
	return false
}

// manifest reads the ant.json of a package of the store, once.
func (ps *Packages) manifest(p *pkg.Package) (*pkg.Manifest, error) {
	ps.sh.mu.Lock()
	defer ps.sh.mu.Unlock()
	if have, ok := ps.sh.manifests[p.Dir]; ok {
		return have.m, have.err
	}
	m, err := ps.readManifest(p)
	if ps.sh.manifests == nil {
		ps.sh.manifests = map[string]*manifest{}
	}
	ps.sh.manifests[p.Dir] = &manifest{m, err}
	return m, err
}

// fetch fetches a version into the store. With no fetcher, as for a host's fs.FS, the version
// is not in the store and is not fetched.
func (ps *Packages) fetch(path, version, want string) (*pkg.Package, error) {
	if ps.fetcher == nil {
		return nil, store.ErrOffline
	}
	return ps.fetcher(path, version, want)
}

// readManifest reads the ant.json of a package, which is checked whenever it is read, as
// Store.Manifest does, from where the package lies: the store, or an ant.vendor.
func (ps *Packages) readManifest(p *pkg.Package) (*pkg.Manifest, error) {
	data, err := ps.files.readFile(ps.files.join(p.Dir, pkg.ManifestName))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, &store.Refused{Path: p.Path, Version: p.Version, Why: "it has no ant.json"}
		}
		return nil, fmt.Errorf("cannot read the ant.json of %s %s: %s", p.Path, p.Version, reason(err))
	}
	m, err := pkg.ParseManifest(data, pkg.OfDependency)
	if err != nil {
		return nil, &store.Refused{Path: p.Path, Version: p.Version, Why: "its ant.json is malformed: " + err.Error()}
	}
	return m, nil
}

// A project is what the steps of loading found for one program: its project file and its lock,
// or the selection of a script that has no lock.
type project struct {
	// file is the ant.json the program's own files read names through: its project file, or
	// that of the package whose file is its root. A script has none.
	file     string
	manifest *pkg.Manifest
	// root is the package of the store whose file is the program's root, or nil.
	root *pkg.Package
	// lockFile and lock are the lock, when there is one.
	lockFile string
	lock     *pkg.Lock
	// selection is what a program with no lock selected, by path and line.
	selection map[string]*selected
	// pins are the pinned imports of a script's own files.
	pins []loader.Pin
	// about is the file that a fault of a package is about: the lock, the ant.json of a package
	// at the root that has no lock, or "" for the script at the root.
	about string
	// lockCommand is the command that writes the lock: ant lock, with the script for a script,
	// or "" for a package of the store at the root.
	lockCommand string
	// vendor is the project's ant.vendor, which stands in for the store, or nil.
	vendor *vendorDir
}

type selected struct {
	pkg *pkg.Package
	by  string
}

// Open takes the steps of loading for a program (section 5): it finds the project file and
// checks that its lock is in date, or selects for a script that has no lock.
func (ps *Packages) Open(o loader.Opening) (loader.Project, *loader.Fault) {
	var pr *project
	var fault *loader.Fault
	// A session has no root: it reads names as a file of the current directory would, which
	// may be a directory of a package in the store.
	at := o.Root
	if at == "" {
		at = o.Dir
	}
	if _, _, file, ok := ps.vendored(at); at != "" && ok {
		// A file of a project's ant.vendor is read as the project's program reads it: versions
		// through the project's lock. The project is a package of the store when that package
		// was published with an ant.vendor.
		if p, rel, ok := ps.Store.Locate(file); ok && rel == pkg.ManifestName {
			pr, fault = ps.openPackage(p)
		} else {
			pr, fault = ps.openProject(file)
		}
	} else if p, _, ok := ps.Store.Locate(at); at != "" && ok {
		pr, fault = ps.openPackage(p)
	} else if file := ps.projectFile(o.Dir); file != "" {
		pr, fault = ps.openProject(file)
	} else {
		pr, fault = ps.openScript(o)
	}
	if fault != nil {
		return nil, fault
	}
	show := o.Show
	if show == nil {
		show = func(file string) string { return file }
	}
	return &resolver{ps: ps, project: pr, show: show}, nil
}

// openProject reads a project file and the ant.lock beside it, once until Reset: a command that
// loads many programs of one project checks its lock once.
func (ps *Packages) openProject(file string) (*project, *loader.Fault) {
	ps.sh.mu.Lock()
	defer ps.sh.mu.Unlock()
	if have, ok := ps.sh.projects[file]; ok {
		return have.project, have.fault
	}
	ps.sh.mu.Unlock()
	pr, fault := ps.readProject(file)
	if pr != nil {
		pr.vendor = ps.vendorOf(file)
	}
	ps.sh.mu.Lock()
	if have, ok := ps.sh.projects[file]; ok {
		return have.project, have.fault
	}
	if ps.sh.projects == nil {
		ps.sh.projects = map[string]*opened{}
	}
	ps.sh.projects[file] = &opened{pr, fault}
	return pr, fault
}

func (ps *Packages) readProject(file string) (*project, *loader.Fault) {
	data, err := ps.files.readFile(file)
	if err != nil {
		return nil, &loader.Fault{File: file, Msg: "the project file cannot be read: " + reason(err)}
	}
	m, err := pkg.ParseManifest(data, pkg.OfProject)
	if err != nil {
		return nil, &loader.Fault{File: file, Msg: "the project file is malformed: " + err.Error()}
	}
	pr := &project{file: file, manifest: m, lockCommand: "ant lock"}
	reqs := m.Requirements()
	if len(reqs) == 0 {
		// No name is declared, so no import of a package resolves, whatever a lock holds.
		return pr, nil
	}
	lockFile := ps.files.join(ps.files.dir(file), pkg.LockName)
	lock, fault := ps.readLock(lockFile, reqs, pr.lockCommand)
	if fault != nil {
		return nil, fault
	}
	if lock == nil {
		return nil, &loader.Fault{File: file, Msg: fmt.Sprintf(
			"the project has dependencies and no %s beside its %s: run ant lock, which writes it", pkg.LockName, pkg.ManifestName)}
	}
	pr.lockFile, pr.lock, pr.about = lockFile, lock, lockFile
	return pr, nil
}

// readLock reads a lock and checks that it is in date for the requirements, from the two files
// alone. It is nil when there is no such file.
func (ps *Packages) readLock(file string, reqs []pkg.Requirement, command string) (*pkg.Lock, *loader.Fault) {
	data, err := ps.files.readFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, &loader.Fault{File: file, Msg: "the lock cannot be read: " + reason(err)}
	}
	lock, err := pkg.ParseLock(data)
	if err != nil {
		return nil, &loader.Fault{File: file, Msg: "the lock is malformed: " + err.Error()}
	}
	if err := lock.InDate(pkg.Digest(reqs)); err != nil {
		return nil, outOfDate(file, err.Error(), command)
	}
	return lock, nil
}

// outOfDate is the fault of a lock that is out of date. command is the command that writes the
// lock, or "" for the lock of a package in the store, which nothing writes.
func outOfDate(file, why, command string) *loader.Fault {
	if command == "" {
		return &loader.Fault{File: file, Msg: fmt.Sprintf("the lock is out of date: %s; it is the lock the package was published with", why)}
	}
	return &loader.Fault{File: file, Msg: fmt.Sprintf("the lock is out of date: %s; run %s, which selects again", why, command)}
}

// openPackage reads the project of a program whose root is a file of the store, as when an
// editor opens a dependency: its project file is the package's ant.json, both sections, and its
// lock the package's own ant.lock, when the tree holds one. With none it selects, as a script.
func (ps *Packages) openPackage(p *pkg.Package) (*project, *loader.Fault) {
	file := filepath.Join(p.Dir, pkg.ManifestName)
	data, err := pkg.ReadFile(file)
	if err != nil {
		return nil, &loader.Fault{File: file, Msg: "the ant.json of the package cannot be read: " + reason(err)}
	}
	m, err := pkg.ParseManifest(data, pkg.OfRoot)
	if err != nil {
		return nil, &loader.Fault{File: file, Msg: "the ant.json of the package is malformed: " + err.Error()}
	}
	// No command writes a lock in the store, so no message names one. A package published with
	// an ant.vendor reads its packages from there.
	pr := &project{file: file, manifest: m, root: p, about: file, vendor: ps.vendorOf(file)}
	reqs := m.Requirements()
	if len(reqs) == 0 {
		return pr, nil
	}
	lockFile := filepath.Join(p.Dir, pkg.LockName)
	lock, fault := ps.readLock(lockFile, reqs, pr.lockCommand)
	if fault != nil {
		return nil, fault
	}
	if lock != nil {
		pr.lockFile, pr.lock, pr.about = lockFile, lock, lockFile
		return pr, nil
	}
	// As ant run path@version treats the package's own version, a version with several trees in
	// the store is fetched again, with a warning, where the store may fetch.
	if fault := ps.selectFor(pr, reqs, "", !ps.Store.Offline); fault != nil {
		return nil, fault
	}
	return pr, nil
}

// openScript reads the project of a program with no project file: its requirements are the pins
// of its own files, and its lock is the file beside the script, when there is one. With none it
// selects, reading the store and fetching what the store lacks.
func (ps *Packages) openScript(o loader.Opening) (*project, *loader.Fault) {
	pr := &project{lockCommand: "ant lock"}
	if o.Pins != nil {
		pr.pins = o.Pins()
	}
	if o.Name != "" {
		pr.lockCommand = "ant lock " + o.Name
	}
	var reqs []pkg.Requirement
	seen := map[pkg.Requirement]bool{}
	fetched := false // a pin of a repository, which a store holds
	for _, pin := range pr.pins {
		if !seen[pin.Req] {
			seen[pin.Req] = true
			reqs = append(reqs, pin.Req)
			fetched = fetched || !pin.Req.Builtin()
		}
	}
	if _, onDisk := ps.files.(disk); !onDisk {
		// A program that a host gives as files has no store, and reads no lock beside a script:
		// it may pin built-in packages, which the host has, and nothing else (section 12).
		if fetched || len(reqs) == 0 {
			return nil, &loader.Fault{Msg: fmt.Sprintf(
				"packages cannot be loaded here: a program that a host gives as files reads its packages from the %s beside its %s, and it has no %s",
				pkg.VendorName, pkg.ManifestName, pkg.ManifestName)}
		}
		if fault := ps.selectFor(pr, reqs, "", false); fault != nil {
			return nil, fault
		}
		return pr, nil
	}
	if len(reqs) == 0 {
		return pr, nil
	}
	if o.Root != "" {
		lockFile := o.Root + pkg.ScriptLockSuffix
		lock, fault := ps.readLock(lockFile, reqs, pr.lockCommand)
		if fault != nil {
			return nil, fault
		}
		if lock != nil {
			pr.lockFile, pr.lock, pr.about = lockFile, lock, lockFile
			return pr, nil
		}
	}
	if fault := ps.selectFor(pr, reqs, pr.lockCommand, false); fault != nil {
		return nil, fault
	}
	return pr, nil
}

// selectFor selects for a program that has no lock. command is the command that asks the server
// which tree of a version is meant when the store holds several, or "" when there is none.
func (ps *Packages) selectFor(pr *project, reqs []pkg.Requirement, command string, ask bool) *loader.Fault {
	t := &trees{ps: ps, command: command, ask: ask, warn: ps.Store.Log}
	sel, err := pkg.Select(reqs, t)
	if err != nil {
		return &loader.Fault{File: pr.about, Msg: err.Error()}
	}
	pr.selection = map[string]*selected{}
	for _, s := range sel {
		p, err := t.tree(s.Path, s.Version)
		if err != nil {
			return &loader.Fault{File: pr.about, Msg: err.Error()}
		}
		pr.selection[s.Path+" "+s.Line()] = &selected{pkg: p, by: s.By}
	}
	return nil
}

// A resolver resolves the imports of one program through its project.
type resolver struct {
	ps      *Packages
	project *project
	// show gives a file as messages show it.
	show func(file string) string
	// failed holds the packages that could not be had, by path and version, so that each is
	// tried once for a program.
	failed map[string]*loader.Fault
}

func importError(format string, args ...any) error {
	return &loader.ImportError{Code: codes.Import, Msg: fmt.Sprintf(format, args...)}
}

func missing(format string, args ...any) error {
	return &loader.ImportError{Code: codes.MissingModule, Msg: fmt.Sprintf(format, args...)}
}

// Resolve finds the file that an import path names, in three lookups: a name gives a path and a
// line, through the ant.json of the importing file's project or package; the path and the line
// give a version, through the lock or the selection; and the version gives a directory of the
// store, which is fetched when the store lacks it. A built-in package has no directory: it comes
// back with no file (packages.md section 12).
func (r *resolver) Resolve(from *pkg.Package, path string, test bool) (string, *pkg.Package, error) {
	pr := r.project
	imp, err := pkg.ParseImport(path)
	if err != nil {
		return "", nil, importError("%s", err)
	}
	// A file of the package at the root reads names as a file of the program's own does.
	own := from == nil || pr.root != nil && from.Dir == pr.root.Dir
	var req pkg.Requirement
	pinned := false
	switch {
	case imp.Form == pkg.Pinned && from != nil:
		return "", nil, importError(
			"cannot import %q: a file of a package imports a dependency by the name the package's ant.json gives it, and not pinned at a version", path)
	case imp.Form == pkg.Pinned && pr.file != "":
		return "", nil, &loader.ImportError{Code: codes.Import,
			Msg: fmt.Sprintf("cannot import %q: the program has a project file, %s, which is where its versions are written, so a path is not pinned in an import",
				path, r.show(pr.file)),
			Help: fmt.Sprintf("run `ant add %s@%s` and import the package by its name", imp.Path, imp.Version)}
	case imp.Form == pkg.Pinned:
		req, pinned = imp.Pin(), true
		for _, pin := range pr.pins {
			if pin.Req.Path == req.Path && pin.Req.Line() == req.Line() && pin.Req.Version != req.Version {
				return "", nil, importError("cannot import %q: %s is pinned at %s here and at %s%s, and a program has one version of a line: the pins have to agree",
					path, req.Path, req.Version, pin.Req.Version, at(pin))
			}
		}
	case imp.Form == pkg.Named:
		var m *pkg.Manifest
		var where, help string
		switch {
		case own && pr.manifest != nil:
			m, where = pr.manifest, "the project file "+r.show(pr.file)
			if pr.root != nil {
				where = "the ant.json of " + pr.root.Path
			} else {
				help = "`ant add` adds a package to the project file"
			}
		case from != nil:
			if m, err = r.ps.manifest(from); err != nil {
				return "", nil, &loader.Fault{File: pr.about, Msg: err.Error() + r.vendorHint()}
			}
			where = "the ant.json of " + from.Path
		default:
			return "", nil, missing(
				"cannot import %q: the program has no project file, an ant.json in its directory or above, to give the name %s a package", path, imp.Name)
		}
		var dev, ok bool
		if req, ok = m.Dependencies[imp.Name]; !ok {
			req, dev = m.DevDependencies[imp.Name]
		}
		if !ok && !dev {
			if help != "" && pkg.IsBuiltinPath(imp.Name) {
				help = fmt.Sprintf("run `ant add %s`, which adds the built-in package to the project file", imp.Name)
			}
			return "", nil, &loader.ImportError{Code: codes.MissingModule, Help: help,
				Msg: fmt.Sprintf("cannot import %q: %s has no dependency named %s", path, where, imp.Name)}
		}
		if dev && !test {
			return "", nil, importError("cannot import %q: %s is a dev dependency, which only a test file imports", path, imp.Name)
		}
	default:
		return "", nil, importError("cannot import %q: it names no package", path)
	}

	p, err := r.version(req, pinned, path)
	if err != nil {
		return "", nil, err
	}
	if p.Builtin() {
		// One module, which the host that runs the program has: the loader binds it.
		if imp.File != "" {
			return "", nil, importError("cannot import %q: %s@%s is a built-in package, which is one module: no file follows its name", path, p.Path, p.Version)
		}
		return "", p, nil
	}
	m, err := r.ps.manifest(p)
	if err != nil {
		return "", nil, &loader.Fault{File: pr.about, Msg: err.Error() + r.vendorHint()}
	}
	file := imp.File
	if file == "" {
		if m.Main == "" {
			return "", nil, missing("cannot import %q: %s %s has no main file, so an import names a file of it, as %q",
				path, p.Path, p.Version, path+"/file.ant")
		}
		file = m.Main
	}
	// A file is a path from the package root that stays under it on every system.
	full := r.ps.files.join(p.Dir, file)
	if info, err := r.ps.files.lstat(full); err != nil || !info.Mode().IsRegular() || !filepath.IsLocal(filepath.FromSlash(file)) {
		return "", nil, missing("cannot import %q: %s %s holds no file %s%s", path, p.Path, p.Version, file, r.vendorHint())
	}
	return full, p, nil
}

// vendorHint ends a message about a tree that could not be read when the tree is in the
// project's ant.vendor, which a person may have changed.
func (r *resolver) vendorHint() string {
	if r.project.vendor == nil {
		return ""
	}
	return "; when its tree in ant.vendor was changed, run ant vendor, which writes it again"
}

// at says where another pin was written.
func at(pin loader.Pin) string {
	if pin.File == "" {
		return " in an input before"
	}
	return fmt.Sprintf(" in %s:%d", pin.File, pin.Pos.Line)
}

// version finds the tree of the version that a requirement gets: that of its lock line, or the
// one that was selected.
func (r *resolver) version(req pkg.Requirement, pinned bool, path string) (*pkg.Package, error) {
	pr := r.project
	if pr.lock != nil {
		line, ok := pr.lock.Find(req.Path, req.Line())
		switch {
		case !ok:
			return nil, outOfDate(pr.lockFile, fmt.Sprintf("it has no line for %s in line %s", req.Path, req.Line()), pr.lockCommand)
		case pinned && line.Version != req.Version:
			return nil, outOfDate(pr.lockFile, fmt.Sprintf("it has %s %s, and an import pins %s", req.Path, line.Version, req.Version), pr.lockCommand)
		case line.Builtin() != req.Builtin():
			return nil, outOfDate(pr.lockFile, fmt.Sprintf("its line for %s %s does not fit the %s that is required", req.Path, line.Version, req.Version), pr.lockCommand)
		case pkg.Compare(line.Version, req.Version) < 0:
			return nil, outOfDate(pr.lockFile, fmt.Sprintf("it has %s %s, below the %s that is required", req.Path, line.Version, req.Version), pr.lockCommand)
		}
		if line.Builtin() {
			// never fetched, and in no store and no ant.vendor
			return pkg.NewBuiltin(line.Path, line.Version), nil
		}
		s := r.ps.Store
		if fault, ok := r.failed[line.Path+"@"+line.Version]; ok {
			return nil, fault
		}
		if pr.vendor != nil {
			// ant.vendor stands in for the store: nothing is fetched, and the store is not read.
			if !pr.vendor.has(line.Path, line.Version, line.Hash) {
				return nil, &loader.Fault{File: pr.about, Msg: fmt.Sprintf(
					"%s %s is not in %s, which stands in for the store of packages here: run ant vendor, which copies it there",
					line.Path, line.Version, r.show(pr.vendor.dir))}
			}
			return pr.vendor.open(line.Path, line.Version, line.Hash), nil
		}
		if r.ps.fetcher == nil {
			// A host's fs.FS has no store: a project there reads its packages from ant.vendor.
			return nil, &loader.Fault{File: pr.about, Msg: fmt.Sprintf(
				"%s %s cannot be loaded here: a program that a host gives as files reads its packages from the %s beside its %s, and there is none: run ant vendor, which writes it",
				line.Path, line.Version, pkg.VendorName, pkg.ManifestName)}
		}
		if !s.Has(line.Path, line.Version, line.Hash) {
			if _, err := r.ps.fetch(line.Path, line.Version, line.Hash); err != nil {
				fault := &loader.Fault{File: pr.about, Msg: fetchError(err, line.Path, line.Version)}
				if r.failed == nil {
					r.failed = map[string]*loader.Fault{}
				}
				r.failed[line.Path+"@"+line.Version] = fault
				return nil, fault
			}
		}
		return s.Open(line.Path, line.Version, line.Hash), nil
	}
	sel, ok := pr.selection[req.Path+" "+req.Line()]
	if !ok {
		return nil, &loader.Fault{File: pr.about, Msg: fmt.Sprintf("%s was not selected in line %s", req.Path, req.Line())}
	}
	if pinned && sel.pkg.Version != req.Version {
		// A pin is exact: the script runs the version it writes.
		by := sel.by
		if by == "" {
			by = "another import of the program"
		}
		return nil, &loader.ImportError{Code: codes.Import,
			Msg: fmt.Sprintf("cannot import %q: %s requires %s %s: write @%s", path, by, req.Path, sel.pkg.Version, sel.pkg.Version)}
	}
	return sel.pkg, nil
}

// fetchError is the message for a version that could not be had.
func fetchError(err error, path, version string) string {
	if errors.Is(err, store.ErrOffline) {
		return fmt.Sprintf("%s %s is not in the store of packages, and nothing is fetched here: run ant check, which fetches it", path, version)
	}
	return err.Error()
}

// reason is an error of the file system without the path, which the message has already.
func reason(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// trees gives selection the tree of each version it reads: one that the store holds, or one
// that is fetched (section 6, the hash of a lock line).
type trees struct {
	ps *Packages
	// known is the hash of each version that a lock names, by path@version: such a version
	// keeps its hash, and the store has to hold that tree or the fetch has to bring it.
	known map[string]string
	// ask is set by the commands that write a lock: when the store holds several trees of a
	// version, its tag has moved, and they fetch it again and warn. A program that loads does
	// not load then, and its message names command, which asks the server.
	ask     bool
	command string
	warn    io.Writer
	got     map[pkg.Requirement]*pkg.Package
	// mismatched holds the versions whose fetch brought another tree than the lock names.
	mismatched map[pkg.Requirement]*store.Mismatch
	// vendor is the project's ant.vendor, or nil: a tree that the lock names and the store lacks
	// is read from there before it is fetched.
	vendor *vendorDir
}

// tree is the tree of a version. For a version that a lock names and whose fetch brought another
// tree, it is a *store.Mismatch, each time it is asked. A built-in package has no tree, and is
// neither read nor fetched.
func (t *trees) tree(path, version string) (*pkg.Package, error) {
	req := pkg.Requirement{Path: path, Version: version}
	if p, ok := t.got[req]; ok {
		return p, nil
	}
	if mismatch, ok := t.mismatched[req]; ok {
		return nil, mismatch
	}
	if req.Builtin() {
		return pkg.NewBuiltin(path, version), nil
	}
	s := t.ps.Store
	var p *pkg.Package
	var err error
	if hash, ok := t.known[req.String()]; ok {
		switch {
		case s.Has(path, version, hash):
			p = s.Open(path, version, hash)
		case t.vendor != nil && t.vendor.has(path, version, hash):
			p = t.vendor.open(path, version, hash)
		default:
			p, err = t.ps.fetch(path, version, hash)
		}
	} else {
		switch hashes := s.Trees(path, version); {
		case len(hashes) == 1:
			p = s.Open(path, version, hashes[0])
		case len(hashes) == 0:
			p, err = t.ps.fetch(path, version, "")
		case !t.ask:
			msg := fmt.Sprintf("the store of packages holds %d trees of %s %s, since its tag was moved", len(hashes), path, version)
			if t.command != "" {
				msg += fmt.Sprintf(": run %s, which asks the server and writes a lock that says which is meant", t.command)
			}
			return nil, errors.New(msg)
		default:
			if p, err = t.ps.fetch(path, version, ""); err == nil && t.warn != nil {
				fmt.Fprintf(t.warn, "ant: warning: the tag of %s %s was moved: the store holds the trees %s, and the server now serves %s\n",
					path, version, strings.Join(hashes, " and "), p.Hash)
			}
		}
	}
	var mismatch *store.Mismatch
	if errors.As(err, &mismatch) {
		if t.mismatched == nil {
			t.mismatched = map[pkg.Requirement]*store.Mismatch{}
		}
		t.mismatched[req] = mismatch
		return nil, mismatch
	}
	if err != nil {
		return nil, errors.New(fetchError(err, path, version))
	}
	if t.got == nil {
		t.got = map[pkg.Requirement]*pkg.Package{}
	}
	t.got[req] = p
	return p, nil
}

// Requirements is the dependencies of a version's ant.json, as selection reads them.
func (t *trees) Requirements(path, version string) ([]pkg.Requirement, error) {
	p, err := t.tree(path, version)
	var mismatch *store.Mismatch
	if errors.As(err, &mismatch) {
		// The hash of a lock line binds a version that is selected. This one may not be, and then
		// its ant.json is read from the tree that came. When it is selected after all, its tree is
		// asked for again, and the mismatch is the error.
		return mismatch.Manifest.Requirements(), nil
	}
	if err != nil {
		return nil, err
	}
	m, err := t.ps.manifest(p)
	if err != nil {
		return nil, err
	}
	return m.Requirements(), nil
}
