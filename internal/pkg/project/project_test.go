package project_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"ant-lang.org/internal/loader"
	"ant-lang.org/internal/pkg"
	"ant-lang.org/internal/pkg/pkgtest"
	"ant-lang.org/internal/pkg/project"
	"ant-lang.org/internal/pkg/store"
	"ant-lang.org/parser"
)

// world is a directory of repositories, a store, and a project directory.
type world struct {
	t     *testing.T
	repos *pkgtest.Repos
	store *store.Store
	ps    *project.Packages
	dir   string
	log   bytes.Buffer // what the fetches said
}

func newWorld(t *testing.T) *world {
	t.Helper()
	repos := pkgtest.New(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, repos: repos, dir: filepath.Join(base, "project")}
	if err := os.MkdirAll(w.dir, 0o777); err != nil {
		t.Fatal(err)
	}
	w.store = store.New(filepath.Join(base, "store"))
	w.store.Env = repos.Env
	w.store.Log = &w.log
	w.ps = project.New(w.store)
	return w
}

// emptyStore gives the world a new store with nothing in it.
func (w *world) emptyStore() {
	w.t.Helper()
	s := store.New(filepath.Join(w.t.TempDir(), "store"))
	s.Env = w.repos.Env
	s.Log = &w.log
	w.store, w.ps = s, project.New(s)
}

func (w *world) write(name, text string) string {
	w.t.Helper()
	file := filepath.Join(w.dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0o777); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o666); err != nil {
		w.t.Fatal(err)
	}
	return file
}

func (w *world) read(name string) string {
	w.t.Helper()
	data, err := os.ReadFile(filepath.Join(w.dir, filepath.FromSlash(name)))
	if err != nil {
		w.t.Fatal(err)
	}
	return string(data)
}

func (w *world) exists(name string) bool {
	_, err := os.Stat(filepath.Join(w.dir, filepath.FromSlash(name)))
	return err == nil
}

// run runs one of the four commands in the project directory and returns what it printed.
func (w *world) run(do func(c *project.Command) error) (stdout, stderr string, err error) {
	w.t.Helper()
	var out, errOut bytes.Buffer
	w.ps.Reset()
	err = do(&project.Command{Packages: w.ps, Dir: w.dir, Stdout: &out, Stderr: &errOut})
	return out.String(), errOut.String(), err
}

// must runs a command that has to succeed and returns what it printed.
func (w *world) must(do func(c *project.Command) error) string {
	w.t.Helper()
	out, _, err := w.run(do)
	if err != nil {
		w.t.Fatalf("command: %v", err)
	}
	return out
}

func add(args ...string) func(c *project.Command) error {
	return func(c *project.Command) error { return c.Add(args, false) }
}

func (w *world) load(name string) (*loader.Program, []loader.Diagnostic) {
	w.t.Helper()
	w.ps.Reset()
	return loader.Load(filepath.Join(w.dir, filepath.FromSlash(name)), loader.Config{Mode: parser.Program, Packages: w.ps})
}

// loads loads a program that has to load and returns its modules by the name a trace gives
// them, or by their file name for a file of the program's own.
func (w *world) loads(name string) map[string]*loader.Module {
	w.t.Helper()
	prog, diags := w.load(name)
	if len(diags) > 0 {
		w.t.Fatalf("load %s: %v", name, diags)
	}
	out := map[string]*loader.Module{}
	for _, m := range prog.Modules {
		if m.Name != "" {
			out[m.Name] = m
		} else {
			out[filepath.Base(m.Path)] = m
		}
	}
	return out
}

// fails loads a program that must not load and checks that it reports one diagnostic, with
// that code and a message that holds each text. It returns the diagnostic.
func (w *world) fails(name, code string, texts ...string) loader.Diagnostic {
	w.t.Helper()
	prog, diags := w.load(name)
	if prog != nil || len(diags) != 1 {
		w.t.Fatalf("load %s: program %v, diagnostics %v; want one diagnostic", name, prog != nil, diags)
	}
	d := diags[0]
	if string(d.Code) != code {
		w.t.Errorf("load %s: code %s, want %s: %s", name, d.Code, code, d.Msg)
	}
	for _, text := range texts {
		if !strings.Contains(d.Msg+"\n"+d.Help, text) {
			w.t.Errorf("load %s: message lacks %q:\n%s\n%s", name, text, d.Msg, d.Help)
		}
	}
	return d
}

func keys(m map[string]*loader.Module) string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	// sorted, for a message
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return strings.Join(out, " ")
}

const host = pkgtest.Host

// yaml makes the repository of a package with two files at the versions given.
func (w *world) yaml(versions ...string) {
	w.t.Helper()
	for _, v := range versions {
		w.repos.Tag("yaml", v, map[string]string{
			"ant.json":   `{ "main": "yaml.ant" }`,
			"yaml.ant":   "import \"./schema.ant\" { kind }\nexport func version(): string { \"" + v + " \" + kind() }\n",
			"schema.ant": "export func kind(): string { \"schema\" }\n",
		})
	}
}

// TestProject adds a package to a new project and loads a program that imports it by name: the
// project file and the lock are written, the package is fetched once, and a module of it has a
// name that reads the same on every machine.
func TestProject(t *testing.T) {
	w := newWorld(t)
	w.yaml("1.2.0")
	out := w.must(add(host + "/yaml"))
	if out != "+ example.test/yaml 1.2.0\n" {
		t.Errorf("ant add printed %q", out)
	}
	if got, want := w.read("ant.json"), "{\n  \"dependencies\": {\n    \"yaml\": \"example.test/yaml@1.2.0\"\n  }\n}\n"; got != want {
		t.Errorf("ant.json:\n%s", got)
	}
	lock, err := pkg.ParseLock([]byte(w.read("ant.lock")))
	if err != nil || len(lock.Lines) != 1 || lock.Lines[0].Path != host+"/yaml" || lock.Lines[0].Version != "1.2.0" {
		t.Fatalf("ant.lock: %v\n%s", err, w.read("ant.lock"))
	}
	if !strings.HasPrefix(w.read("ant.lock"), "# ant lock v1\n# requires "+pkg.Digest([]pkg.Requirement{{Path: host + "/yaml", Version: "1.2.0"}})+"\n") {
		t.Errorf("ant.lock:\n%s", w.read("ant.lock"))
	}

	w.write("main.ant", "import \"yaml\" Yaml\nimport \"yaml/schema.ant\" { kind }\nimport \"./util.ant\" { u }\nprintln(Yaml.version(), kind(), u())\n")
	w.write("util.ant", "import \"yaml\" Y\nexport func u(): string { Y.version() }\n")
	mods := w.loads("main.ant")
	if got := keys(mods); got != "example.test/yaml@1.2.0/schema.ant example.test/yaml@1.2.0/yaml.ant main.ant util.ant" {
		t.Errorf("modules: %s", got)
	}
	m := mods["example.test/yaml@1.2.0/yaml.ant"]
	if m.Pkg == nil || m.Pkg.Path != host+"/yaml" || m.Pkg.Version != "1.2.0" || m.Pkg.Hash != lock.Lines[0].Hash {
		t.Errorf("package of the module: %+v", m.Pkg)
	}
	if p, rel, ok := w.store.Locate(m.Path); !ok || rel != "yaml.ant" || p.Dir != m.Pkg.Dir {
		t.Errorf("the module is at %s, which the store does not hold", m.Path)
	}
	if mods["main.ant"].Pkg != nil || mods["util.ant"].Pkg != nil {
		t.Errorf("a file of the program's own has a package")
	}
	if got := w.log.String(); got != "ant: fetching example.test/yaml 1.2.0\n" {
		t.Errorf("fetches: %q", got)
	}

	// On another machine the lock says what to fetch, and only what the program imports.
	w.emptyStore()
	w.log.Reset()
	w.loads("main.ant")
	if got := w.log.String(); got != "ant: fetching example.test/yaml 1.2.0\n" {
		t.Errorf("fetches with an empty store: %q", got)
	}
	w.log.Reset()
	w.write("plain.ant", "import \"./util2.ant\" { u }\nprintln(u())\n")
	w.write("util2.ant", "export func u(): string { \"\" }\n")
	w.emptyStore()
	w.loads("plain.ant")
	if got := w.log.String(); got != "" {
		t.Errorf("a program that imports no package fetched: %q", got)
	}
}

// TestSelection is the example of section 2 through the commands: the project requires yaml
// 1.2.0 and httpx, which requires yaml 1.4.0, so yaml 1.4.0 is selected, and yaml 2 beside it
// under another name.
func TestSelection(t *testing.T) {
	w := newWorld(t)
	w.yaml("1.2.0", "1.4.0", "2.0.1")
	w.repos.Tag("httpx", "0.4.1", map[string]string{
		"ant.json":  `{ "main": "httpx.ant", "dependencies": { "y": "example.test/yaml@1.4.0" } }`,
		"httpx.ant": "import \"y\" Y\nexport func get(): string { Y.version() }\n",
	})
	out := w.must(add(host+"/yaml@1.2.0", host+"/httpx", "yaml2:"+host+"/yaml@2.0.1"))
	want := "+ example.test/httpx 0.4.1\n+ example.test/yaml 1.4.0\n+ example.test/yaml 2.0.1\n"
	if out != want {
		t.Errorf("ant add printed:\n%s", out)
	}
	w.write("main.ant", "import \"yaml\" A\nimport \"yaml2\" B\nimport \"httpx\" H\nprintln(A.version(), B.version(), H.get())\n")
	mods := w.loads("main.ant")
	for _, name := range []string{"example.test/yaml@1.4.0/yaml.ant", "example.test/yaml@2.0.1/yaml.ant", "example.test/httpx@0.4.1/httpx.ant"} {
		if mods[name] == nil {
			t.Errorf("no module %s among %s", name, keys(mods))
		}
	}
	// Two names for one package are one module.
	w.write("ant.json", strings.Replace(w.read("ant.json"), `"yaml2"`, `"other"`, 1))
	w.write("main.ant", "import \"yaml\" A\nimport \"other\" B\nimport \"httpx\" H\nprintln(A.version(), B.version(), H.get())\n")
	w.loads("main.ant") // a name may change with no change to the lock

	// The stale lock: httpx is taken out of ant.json by hand, so yaml 1.4.0 is no longer what
	// selection gives. That is seen from the two files alone, before git runs at all.
	w.write("ant.json", "{ \"dependencies\": { \"yaml\": \"example.test/yaml@1.2.0\" } }\n")
	w.write("main.ant", "import \"yaml\" A\nprintln(A.version())\n")
	w.emptyStore()
	w.store.Env = []string{"PATH=" + t.TempDir()} // no git here
	w.ps = project.New(w.store)
	d := w.fails("main.ant", "missing-module", "the lock is out of date", "ant lock")
	if d.Path != filepath.Join(w.dir, "ant.lock") || d.Pos.Line != 0 {
		t.Errorf("the fault is about %s:%d, want the lock and no position", d.Path, d.Pos.Line)
	}
}

// TestImportErrors covers the imports of a package that do not resolve, each reported at the
// import with the code check.md gives it.
func TestImportErrors(t *testing.T) {
	w := newWorld(t)
	w.yaml("1.2.0")
	w.repos.Tag("golden", "0.3.0", map[string]string{"golden.ant": "export func g(): int { 1 }\n"})
	w.must(add(host + "/yaml"))
	w.must(func(c *project.Command) error { return c.Add([]string{host + "/golden"}, true) })

	w.write("a.ant", "import \"nope\" N\nprintln(N.x)\n")
	d := w.fails("a.ant", "missing-module", "has no dependency named nope", "ant add")
	if d.Pos.Line != 1 {
		t.Errorf("the error is at line %d, want the import", d.Pos.Line)
	}
	w.write("nope", "")
	w.write("b.ant", "import \"util.ant\" U\nprintln(U.x)\n")
	w.write("util.ant", "export var x = 1\n")
	w.fails("b.ant", "import", "relative to the importing file", `"./util.ant"`)

	w.write("c.ant", "import \"example.test/yaml@1.2.0\" Y\nprintln(Y.version())\n")
	w.fails("c.ant", "import", "the program has a project file", filepath.Join(w.dir, "ant.json"), "ant add example.test/yaml@1.2.0")

	// A dev dependency is for a test file.
	w.write("d.ant", "import \"golden/golden.ant\" { g }\nprintln(g())\n")
	w.fails("d.ant", "import", "golden is a dev dependency, which only a test file imports")
	w.write("d_test.ant", "import \"golden/golden.ant\" { g }\ntest \"g\" { assert(g() == 1) }\n")
	w.loads("d_test.ant")

	// No main file, and a file the package does not hold.
	w.write("e.ant", "import \"golden\" G\nprintln(G.g())\n")
	w.fails("e.ant", "import", "dev dependency")
	w.write("e_test.ant", "import \"golden\" G\ntest \"g\" { assert(G.g() == 1) }\n")
	w.fails("e_test.ant", "missing-module", "example.test/golden 0.3.0 has no main file", `"golden/file.ant"`)
	w.write("f.ant", "import \"yaml/missing.ant\" M\nprintln(M.x)\n")
	w.fails("f.ant", "missing-module", "example.test/yaml 1.2.0 holds no file missing.ant")
	w.write("g.ant", "import \"yaml/../x.ant\" M\nprintln(M.x)\n")
	w.fails("g.ant", "import", "after the name yaml comes a file of the package")

	// With no project file a name has no package, and the message offers the file beside.
	w2 := newWorld(t)
	w2.write("s.ant", "import \"lib\" L\nprintln(L.x)\n")
	w2.fails("s.ant", "missing-module", "the program has no project file")
	w2.write("lib", "export var x = 1\n")
	if d := w2.fails("s.ant", "missing-module"); !strings.Contains(d.Help, `"./lib"`) {
		t.Errorf("help does not offer the file beside: %q", d.Help)
	}
}

// TestProjectFaults covers what is wrong with a project as a whole: each is reported once, about
// a file and with no position, and the imports it leaves unresolved report nothing more.
func TestProjectFaults(t *testing.T) {
	w := newWorld(t)
	w.yaml("1.2.0", "1.3.0")
	w.must(add(host + "/yaml@1.2.0"))
	w.write("main.ant", "import \"yaml\" A\nimport \"yaml/schema.ant\" { kind }\nimport \"./util.ant\" { u }\nprintln(A.version(), kind(), u())\n")
	w.write("util.ant", "import \"yaml\" Y\nexport func u(): string { Y.version() }\n")
	lock := w.read("ant.lock")
	jsonFile, lockFile := filepath.Join(w.dir, "ant.json"), filepath.Join(w.dir, "ant.lock")
	about := func(d loader.Diagnostic, file string) {
		t.Helper()
		if d.Path != file || d.Pos.Line != 0 {
			t.Errorf("the fault is about %s:%d, want %s and no position", d.Path, d.Pos.Line, file)
		}
	}

	os.Remove(lockFile)
	about(w.fails("main.ant", "missing-module", "the project has dependencies and no ant.lock", "run ant lock"), jsonFile)

	w.write("ant.lock", lock)
	w.write("ant.json", "{ \"dependencies\": { \"yaml\": \"example.test/yaml@1.3.0\" } }\n")
	about(w.fails("main.ant", "missing-module", "the lock is out of date: the requirements changed since it was written", "ant lock"), lockFile)

	w.write("ant.json", "{ \"dependencies\": { \"yaml\": \"example.test/yaml@1.2.0\" }, \"scripts\": {} }\n")
	about(w.fails("main.ant", "missing-module", "the project file is malformed", `"scripts"`), jsonFile)

	// The limit of 1 MiB, on the bytes as the file stores them.
	small := "{ \"dependencies\": { \"yaml\": \"example.test/yaml@1.2.0\" } }\n"
	w.write("ant.json", small+strings.Repeat(" ", pkg.MaxFileSize-len(small)+1))
	about(w.fails("main.ant", "missing-module", "the project file is malformed: it is larger than 1 MiB"), jsonFile)
	w.write("ant.json", small)
	w.write("ant.lock", lock+strings.Repeat("\n", pkg.MaxFileSize))
	about(w.fails("main.ant", "missing-module", "the lock is malformed: it is larger than 1 MiB"), lockFile)

	w.write("ant.json", "{ \"dependencies\": { \"yaml\": \"example.test/yaml@1.2.0\" } }\n")
	w.write("ant.lock", "<<<<<<< ours\n"+lock+"=======\n"+lock+">>>>>>> theirs\n")
	about(w.fails("main.ant", "missing-module", "the lock is malformed"), lockFile)

	// A lock with the lines of both sides of a merge is out of date for a program, and good
	// enough for ant lock, which keeps the hash of a version it names. The format line is the
	// same on both sides, so a merge leaves it once.
	theirs := strings.SplitAfter(lock, "\n")
	theirs[1] = "# requires " + strings.Repeat("0", 64) + "\n"
	w.write("ant.lock", lock+strings.Join(theirs[1:], ""))
	about(w.fails("main.ant", "missing-module", "the lock is out of date: it has 2 requires lines"), lockFile)
	if out := w.must(func(c *project.Command) error { return c.Lock() }); out != "" {
		t.Errorf("ant lock printed %q for a lock whose lines did not change", out)
	}
	if got := w.read("ant.lock"); got != lock {
		t.Errorf("ant lock wrote:\n%s\nwant:\n%s", got, lock)
	}
	w.loads("main.ant")

	// A line edited by hand: below what is required, and missing.
	w.write("ant.lock", strings.Replace(lock, " 1.2.0 ", " 1.1.0 ", 1))
	about(w.fails("main.ant", "missing-module", "the lock is out of date: it has example.test/yaml 1.1.0, below the 1.2.0 that is required"), lockFile)
	w.write("ant.lock", strings.Join(strings.SplitAfter(lock, "\n")[:2], ""))
	about(w.fails("main.ant", "missing-module", "the lock is out of date: it has no line for example.test/yaml in line 1"), lockFile)

	// A tree that does not match its line never enters the store.
	other := "h1:" + strings.Repeat("A", 43) + "="
	fields := strings.Fields(strings.SplitAfter(lock, "\n")[2])
	w.write("ant.lock", strings.Replace(lock, fields[2], other, 1))
	w.emptyStore()
	w.log.Reset()
	about(w.fails("main.ant", "missing-module", "cannot fetch example.test/yaml 1.2.0", "the tag was moved, or the lock was changed"), lockFile)
	if got := w.log.String(); got != "ant: fetching example.test/yaml 1.2.0\n" {
		t.Errorf("a fetch that fails is tried once for a program: %q", got)
	}
	if trees := w.store.Trees(host+"/yaml", "1.2.0"); len(trees) != 0 {
		t.Errorf("the store holds %v", trees)
	}

	// Nothing is fetched for a language server, and the failure is shown at each import.
	w.write("ant.lock", lock)
	w.log.Reset()
	w.ps.Reset()
	offline := w.ps.Offline()
	prog, diags := loader.Load(filepath.Join(w.dir, "main.ant"), loader.Config{Mode: parser.Program, Packages: offline, Recover: true, AtImports: true})
	if prog == nil || len(diags) != 3 {
		t.Fatalf("offline: program %v, diagnostics %v", prog != nil, diags)
	}
	for _, d := range diags {
		if d.Pos.Line == 0 || !strings.Contains(d.Msg, "is not in the store of packages") || !strings.Contains(d.Msg, "ant check") || string(d.Code) != "missing-module" {
			t.Errorf("offline: %s:%d: %s", d.Path, d.Pos.Line, d.Msg)
		}
	}
	if w.log.Len() != 0 {
		t.Errorf("fetches: %q", w.log.String())
	}
}

// TestScript covers a program with no project file, which pins its packages in its imports.
func TestScript(t *testing.T) {
	w := newWorld(t)
	w.yaml("1.2.0", "1.4.0")
	w.repos.Tag("httpx", "0.4.1", map[string]string{
		"ant.json":  `{ "main": "httpx.ant", "dependencies": { "y": "example.test/yaml@1.4.0" } }`,
		"httpx.ant": "import \"y\" Y\nexport func get(): string { Y.version() }\n",
	})
	// It runs with no lock: the first run fetches, and later runs read the store.
	w.write("tool.ant", "#!/usr/bin/env ant\nimport \"example.test/yaml@1.2.0\" Yaml\nimport \"example.test/yaml@1.2.0/schema.ant\" { kind }\nimport \"./part.ant\" { p }\nprintln(Yaml.version(), kind(), p())\n")
	w.write("part.ant", "import \"example.test/yaml@1.2.0\" Y\nexport func p(): string { Y.version() }\n")
	mods := w.loads("tool.ant")
	if got := keys(mods); got != "example.test/yaml@1.2.0/schema.ant example.test/yaml@1.2.0/yaml.ant part.ant tool.ant" {
		t.Errorf("modules: %s", got)
	}
	if got := w.log.String(); got != "ant: fetching example.test/yaml 1.2.0\n" {
		t.Errorf("fetches: %q", got)
	}
	w.log.Reset()
	w.loads("tool.ant")
	if got := w.log.String(); got != "" {
		t.Errorf("the second run fetched: %q", got)
	}

	// A pin is exact: two pins of one line agree.
	w.write("two.ant", "import \"example.test/yaml@1.2.0\" A\nimport \"./part2.ant\" { p }\nprintln(A.version(), p())\n")
	w.write("part2.ant", "import \"example.test/yaml@1.4.0\" Y\nexport func p(): string { Y.version() }\n")
	prog, diags := w.load("two.ant")
	if prog != nil || len(diags) != 2 {
		t.Fatalf("two pins: %v", diags)
	}
	for _, d := range diags {
		if string(d.Code) != "import" || !strings.Contains(d.Msg, "the pins have to agree") || d.Pos.Line != 1 {
			t.Errorf("two pins: %s:%d: %s", d.Path, d.Pos.Line, d.Msg)
		}
	}
	if !strings.Contains(diags[0].Msg+diags[1].Msg, "part2.ant:1") {
		t.Errorf("two pins: neither message says where the other pin is: %v", diags)
	}

	// A pin below what a package of the program requires: the error names the version to write.
	w.write("low.ant", "import \"example.test/yaml@1.2.0\" A\nimport \"example.test/httpx@0.4.1\" H\nprintln(A.version(), H.get())\n")
	d := w.fails("low.ant", "import", "example.test/httpx 0.4.1 requires example.test/yaml 1.4.0: write @1.4.0")
	if d.Pos.Line != 1 {
		t.Errorf("the error is at line %d, want the pin", d.Pos.Line)
	}
	_, _, err := w.run(func(c *project.Command) error { return c.LockScript("low.ant") })
	if err == nil || !strings.Contains(err.Error(), "low.ant:1: example.test/httpx 0.4.1 requires example.test/yaml 1.4.0: write @1.4.0") || w.exists("low.ant.lock") {
		t.Errorf("ant lock low.ant: %v", err)
	}
	_, _, err = w.run(func(c *project.Command) error { return c.LockScript("two.ant") })
	if err == nil || !strings.Contains(err.Error(), "the pins have to agree") || w.exists("two.ant.lock") {
		t.Errorf("ant lock two.ant: %v", err)
	}

	// A package the script gets through another is selected as in a project.
	w.write("via.ant", "import \"example.test/httpx@0.4.1\" H\nprintln(H.get())\n")
	if mods := w.loads("via.ant"); mods["example.test/yaml@1.4.0/yaml.ant"] == nil {
		t.Errorf("modules: %s", keys(mods))
	}

	// A name needs a project file, and a pin none.
	w.write("named.ant", "import \"yaml\" Y\nprintln(Y.version())\n")
	w.fails("named.ant", "missing-module", "the program has no project file")

	// The lock of a script lies beside its real path.
	out := w.must(func(c *project.Command) error { return c.LockScript("via.ant") })
	if out != "+ example.test/httpx 0.4.1\n+ example.test/yaml 1.4.0\n" {
		t.Errorf("ant lock via.ant printed %q", out)
	}
	lock := w.read("via.ant.lock")
	if !strings.HasPrefix(lock, "# ant lock v1\n# requires "+pkg.Digest([]pkg.Requirement{{Path: host + "/httpx", Version: "0.4.1"}})+"\n") {
		t.Errorf("via.ant.lock:\n%s", lock)
	}
	link := filepath.Join(t.TempDir(), "link.ant")
	if err := os.Symlink(filepath.Join(w.dir, "via.ant"), link); err == nil {
		w.emptyStore()
		w.log.Reset()
		w.ps.Reset()
		if _, diags := loader.Load(link, loader.Config{Mode: parser.Program, Packages: w.ps}); len(diags) > 0 {
			t.Errorf("a symlink to the script: %v", diags)
		}
		if got := w.log.String(); got != "ant: fetching example.test/httpx 0.4.1\nant: fetching example.test/yaml 1.4.0\n" {
			t.Errorf("fetches under the lock: %q", got)
		}
	}
	// A pin that changed puts it out of date.
	w.write("via.ant", "import \"example.test/httpx@0.4.1\" H\nimport \"example.test/yaml@1.4.0\" Y\nprintln(H.get(), Y.version())\n")
	d = w.fails("via.ant", "missing-module", "the lock is out of date", "ant lock "+filepath.Join(w.dir, "via.ant"))
	if d.Path != filepath.Join(w.dir, "via.ant.lock") {
		t.Errorf("the fault is about %s", d.Path)
	}
	// With no pin left the lock is removed.
	w.write("via.ant", "println(1)\n")
	w.must(func(c *project.Command) error { return c.LockScript("via.ant") })
	if w.exists("via.ant.lock") {
		t.Errorf("ant lock left the lock of a script that pins nothing")
	}

	// A project file above makes one project of the scripts.
	w.write("ant.json", "{}\n")
	w.write("one.ant", "import \"example.test/yaml@1.2.0\" Y\nprintln(Y.version())\n")
	w.fails("one.ant", "import", "the program has a project file")
	_, _, err = w.run(func(c *project.Command) error { return c.LockScript("tool.ant") })
	if err == nil || !strings.Contains(err.Error(), "not a script of its own: run ant lock") {
		t.Errorf("ant lock tool.ant in a project: %v", err)
	}
	var usage *project.UsageError
	if errors.As(err, &usage) {
		t.Errorf("ant lock tool.ant in a project is wrong usage: %v", err)
	}
}

// TestMovedTag: a tag that moved leaves two trees of one version in a store. A lock says which
// is meant; a script with no lock does not load, and ant lock asks the server.
func TestMovedTag(t *testing.T) {
	w := newWorld(t)
	w.yaml("1.2.0")
	w.write("tool.ant", "import \"example.test/yaml@1.2.0\" Y\nprintln(Y.version())\n")
	w.loads("tool.ant")
	before := w.store.Trees(host+"/yaml", "1.2.0")
	w.repos.Tag("yaml", "1.2.0", map[string]string{
		"ant.json": `{ "main": "yaml.ant" }`, "yaml.ant": "export func version(): string { \"moved\" }\n",
	})
	w.store.Reset()
	if _, err := w.store.Fetch(host+"/yaml", "1.2.0", ""); err != nil {
		t.Fatal(err)
	}
	if trees := w.store.Trees(host+"/yaml", "1.2.0"); len(trees) != 2 {
		t.Fatalf("trees: %v", trees)
	}
	d := w.fails("tool.ant", "missing-module", "the store of packages holds 2 trees of example.test/yaml 1.2.0", "ant lock "+filepath.Join(w.dir, "tool.ant"))
	if d.Path != filepath.Join(w.dir, "tool.ant") || d.Pos.Line != 0 {
		t.Errorf("the fault is about %s:%d, want the script and no position", d.Path, d.Pos.Line)
	}
	_, warning, err := w.run(func(c *project.Command) error { return c.LockScript("tool.ant") })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(warning, "the tag of example.test/yaml 1.2.0 was moved") || !strings.Contains(warning, before[0]) {
		t.Errorf("warning: %q", warning)
	}
	mods := w.loads("tool.ant")
	if m := mods["example.test/yaml@1.2.0/yaml.ant"]; m == nil || m.Pkg.Hash == before[0] {
		t.Errorf("the lock does not name the tree the server serves now")
	}
	// The lock keeps its hash when the tag moves again.
	lock := w.read("tool.ant.lock")
	w.repos.Tag("yaml", "1.2.0", map[string]string{
		"ant.json": `{ "main": "yaml.ant" }`, "yaml.ant": "export func version(): string { \"moved again\" }\n",
	})
	if out := w.must(func(c *project.Command) error { return c.LockScript("tool.ant") }); out != "" || w.read("tool.ant.lock") != lock {
		t.Errorf("ant lock changed the hash of a version the lock names: %q", out)
	}
}

// TestPackageFiles covers what a file of a package may import: files of its own package by
// relative path, and its declared dependencies by name.
func TestPackageFiles(t *testing.T) {
	w := newWorld(t)
	w.repos.Tag("dep", "1.0.0", map[string]string{
		"ant.json": `{ "main": "dep.ant", "devDependencies": { "golden": "example.test/golden@1.0.0" } }`,
		"dep.ant":  "export func d(): int { 1 }\n",
		// a test file of the package, and what only it needs
		"dep_test.ant":  "import \"golden\" G\nimport \"./dep.ant\" { d }\ntest \"d\" { assert(d() == G.one()) }\n",
		"help_test.ant": "export func help(): int { 1 }\n",
	})
	w.repos.Tag("golden", "1.0.0", map[string]string{"ant.json": `{ "main": "g.ant" }`, "g.ant": "export func one(): int { 1 }\n"})
	files := func(extra map[string]string) map[string]string {
		all := map[string]string{
			"ant.json":    `{ "main": "lib.ant", "dependencies": { "dep": "example.test/dep@1.0.0" }, "later": true }`,
			"lib.ant":     "import \"./in/part.ant\" { p }\nimport \"dep\" D\nexport func l(): int { p() + D.d() }\n",
			"in/part.ant": "import \"../top.ant\" { t }\nexport func p(): int { t() }\n",
			"top.ant":     "export func t(): int { 1 }\n",
		}
		for k, v := range extra {
			all[k] = v
		}
		return all
	}
	w.repos.Tag("lib", "1.0.0", files(nil))
	w.repos.Tag("lib", "1.1.0", files(map[string]string{"in/part.ant": "import \"../../outside.ant\" { t }\nexport func p(): int { t() }\n"}))
	w.repos.Tag("lib", "1.2.0", files(map[string]string{"top.ant": "import \"example.test/dep@1.0.0\" D\nexport func t(): int { D.d() }\n"}))
	w.repos.Tag("lib", "1.3.0", files(map[string]string{"top.ant": "import \"golden\" G\nexport func t(): int { G.one() }\n"}))
	w.repos.Tag("lib", "1.4.0", files(map[string]string{"top.ant": "import \"dep/help_test.ant\" { help }\nexport func t(): int { help() }\n"}))

	w.write("main.ant", "import \"lib\" L\nprintln(L.l())\n")
	w.must(add(host + "/lib@1.0.0"))
	mods := w.loads("main.ant")
	if got := keys(mods); got != "example.test/dep@1.0.0/dep.ant example.test/lib@1.0.0/in/part.ant example.test/lib@1.0.0/lib.ant example.test/lib@1.0.0/top.ant main.ant" {
		t.Errorf("modules: %s", got)
	}
	// The dev dependency of a dependency is not selected, so nothing fetched it.
	if strings.Contains(w.log.String(), "golden") || strings.Contains(w.read("ant.lock"), "golden") {
		t.Errorf("a dev dependency of a dependency was selected:\n%s%s", w.log.String(), w.read("ant.lock"))
	}

	w.must(add(host + "/lib@1.1.0"))
	w.fails("main.ant", "import", "the path leaves the package example.test/lib")
	w.must(add(host + "/lib@1.2.0"))
	w.fails("main.ant", "import", "a file of a package imports a dependency by the name the package's ant.json gives it")
	w.must(add(host + "/lib@1.3.0"))
	w.fails("main.ant", "missing-module", "the ant.json of example.test/lib has no dependency named golden")
	w.must(add(host + "/lib@1.4.0"))
	w.fails("main.ant", "import", "it is a test file, which only another test file can import")

	// A test file imports the test files of its own package only.
	w.must(add(host + "/dep"))
	w.write("x_test.ant", "import \"dep/help_test.ant\" { help }\ntest \"h\" { assert(help() == 1) }\n")
	w.fails("x_test.ant", "import", "it is a test file of another package")
	w.write("own_test.ant", "import \"./help_test.ant\" { help }\ntest \"h\" { assert(help() == 1) }\n")
	w.write("help_test.ant", "export func help(): int { 1 }\n")
	w.loads("own_test.ant")

	// A file of the store as a root is read as a file of its own package: its project file is
	// the package's ant.json, both sections, with a field it does not know ignored.
	lib := mods["example.test/lib@1.0.0/lib.ant"]
	w.ps.Reset()
	prog, diags := loader.Load(lib.Path, loader.Config{Mode: parser.Program, Packages: w.ps})
	if len(diags) > 0 {
		t.Fatalf("a file of the store as a root: %v", diags)
	}
	if root := prog.Root; root.Pkg == nil || root.Name != "example.test/lib@1.0.0/lib.ant" {
		t.Errorf("the root: %+v %s", root.Pkg, root.Name)
	}
	dep := mods["example.test/dep@1.0.0/dep.ant"]
	w.ps.Reset()
	prog, diags = loader.Load(filepath.Join(dep.Pkg.Dir, "dep_test.ant"), loader.Config{Mode: parser.Program, Packages: w.ps})
	if len(diags) > 0 {
		t.Fatalf("a test file of the store as a root: %v", diags)
	}
	found := false
	for _, m := range prog.Modules {
		found = found || m.Name == "example.test/golden@1.0.0/g.ant"
	}
	if !found {
		t.Errorf("the dev dependency of the package at the root was not loaded")
	}
}

// TestCommands covers the four commands: which entry ant add changes, which version it writes,
// what ant update and ant remove do, and that each changes all or nothing.
func TestCommands(t *testing.T) {
	w := newWorld(t)
	w.yaml("1.2.0", "1.3.0-rc.1", "2.0.0")
	w.repos.Tag("pre", "0.1.0-alpha.1", nil)
	w.repos.Tag("pre", "0.1.0-alpha.2", nil)
	w.repos.Tag("My-Lib.ant", "1.0.0", nil)
	fail := func(want string, wrongUsage bool, do func(c *project.Command) error) {
		t.Helper()
		json, lock := "", ""
		if w.exists("ant.json") {
			json = w.read("ant.json")
		}
		if w.exists("ant.lock") {
			lock = w.read("ant.lock")
		}
		out, _, err := w.run(do)
		var usage *project.UsageError
		if err == nil || !strings.Contains(err.Error(), want) || errors.As(err, &usage) != wrongUsage {
			t.Errorf("error %v (wrong usage: %v); want one with %q (wrong usage: %v)", err, errors.As(err, &usage), want, wrongUsage)
		}
		if out != "" {
			t.Errorf("a command that failed printed %q", out)
		}
		now, nowLock := "", ""
		if w.exists("ant.json") {
			now = w.read("ant.json")
		}
		if w.exists("ant.lock") {
			nowLock = w.read("ant.lock")
		}
		if now != json || nowLock != lock {
			t.Errorf("a command that failed changed the files")
		}
	}
	entry := func(name, want string) {
		t.Helper()
		m, err := pkg.ParseManifest([]byte(w.read("ant.json")), pkg.OfProject)
		if err != nil {
			t.Fatal(err)
		}
		req, dev := m.Lookup(name)
		got := ""
		if m.Has(name) {
			got = req.String()
			if dev {
				got += " dev"
			}
		}
		if got != want {
			t.Errorf("entry %s: %q, want %q\n%s", name, got, want, w.read("ant.json"))
		}
	}

	// wrong usage
	fail("ant add takes a package", true, add())
	fail("is not a package path", true, add("yaml"))
	fail("is not a version", true, add(host+"/yaml@v1.2"))
	fail("is not a name", true, add("1x:"+host+"/yaml"))
	fail("ant remove takes the name", true, func(c *project.Command) error { return c.Remove(nil) })
	// no project file where one is needed
	fail("there is no project file", false, func(c *project.Command) error { return c.Remove([]string{"yaml"}) })
	fail("there is no project file", false, func(c *project.Command) error { return c.Update(nil) })
	fail("there is no project file", false, func(c *project.Command) error { return c.Lock() })
	// what cannot be had
	fail("cannot list the versions of example.test/nothing", false, add(host+"/nothing"))
	fail("example.test/yaml has no version 1.9.0: its repository has no tag v1.9.0", false, add(host+"/yaml@1.9.0"))
	if w.exists("ant.json") {
		t.Fatalf("a command that failed made an ant.json")
	}

	// The highest release among the tags, and where there is none the highest prerelease.
	if out := w.must(add(host+"/yaml", host+"/pre")); out != "+ example.test/pre 0.1.0-alpha.2\n+ example.test/yaml 2.0.0\n" {
		t.Errorf("ant add printed %q", out)
	}
	entry("yaml", host+"/yaml@2.0.0")
	entry("pre", host+"/pre@0.1.0-alpha.2")
	// A version that is written moves the one entry of the path to another line.
	if out := w.must(add(host + "/yaml@1.2.0")); out != "+ example.test/yaml 1.2.0\n- example.test/yaml 2.0.0\n" {
		t.Errorf("ant add printed %q", out)
	}
	entry("yaml", host+"/yaml@1.2.0")
	// Adding a package a second time never changes its line, and never lowers it.
	if out := w.must(add(host + "/yaml")); out != "" {
		t.Errorf("ant add printed %q", out)
	}
	entry("yaml", host+"/yaml@1.2.0")
	w.yaml("1.2.5")
	if out := w.must(add(host + "/yaml")); out != "- example.test/yaml 1.2.0\n+ example.test/yaml 1.2.5\n" {
		t.Errorf("ant add printed %q", out)
	}
	// A name adds another entry, and the path then needs one.
	w.must(add("yaml2:" + host + "/yaml@2.0.0"))
	entry("yaml2", host+"/yaml@2.0.0")
	entry("yaml", host+"/yaml@1.2.5")
	fail("is in the project file as yaml and yaml2", false, add(host+"/yaml"))
	w.must(add(host + "/yaml@1.2.0")) // the entry that has the version's line
	entry("yaml", host+"/yaml@1.2.0")
	fail("yaml2 already names example.test/yaml in line 2", false, add("y:"+host+"/yaml@2.0.0"))
	fail("the last segment of example.test/My-Lib.ant is not a name", false, add(host+"/My-Lib.ant"))
	w.must(add("mylib:" + host + "/My-Lib.ant"))
	entry("mylib", host+"/My-Lib.ant@1.0.0")
	w.repos.Tag("other/yaml", "1.0.0", nil)
	fail("the name yaml is taken by example.test/yaml", false, add(host+"/other/yaml"))

	// --dev moves an entry to the other section, and the lock does not change.
	if out := w.must(func(c *project.Command) error { return c.Add([]string{host + "/pre"}, true) }); out != "" {
		t.Errorf("ant add --dev printed %q", out)
	}
	entry("pre", host+"/pre@0.1.0-alpha.2 dev")

	// ant update raises to the highest release of the line, and never changes line.
	w.yaml("1.4.0", "2.1.0-rc.1")
	w.repos.Tag("pre", "0.1.0", nil)
	w.repos.Tag("pre", "0.2.0", nil)
	if out := w.must(func(c *project.Command) error { return c.Update([]string{"yaml"}) }); out != "- example.test/yaml 1.2.0\n+ example.test/yaml 1.4.0\n" {
		t.Errorf("ant update yaml printed %q", out)
	}
	entry("yaml2", host+"/yaml@2.0.0")
	if out := w.must(func(c *project.Command) error { return c.Update(nil) }); out != "- example.test/pre 0.1.0-alpha.2\n+ example.test/pre 0.1.0\n" {
		t.Errorf("ant update printed %q", out)
	}
	entry("pre", host+"/pre@0.1.0 dev")
	entry("yaml2", host+"/yaml@2.0.0")
	fail("nope is not a dependency", false, func(c *project.Command) error { return c.Update([]string{"nope"}) })
	fail("nope is not a dependency", false, func(c *project.Command) error { return c.Remove([]string{"yaml", "nope"}) })

	// ant remove, and with nothing required no lock.
	if out := w.must(func(c *project.Command) error { return c.Remove([]string{"yaml", "yaml2", "mylib"}) }); out != "- example.test/My-Lib.ant 1.0.0\n- example.test/yaml 1.4.0\n- example.test/yaml 2.0.0\n" {
		t.Errorf("ant remove printed %q", out)
	}
	if got, want := w.read("ant.json"), "{\n  \"devDependencies\": {\n    \"pre\": \"example.test/pre@0.1.0\"\n  }\n}\n"; got != want {
		t.Errorf("ant.json:\n%s", got)
	}
	w.must(func(c *project.Command) error { return c.Remove([]string{"pre"}) })
	if w.read("ant.json") != "{}\n" || w.exists("ant.lock") {
		t.Errorf("after the last entry was removed: ant.json %q, a lock: %v", w.read("ant.json"), w.exists("ant.lock"))
	}

	// The project file is the nearest above, and main and bin stay as they are.
	w.write("ant.json", "{ \"bin\": { \"tool\": \"cli.ant\" }, \"main\": \"lib.ant\" }\n")
	sub := filepath.Join(w.dir, "sub", "dir")
	os.MkdirAll(sub, 0o777)
	var out bytes.Buffer
	w.ps.Reset()
	if err := (&project.Command{Packages: w.ps, Dir: sub, Stdout: &out}).Add([]string{host + "/yaml@1.2.0"}, false); err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"main\": \"lib.ant\",\n  \"bin\": {\n    \"tool\": \"cli.ant\"\n  },\n  \"dependencies\": {\n    \"yaml\": \"example.test/yaml@1.2.0\"\n  }\n}\n"
	if got := w.read("ant.json"); got != want {
		t.Errorf("ant.json:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(sub, "ant.json")); err == nil {
		t.Errorf("ant add made a second ant.json below the project file")
	}

	// A malformed project file or lock stops a command.
	w.write("ant.lock", "<<<<<<<\n"+w.read("ant.lock"))
	fail("the lock is malformed", false, func(c *project.Command) error { return c.Lock() })
	lock := strings.TrimPrefix(w.read("ant.lock"), "<<<<<<<\n")
	fields := strings.Fields(strings.SplitAfter(lock, "\n")[2])
	w.write("ant.lock", lock+fields[0]+" "+fields[1]+" h1:"+strings.Repeat("A", 43)+"=\n")
	fail("it has two hashes for example.test/yaml 1.2.0", false, func(c *project.Command) error { return c.Lock() })
	w.write("ant.lock", lock)
	w.write("ant.json", "{ \"name\": \"x\" }\n")
	fail("the project file is malformed", false, add(host+"/yaml"))
}

// TestInStore: the four commands change nothing in the store of packages, where a tree holds
// what its name says, and a message about a lock of the store names no command that writes one.
func TestInStore(t *testing.T) {
	w := newWorld(t)
	w.yaml("1.2.0", "1.4.0")
	// a package that was published with a lock that is out of date
	w.repos.Tag("stale", "1.0.0", map[string]string{
		"ant.json": `{ "main": "s.ant", "dependencies": { "yaml": "example.test/yaml@1.4.0" } }`,
		"ant.lock": pkgtest.Lock([]pkg.Requirement{{Path: host + "/yaml", Version: "1.2.0"}}),
		"s.ant":    "import \"yaml\" Y\nexport func s(): string { Y.version() }\n",
	})
	w.write("main.ant", "import \"stale\" S\nprintln(S.s())\n")
	w.must(add(host + "/stale"))
	tree := w.loads("main.ant")["example.test/stale@1.0.0/s.ant"].Pkg.Dir
	held := func() string {
		manifest, _ := os.ReadFile(filepath.Join(tree, "ant.json"))
		lock, _ := os.ReadFile(filepath.Join(tree, "ant.lock"))
		entries, _ := os.ReadDir(tree)
		return string(manifest) + string(lock) + string(rune('0'+len(entries)))
	}
	before := held()

	w.ps.Reset()
	_, diags := loader.Load(filepath.Join(tree, "s.ant"), loader.Config{Mode: parser.Program, Packages: w.ps})
	if len(diags) != 1 || !strings.Contains(diags[0].Msg, "the lock is out of date") || !strings.Contains(diags[0].Msg, "published with") ||
		strings.Contains(diags[0].Msg, "run ant lock") {
		t.Errorf("a file of a package with a lock out of date, as a root: %v", diags)
	}
	for _, dir := range []string{tree, filepath.Dir(tree), w.store.Dir} {
		in := &world{t: t, ps: w.ps, dir: dir}
		for name, do := range map[string]func(c *project.Command) error{
			"add":    add(host + "/yaml"),
			"remove": func(c *project.Command) error { return c.Remove([]string{"yaml"}) },
			"update": func(c *project.Command) error { return c.Update(nil) },
			"lock":   func(c *project.Command) error { return c.Lock() },
		} {
			if _, _, err := in.run(do); err == nil || !strings.Contains(err.Error(), "in the store of packages") {
				t.Errorf("ant %s in %s: %v", name, dir, err)
			}
		}
	}
	_, _, err := w.run(func(c *project.Command) error { return c.LockScript(filepath.Join(tree, "s.ant")) })
	if err == nil || !strings.Contains(err.Error(), "in the store of packages") {
		t.Errorf("ant lock of a file of the store: %v", err)
	}
	if held() != before {
		t.Errorf("a command changed a tree of the store")
	}
	if _, err := os.Stat(filepath.Join(w.store.Dir, "ant.json")); err == nil {
		t.Errorf("ant add made a project file in the store")
	}
	if _, _, err := w.run(func(c *project.Command) error { return c.LockScript("") }); err == nil || !strings.Contains(err.Error(), "is not a file") {
		t.Errorf("ant lock of no file: %v", err)
	}
}

// TestReadNotSelected: the hash of a lock line binds a version that is selected. A version that
// selection reads and does not select gets no line, so a tag of it that has moved stops nothing.
func TestReadNotSelected(t *testing.T) {
	w := newWorld(t)
	w.yaml("1.2.0", "1.4.0")
	w.repos.Tag("httpx", "0.4.1", map[string]string{"ant.json": `{ "dependencies": { "yaml": "example.test/yaml@1.4.0" } }`})
	w.repos.Tag("other", "1.0.0", nil)
	w.must(add(host + "/yaml@1.2.0"))
	manifest, lock := w.read("ant.json"), w.read("ant.lock")

	// The tag moves, and this machine has not fetched the version.
	w.repos.Tag("yaml", "1.2.0", map[string]string{"ant.json": `{ "main": "yaml.ant" }`, "yaml.ant": "export func version(): string { \"moved\" }\n"})
	w.emptyStore()

	// While the version stays selected, its line keeps its hash, and the fetch has to bring it.
	_, _, err := w.run(add(host + "/other"))
	if err == nil || !strings.Contains(err.Error(), "cannot fetch example.test/yaml 1.2.0") || !strings.Contains(err.Error(), "the tag was moved") {
		t.Errorf("a selected version whose tag has moved: %v", err)
	}
	if w.read("ant.json") != manifest || w.read("ant.lock") != lock {
		t.Errorf("a command that failed changed the files")
	}

	// httpx requires 1.4.0, so 1.2.0 is read for its requirements and is not selected.
	out := w.must(add(host + "/httpx"))
	if want := "+ example.test/httpx 0.4.1\n- example.test/yaml 1.2.0\n+ example.test/yaml 1.4.0\n"; out != want {
		t.Errorf("ant add printed:\n%swant:\n%s", out, want)
	}
	if trees := w.store.Trees(host+"/yaml", "1.2.0"); len(trees) != 0 {
		t.Errorf("a tree that does not match its lock line entered the store: %v", trees)
	}
}

// TestWrite: a command changes both files or neither, writes through a link, and leaves a file
// that is there its mode.
func TestWrite(t *testing.T) {
	w := newWorld(t)
	w.yaml("1.2.0", "1.4.0")
	w.must(add(host + "/yaml@1.2.0"))
	manifest, lock := w.read("ant.json"), w.read("ant.lock")

	// The lock cannot be moved into its place: the project file gets back what it held.
	*project.Rename = func(from, to string) error {
		if filepath.Base(to) == "ant.lock" {
			return errors.New("the disk is full")
		}
		return os.Rename(from, to)
	}
	_, _, err := w.run(add(host + "/yaml@1.4.0"))
	*project.Rename = os.Rename
	if err == nil || !strings.Contains(err.Error(), "cannot write ant.lock: the disk is full") {
		t.Errorf("a lock that cannot be written: %v", err)
	}
	if w.read("ant.json") != manifest || w.read("ant.lock") != lock {
		t.Errorf("a command that failed changed the files:\n%s%s", w.read("ant.json"), w.read("ant.lock"))
	}
	if entries, _ := os.ReadDir(w.dir); len(entries) != 2 {
		t.Errorf("a command that failed left %d files, want the two", len(entries))
	}

	if runtime.GOOS == "windows" {
		return
	}
	// The project file is a link to a file elsewhere, which only its owner reads.
	elsewhere := filepath.Join(t.TempDir(), "ant.json")
	if err := os.WriteFile(elsewhere, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(w.dir, "ant.json"))
	if err := os.Symlink(elsewhere, filepath.Join(w.dir, "ant.json")); err != nil {
		t.Fatal(err)
	}
	w.must(add(host + "/yaml@1.4.0"))
	if info, err := os.Lstat(filepath.Join(w.dir, "ant.json")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced by a file: %v", err)
	}
	if data, _ := os.ReadFile(elsewhere); !strings.Contains(string(data), "yaml@1.4.0") {
		t.Errorf("the file the link names was not changed:\n%s", data)
	}
	if info, err := os.Stat(elsewhere); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the mode of the project file changed: %v, %v", info.Mode().Perm(), err)
	}
}

// TestTempDir: an ant.json directly in the directory for temporary files is not a project file,
// and ant add makes none there.
func TestTempDir(t *testing.T) {
	w := newWorld(t)
	w.yaml("1.2.0")
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	if !project.IsTempDir(tmp) {
		t.Skip("the directory for temporary files cannot be set here")
	}
	// /tmp is one as well where it exists, whatever the environment names: every user can write it.
	if _, err := os.Stat("/tmp"); err == nil && runtime.GOOS != "windows" && !project.IsTempDir("/tmp") {
		t.Errorf("/tmp is not taken for a directory for temporary files")
	}
	if project.IsTempDir(w.dir) {
		t.Errorf("%s is taken for a directory for temporary files", w.dir)
	}
	_, _, err = (&world{t: t, ps: w.ps, dir: tmp}).run(add(host + "/yaml"))
	if err == nil || !strings.Contains(err.Error(), "the directory for temporary files") {
		t.Errorf("ant add in the directory for temporary files: %v", err)
	}
	// One that is there is passed over, and a directory below is a project as any other.
	if err := os.WriteFile(filepath.Join(tmp, "ant.json"), []byte("{}\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	below := filepath.Join(tmp, "below")
	os.MkdirAll(below, 0o777)
	if got := project.ProjectFile(below); got != "" {
		t.Errorf("project file of %s: %s", below, got)
	}
	os.WriteFile(filepath.Join(below, "tool.ant"), []byte("import \"example.test/yaml@1.2.0\" Y\nprintln(Y.version())\n"), 0o666)
	w.ps.Reset()
	if _, diags := loader.Load(filepath.Join(below, "tool.ant"), loader.Config{Mode: parser.Program, Packages: w.ps}); len(diags) > 0 {
		t.Errorf("a script below the directory for temporary files: %v", diags)
	}
	os.WriteFile(filepath.Join(below, "ant.json"), []byte("{}\n"), 0o666)
	if got := project.ProjectFile(filepath.Join(below)); got != filepath.Join(below, "ant.json") {
		t.Errorf("project file of %s: %q", below, got)
	}
}
