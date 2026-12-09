package project

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"ant-lang.org/internal/loader"
	"ant-lang.org/internal/pkg"
)

// A Command runs the four commands that write an ant.json or a lock: ant add, ant remove,
// ant update and ant lock (spec/packages.md section 6). Each changes all or nothing: the files
// are written only after everything was selected and fetched.
type Command struct {
	Packages *Packages
	// Builtins lists the built-in packages of this ant, each a path and a version, which ant
	// add writes (packages.md section 12).
	Builtins []pkg.Requirement
	// Dir is the current directory, whose project file the command works on.
	Dir string
	// Stdout takes what changed in the lock, and Stderr a warning.
	Stdout, Stderr io.Writer
}

// A UsageError is wrong usage of a command, which is status 2: a missing argument, or one that
// is not a name, a path or a version in form. Any other failure is status 1.
type UsageError struct{ Msg string }

func (e *UsageError) Error() string { return e.Msg }

func usage(format string, args ...any) error {
	return &UsageError{Msg: fmt.Sprintf(format, args...)}
}

// dir is the current directory as a real path, from which the project file is looked for.
func (c *Command) dir() (string, error) {
	dir := c.Dir
	if dir == "" {
		dir = "."
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real, nil
	}
	return abs, nil
}

// show gives a file as the messages of a command name it: by its path from the current
// directory, as the commands that load a program show a file.
func (c *Command) show(file string) string {
	dir, err := c.dir()
	if err != nil {
		return file
	}
	if rel, err := filepath.Rel(dir, file); err == nil {
		return rel
	}
	return file
}

// errInStore is the error of a command that is run in the store of packages, where a tree holds
// what its name says: the ant.json there is the one its package was published with.
var errInStore = errors.New("the current directory is in the store of packages, where nothing is changed: a package is changed in its own repository")

// errInVendor is the error of a command that is run in a tree of a project's ant.vendor, which
// holds what its package was published with, as a tree of the store does.
var errInVendor = errors.New("the current directory is in a tree of ant.vendor, where nothing is changed: a package is changed in its own repository")

// inVendor reports whether a real path is a tree of a project's ant.vendor, or lies in one.
func (c *Command) inVendor(path string) bool {
	_, _, _, ok := c.Packages.vendored(filepath.Join(path, "_"))
	return ok
}

// project reads the project file of the current directory. It is "" and an empty manifest when
// there is none.
func (c *Command) project() (file string, m *pkg.Manifest, err error) {
	dir, err := c.dir()
	if err != nil {
		return "", nil, err
	}
	if c.Packages.Store.Holds(dir) {
		return "", nil, errInStore
	}
	if c.inVendor(dir) {
		return "", nil, errInVendor
	}
	file = ProjectFile(dir)
	if file == "" {
		return "", &pkg.Manifest{}, nil
	}
	data, err := pkg.ReadFile(file)
	if err != nil {
		return "", nil, fmt.Errorf("%s: the project file cannot be read: %s", c.show(file), reason(err))
	}
	m, err = pkg.ParseManifest(data, pkg.OfProject)
	if err != nil {
		return "", nil, fmt.Errorf("%s: the project file is malformed: %s", c.show(file), err)
	}
	return file, m, nil
}

var errNoProject = errors.New("there is no project file: no ant.json in this directory or above; ant add makes one")

// Add adds or changes dependencies of the project file, each written [name:]path[@version],
// selects, fetches, and writes the lock. It makes the ant.json in the current directory when
// there is none.
func (c *Command) Add(args []string, dev bool) error {
	if len(args) == 0 {
		return usage("ant add takes a package, as github.com/ant-src/yaml: [name:]path[@version]")
	}
	type entry struct{ name, path, version string }
	var entries []entry
	for _, arg := range args {
		var e entry
		rest := arg
		if name, after, ok := strings.Cut(arg, ":"); ok {
			if err := pkg.CheckDependencyName(name); err != nil {
				return usage("%s: %s", arg, err)
			}
			e.name, rest = name, after
		}
		path, version, pinned := strings.Cut(rest, "@")
		if err := pkg.CheckPackage(path); err != nil {
			return usage("%s: %s", arg, err)
		}
		if pinned {
			if err := pkg.CheckVersionOf(path, version); err != nil {
				return usage("%s: %s", arg, err)
			}
		}
		if pkg.IsBuiltinPath(e.name) && e.name != path {
			return usage("%s: the name %s stands only for the built-in package of that path, and not for %s", arg, e.name, path)
		}
		e.path, e.version = path, version
		entries = append(entries, e)
	}
	file, m, err := c.project()
	if err != nil {
		return err
	}
	if file == "" {
		dir, _ := c.dir()
		if IsTempDir(dir) {
			return fmt.Errorf("%s is the directory for temporary files, where an ant.json is not a project file: ant add makes none there; work in a directory below it", dir)
		}
		file = filepath.Join(dir, pkg.ManifestName)
	}
	s := c.Packages.Store
	for _, e := range entries {
		name, err := entryFor(m, e.name, e.path, e.version)
		if err != nil {
			return err
		}
		if pkg.IsBuiltinPath(e.path) || pkg.IsMajor(e.version) {
			version, err := c.builtin(m, name, e.path, e.version)
			if err != nil {
				return err
			}
			if err := setEntry(m, name, pkg.Requirement{Path: e.path, Version: version}, dev); err != nil {
				return err
			}
			continue
		}
		versions, err := s.Versions(e.path)
		if err != nil {
			return err
		}
		version := e.version
		if version != "" {
			// A version that is written has to be a tag.
			if !contains(versions, version) {
				return fmt.Errorf("%s has no version %s: its repository has no tag v%s", e.path, version, version)
			}
		} else {
			// An entry that has this path already stays in its line, as ant update keeps it;
			// any other gets the highest release among the tags.
			was, _ := m.Lookup(name)
			has := m.Has(name) && was.Path == e.path
			line := ""
			if has {
				line = was.Line()
			}
			highest, ok := pkg.Highest(versions, line)
			switch {
			case has && (!ok || pkg.Compare(highest, was.Version) < 0):
				version = was.Version
			case !ok:
				return fmt.Errorf("%s has no version: its repository has no tag that names one, as v1.0.0", e.path)
			default:
				version = highest
			}
		}
		if err := setEntry(m, name, pkg.Requirement{Path: e.path, Version: version}, dev); err != nil {
			return err
		}
	}
	return c.writeProject(file, m)
}

// setEntry writes the entry of a name in one of the two sections of a project file.
func setEntry(m *pkg.Manifest, name string, req pkg.Requirement, dev bool) error {
	for _, other := range m.Names() {
		if have, _ := m.Lookup(other); other != name && have.Path == req.Path && have.Line() == req.Line() {
			return fmt.Errorf("%s already names %s in line %s, and a package has one name for each line: to rename the entry, remove it and add it again",
				other, req.Path, have.Line())
		}
	}
	delete(m.Dependencies, name)
	delete(m.DevDependencies, name)
	if dev {
		if m.DevDependencies == nil {
			m.DevDependencies = map[string]pkg.Requirement{}
		}
		m.DevDependencies[name] = req
	} else {
		if m.Dependencies == nil {
			m.Dependencies = map[string]pkg.Requirement{}
		}
		m.Dependencies[name] = req
	}
	return nil
}

// builtin is the version that ant add writes for a built-in package (packages.md section 12):
// the one that is written, which this ant has to have, or the one the entry has already, or
// the highest that this ant has. Only a package of ant itself is added, since a host's own is
// in no ant command.
func (c *Command) builtin(m *pkg.Manifest, name, path, version string) (string, error) {
	var have []string
	for _, b := range c.Builtins {
		if b.Path == path {
			have = append(have, b.Version)
		}
	}
	sort.Slice(have, func(i, j int) bool { return pkg.Compare(have[i], have[j]) < 0 })
	has := ""
	if len(have) > 0 {
		list := make([]string, len(have))
		for i, v := range have {
			list[i] = path + "@" + v
		}
		has = "; it has " + strings.Join(list, " and ")
	}
	switch {
	case !pkg.IsBuiltinPath(path):
		return "", fmt.Errorf("%s@%s is a built-in package of another host, which this ant does not have: a version of a repository is three numbers, as %s@1.2.0", path, version, path)
	case len(have) == 0:
		return "", fmt.Errorf("this ant has no built-in package %s", path)
	case version != "" && !contains(have, version):
		return "", fmt.Errorf("this ant has no built-in package %s@%s%s", path, version, has)
	case version != "":
		return version, nil
	}
	if was, _ := m.Lookup(name); m.Has(name) && was.Path == path {
		return was.Version, nil // an entry keeps its version, which is its line
	}
	return have[len(have)-1], nil
}

// entryFor finds the name of the entry that ant add changes or adds for a path.
func entryFor(m *pkg.Manifest, name, path, version string) (string, error) {
	if name != "" {
		return name, nil
	}
	// the entries that have the path, and the one in the version's line
	var with []string
	inLine := ""
	for _, n := range m.Names() {
		req, _ := m.Lookup(n)
		if req.Path != path {
			continue
		}
		with = append(with, n)
		if version != "" && req.Line() == pkg.LineOf(version) {
			inLine = n
		}
	}
	switch {
	case inLine != "":
		return inLine, nil
	case len(with) == 1:
		return with[0], nil
	case len(with) > 1:
		return "", fmt.Errorf("%s is in the project file as %s: say which is meant, as %s:%s", path, strings.Join(with, " and "), with[0], path)
	}
	if pkg.IsBuiltinPath(path) {
		// A built-in package of ant is named by its path (packages.md section 12).
		if req, _ := m.Lookup(path); m.Has(path) {
			return "", fmt.Errorf("the name %s is taken by %s: give the dependency another, as name:%s", path, req, path)
		}
		return path, nil
	}
	name = path[strings.LastIndex(path, "/")+1:]
	if err := pkg.CheckName(name); err != nil || name == "ant" {
		return "", fmt.Errorf("the last segment of %s is not a name: give the dependency one, as name:%s", path, path)
	}
	if req, _ := m.Lookup(name); m.Has(name) {
		return "", fmt.Errorf("the name %s is taken by %s: give the dependency another, as name:%s", name, req.Path, path)
	}
	return name, nil
}

// Remove removes the entries of the project file with those names and writes the lock.
func (c *Command) Remove(names []string) error {
	if len(names) == 0 {
		return usage("ant remove takes the name of a dependency")
	}
	for _, name := range names {
		if err := pkg.CheckDependencyName(name); err != nil {
			return usage("%s", err)
		}
	}
	file, m, err := c.project()
	if err != nil {
		return err
	}
	if file == "" {
		return errNoProject
	}
	for _, name := range names {
		if !m.Has(name) {
			return fmt.Errorf("%s is not a dependency: %s has none of that name", name, c.show(file))
		}
		delete(m.Dependencies, name)
		delete(m.DevDependencies, name)
	}
	return c.writeProject(file, m)
}

// Update raises the dependencies of the project file with those names, or every one, to the
// highest release of its line, and writes the lock. It never lowers a version and never changes
// a line.
func (c *Command) Update(names []string) error {
	for _, name := range names {
		if err := pkg.CheckDependencyName(name); err != nil {
			return usage("%s", err)
		}
	}
	file, m, err := c.project()
	if err != nil {
		return err
	}
	if file == "" {
		return errNoProject
	}
	if len(names) == 0 {
		names = m.Names()
	}
	for _, name := range names {
		if !m.Has(name) {
			return fmt.Errorf("%s is not a dependency: %s has none of that name", name, c.show(file))
		}
		req, dev := m.Lookup(name)
		if req.Builtin() {
			continue // its version is its line, and no server is asked about it
		}
		versions, err := c.Packages.Store.Versions(req.Path)
		if err != nil {
			return err
		}
		if highest, ok := pkg.Highest(versions, req.Line()); ok && pkg.Compare(highest, req.Version) > 0 {
			req.Version = highest
			if dev {
				m.DevDependencies[name] = req
			} else {
				m.Dependencies[name] = req
			}
		}
	}
	return c.writeProject(file, m)
}

// Lock selects again and writes ant.lock beside the project file. When nothing is required it
// writes no file and removes one that exists.
func (c *Command) Lock() error {
	file, m, err := c.project()
	if err != nil {
		return err
	}
	if file == "" {
		return errNoProject
	}
	lockFile := filepath.Join(filepath.Dir(file), pkg.LockName)
	vendor := c.Packages.vendorOf(file)
	lines, old, _, err := c.settle(m.Requirements(), lockFile, vendor)
	if err != nil {
		return err
	}
	if err := c.write(nil, "", lockFile, m.Requirements(), lines, old); err != nil {
		return err
	}
	c.vendorLacks(vendor, lines)
	return nil
}

// LockScript selects again for a script and writes its lock beside the script's real path, or
// removes it when the script pins nothing.
func (c *Command) LockScript(script string) error {
	if script == "" {
		return errors.New(`"" is not a file`)
	}
	if !filepath.IsAbs(script) && c.Dir != "" {
		script = filepath.Join(c.Dir, script)
	}
	abs, err := filepath.Abs(script)
	if err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return fmt.Errorf("%s cannot be read: %s", script, reason(err))
	}
	if info, err := os.Stat(real); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a file", script)
	}
	if c.Packages.Store.Holds(real) {
		return fmt.Errorf("%s is in the store of packages, where nothing is changed: a package is changed in its own repository", script)
	}
	if c.inVendor(real) {
		return fmt.Errorf("%s is in a tree of ant.vendor, where nothing is changed: a package is changed in its own repository", script)
	}
	if file := ProjectFile(filepath.Dir(real)); file != "" {
		return fmt.Errorf("%s has a project file, %s, so it is not a script of its own: run ant lock, which writes the lock of the project", script, c.show(file))
	}
	pins := loader.NewScanner(loader.Config{Packages: c.Packages}).Pins(script)
	// A pin is exact, so two pins of one line have to agree.
	first := map[string]loader.Pin{}
	var reqs []pkg.Requirement
	for _, pin := range pins {
		k := pin.Req.Path + " " + pin.Req.Line()
		have, ok := first[k]
		switch {
		case !ok:
			first[k] = pin
			reqs = append(reqs, pin.Req)
		case have.Req.Version != pin.Req.Version:
			return fmt.Errorf("%s:%d: %s is pinned at %s here and at %s in %s:%d, and a program has one version of a line: the pins have to agree",
				pin.File, pin.Pos.Line, pin.Req.Path, pin.Req.Version, have.Req.Version, have.File, have.Pos.Line)
		}
	}
	lockFile := real + pkg.ScriptLockSuffix
	lines, old, sel, err := c.settle(reqs, lockFile, nil)
	if err != nil {
		return err
	}
	for _, s := range sel {
		if pin, ok := first[s.Path+" "+s.Line()]; ok && pin.Req.Version != s.Version {
			return fmt.Errorf("%s:%d: %s requires %s %s: write @%s", pin.File, pin.Pos.Line, s.By, s.Path, s.Version, s.Version)
		}
	}
	return c.write(nil, "", lockFile, reqs, lines, old)
}

// writeProject selects for a changed project file and writes it and its lock.
func (c *Command) writeProject(file string, m *pkg.Manifest) error {
	// What is written has to read back: a name appears once, and a path once for each line.
	if _, err := pkg.ParseManifest(m.Format(), pkg.OfProject); err != nil {
		return fmt.Errorf("%s: %s", c.show(file), err)
	}
	lockFile := filepath.Join(filepath.Dir(file), pkg.LockName)
	vendor := c.Packages.vendorOf(file)
	lines, old, _, err := c.settle(m.Requirements(), lockFile, vendor)
	if err != nil {
		return err
	}
	if err := c.write(m, file, lockFile, m.Requirements(), lines, old); err != nil {
		return err
	}
	c.vendorLacks(vendor, lines)
	return nil
}

// vendorLacks says on standard error which trees of the new lock the project's ant.vendor
// lacks, one line for each: ant vendor copies them there.
func (c *Command) vendorLacks(vendor *vendorDir, lines []pkg.Locked) {
	if vendor == nil || c.Stderr == nil {
		return
	}
	for _, l := range lines {
		if !l.Builtin() && !vendor.has(l.Path, l.Version, l.Hash) {
			fmt.Fprintf(c.Stderr, "ant: %s lacks %s %s: run ant vendor\n", pkg.VendorName, l.Path, l.Version)
		}
	}
}

// settle selects for the requirements and finds the lines of the new lock, each with its hash.
// It reads the lock that is there for the hashes of its lines alone, since a version that a
// lock names keeps its hash, so a lock that holds the lines of both sides of a merge will do.
func (c *Command) settle(reqs []pkg.Requirement, lockFile string, vendor *vendorDir) (lines []pkg.Locked, old *pkg.Lock, sel []pkg.Selected, err error) {
	old = &pkg.Lock{}
	data, err := pkg.ReadFile(lockFile)
	switch {
	case err == nil:
		if old, err = pkg.ParseLock(data); err != nil {
			return nil, nil, nil, fmt.Errorf("%s: the lock is malformed: %s", c.show(lockFile), err)
		}
	case !errors.Is(err, os.ErrNotExist):
		return nil, nil, nil, fmt.Errorf("%s: the lock cannot be read: %s", c.show(lockFile), reason(err))
	}
	known, err := old.Hashes()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%s: the lock is malformed: %s", c.show(lockFile), err)
	}
	t := &trees{ps: c.Packages, known: known, ask: true, warn: c.Stderr, vendor: vendor}
	if sel, err = pkg.Select(reqs, t); err != nil {
		return nil, nil, nil, err
	}
	for _, s := range sel {
		p, err := t.tree(s.Path, s.Version)
		if err != nil {
			return nil, nil, nil, err
		}
		lines = append(lines, pkg.Locked{Path: s.Path, Version: s.Version, Hash: p.Hash})
	}
	return lines, old, sel, nil
}

// rename moves a file into its place. A test puts a failure in its place.
var rename = os.Rename

// write writes the project file, when m is one, and the lock, and prints what changed in the
// lock. The two are written beside their places first and then moved there, and when the second
// cannot be, the first gets back what it held: a failure leaves both as they were.
func (c *Command) write(m *pkg.Manifest, file, lockFile string, reqs []pkg.Requirement, lines []pkg.Locked, old *pkg.Lock) error {
	type pending struct {
		tmp, file string
		was       []byte // what the file held, when it was there
		there     bool
		mode      os.FileMode
	}
	var moves []pending
	drop := func() {
		for _, mv := range moves {
			os.Remove(mv.tmp)
		}
	}
	stage := func(file string, data []byte) error {
		// A link is followed, so that the file it names is the one that changes, and a file that
		// is there keeps its mode.
		if real, err := filepath.EvalSymlinks(file); err == nil {
			file = real
		}
		mv := pending{file: file, mode: 0o644}
		if info, err := os.Stat(file); err == nil {
			mv.mode = info.Mode().Perm()
			if mv.was, err = os.ReadFile(file); err != nil {
				return err
			}
			mv.there = true
		}
		tmp, err := os.CreateTemp(filepath.Dir(file), "."+filepath.Base(file)+".*")
		if err != nil {
			return err
		}
		mv.tmp = tmp.Name()
		moves = append(moves, mv)
		if _, err := tmp.Write(data); err != nil {
			tmp.Close()
			return err
		}
		if err := tmp.Chmod(mv.mode); err != nil {
			tmp.Close()
			return err
		}
		return tmp.Close()
	}
	if m != nil {
		if err := stage(file, m.Format()); err != nil {
			drop()
			return fmt.Errorf("cannot write %s: %s", c.show(file), reason(err))
		}
	}
	if len(reqs) > 0 {
		if err := stage(lockFile, pkg.FormatLock(pkg.Digest(reqs), lines)); err != nil {
			drop()
			return fmt.Errorf("cannot write %s: %s", c.show(lockFile), reason(err))
		}
	}
	// undo gives the files that were moved into place what they held before.
	undo := func(done []pending) {
		for _, mv := range done {
			if mv.there {
				os.WriteFile(mv.file, mv.was, mv.mode)
			} else {
				os.Remove(mv.file)
			}
		}
	}
	for i, mv := range moves {
		if err := rename(mv.tmp, mv.file); err != nil {
			undo(moves[:i])
			moves = moves[i:]
			drop()
			return fmt.Errorf("cannot write %s: %s", c.show(mv.file), reason(err))
		}
	}
	if len(reqs) == 0 {
		// Nothing is required: no lock is written, and one that exists is removed.
		if err := os.Remove(lockFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			undo(moves)
			return fmt.Errorf("cannot remove %s: %s", c.show(lockFile), reason(err))
		}
	}
	c.changes(old.Lines, lines)
	return nil
}

// changes prints what changed in the lock: + path version for a line added and - path version
// for a line removed, in the order of the lock, by path and then version.
func (c *Command) changes(old, new []pkg.Locked) {
	if c.Stdout == nil {
		return
	}
	type change struct {
		path, version string
		sign          byte
	}
	in := func(lines []pkg.Locked, l pkg.Locked) bool {
		for _, x := range lines {
			if x.Path == l.Path && x.Version == l.Version {
				return true
			}
		}
		return false
	}
	var out []change
	seen := map[string]bool{}
	note := func(l pkg.Locked, sign byte) {
		if k := l.Path + "@" + l.Version; !seen[k] {
			seen[k] = true
			out = append(out, change{l.Path, l.Version, sign})
		}
	}
	for _, l := range old {
		if !in(new, l) {
			note(l, '-')
		}
	}
	for _, l := range new {
		if !in(old, l) {
			note(l, '+')
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].path != out[j].path {
			return out[i].path < out[j].path
		}
		return pkg.Compare(out[i].version, out[j].version) < 0
	})
	for _, ch := range out {
		fmt.Fprintf(c.Stdout, "%c %s %s\n", ch.sign, ch.path, ch.version)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
