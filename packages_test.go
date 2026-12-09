package ant_test

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"ant-lang.org"
	"ant-lang.org/internal/pkg/pkgtest"
	"ant-lang.org/internal/pkg/project"
	"ant-lang.org/internal/pkg/store"
)

// packagesProject makes the repository of a package at two versions and a project that requires
// the lower one, with git's own settings pointing https://example.test/ at the repository. It
// returns the directory of the project and that of an empty store.
func packagesProject(t *testing.T) (dir, storeDir string, add func(arg string)) {
	t.Helper()
	repos := pkgtest.New(t)
	for _, kv := range repos.Env {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	for _, v := range []string{"1.2.0", "1.4.0"} {
		repos.Tag("yaml", v, map[string]string{
			"ant.json": `{ "main": "yaml.ant" }`,
			"yaml.ant": "export func version(): string { \"" + v + "\" }\n",
		})
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	storeDir = filepath.Join(t.TempDir(), "store")
	add = func(arg string) {
		t.Helper()
		c := &project.Command{Packages: project.New(store.New(storeDir)), Dir: dir}
		if err := c.Add([]string{arg}, false); err != nil {
			t.Fatal(err)
		}
	}
	add("example.test/yaml@1.2.0")
	return dir, storeDir, add
}

// TestWithStore: a program imports a package only when the host gives it a store, and beside
// WithFS the option does nothing. A fetch says so on the writer of WithStderr.
func TestWithStore(t *testing.T) {
	dir, storeDir, _ := packagesProject(t)
	main := filepath.Join(dir, "main.ant")
	os.WriteFile(main, []byte("import \"yaml\" Yaml\n\nprintln(Yaml.version())\n"), 0o644)

	message := func(err error) string {
		var le *ant.LoadError
		if !errors.As(err, &le) || len(le.Diagnostics) != 1 {
			t.Fatalf("error %v, want a load error with one diagnostic", err)
		}
		return le.Diagnostics[0].Code + ": " + le.Diagnostics[0].Message
	}
	_, err := ant.Load(main)
	if got := message(err); !strings.HasPrefix(got, "missing-module: cannot import \"yaml\": packages cannot be loaded here") {
		t.Errorf("without a store: %s", got)
	}
	fsys := fstest.MapFS{"main.ant": {Data: []byte("import \"yaml\" Yaml\n\nprintln(Yaml.version())\n")}, "ant.json": {Data: []byte("{}")}}
	// Beside WithFS the store is not read: the program's ant.json in the fs.FS names no yaml.
	_, err = ant.Load("main.ant", ant.WithFS(fsys), ant.WithStore(storeDir))
	if got := message(err); !strings.Contains(got, "has no dependency named yaml") {
		t.Errorf("beside WithFS: %s", got)
	}

	// an empty store: the lock says what to fetch
	empty := filepath.Join(t.TempDir(), "store")
	var log, out bytes.Buffer
	prog, err := ant.Load(main, ant.WithStore(empty), ant.WithStderr(&log))
	if err != nil {
		t.Fatal(err)
	}
	if got := log.String(); got != "ant: fetching example.test/yaml 1.2.0\n" {
		t.Errorf("the fetch said %q", got)
	}
	if err := prog.Run(context.Background(), ant.WithStdout(&out)); err != nil || out.String() != "1.2.0\n" {
		t.Errorf("run: %v, %q", err, out.String())
	}
	if diags := prog.Check(); len(diags) > 0 {
		t.Errorf("check: %v", diags)
	}
	if diags, loaded := ant.Check([]string{main}, ant.WithStore(empty)); len(diags) > 0 || !loaded {
		t.Errorf("Check: %v, loaded %v", diags, loaded)
	}
	if diags, loaded := ant.Check([]string{main}); len(diags) != 1 || loaded {
		t.Errorf("Check without a store: %v, loaded %v", diags, loaded)
	}
}

// TestWithFSVendor: a program that a host gives as an fs.FS reads its packages from the
// ant.vendor beside its project file, in that file system, and fetches nothing (packages.md
// section 10).
func TestWithFSVendor(t *testing.T) {
	dir, storeDir, _ := packagesProject(t)
	os.WriteFile(filepath.Join(dir, "main.ant"), []byte("import \"yaml\" Yaml\n\nprintln(Yaml.version())\n"), 0o644)
	c := &project.Command{Packages: project.New(store.New(storeDir)), Dir: dir}
	if err := c.Vendor(); err != nil {
		t.Fatal(err)
	}
	// The project lies in a directory of the file system, and the program is found from there.
	fsys := os.DirFS(filepath.Dir(dir))
	root := filepath.Base(dir) + "/main.ant"
	var out bytes.Buffer
	prog, err := ant.Load(root, ant.WithFS(fsys))
	if err != nil {
		t.Fatal(err)
	}
	if err := prog.Run(context.Background(), ant.WithStdout(&out)); err != nil || out.String() != "1.2.0\n" {
		t.Errorf("run: %v, %q", err, out.String())
	}
	if diags, loaded := ant.Check([]string{root}, ant.WithFS(fsys)); len(diags) > 0 || !loaded {
		t.Errorf("Check: %v, loaded %v", diags, loaded)
	}

	message := func(fsys fs.FS, root string) string {
		t.Helper()
		_, err := ant.Load(root, ant.WithFS(fsys))
		var le *ant.LoadError
		if !errors.As(err, &le) || len(le.Diagnostics) != 1 {
			t.Fatalf("error %v, want a load error with one diagnostic", err)
		}
		return le.Diagnostics[0].Message
	}
	// With no ant.vendor, a package cannot be loaded, and the message names ant vendor.
	files := fstest.MapFS{}
	for _, name := range []string{"main.ant", "ant.json", "ant.lock"} {
		data, _ := os.ReadFile(filepath.Join(dir, name))
		files["app/"+name] = &fstest.MapFile{Data: data}
	}
	if got := message(files, "app/main.ant"); !strings.Contains(got, "run ant vendor") {
		t.Errorf("no ant.vendor: %s", got)
	}
	// The search for a project file stops at the root of the fs.FS.
	if got := message(fstest.MapFS{"main.ant": files["app/main.ant"]}, "main.ant"); !strings.Contains(got, "packages cannot be loaded here") {
		t.Errorf("no ant.json: %s", got)
	}
}

//go:embed all:testdata/vendored
var vendored embed.FS

// TestEmbedVendored loads a project that a Go program embeds with its ant.vendor, as
// docs/guide/embedding.md says to: all: keeps the package's file _names.ant.
func TestEmbedVendored(t *testing.T) {
	fsys, err := fs.Sub(vendored, "testdata/vendored")
	if err != nil {
		t.Fatal(err)
	}
	prog, err := ant.Load("app/main.ant", ant.WithFS(fsys))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := prog.Run(context.Background(), ant.WithStdout(&out)); err != nil || out.String() != "hello, embed\n" {
		t.Errorf("run: %v, %q", err, out.String())
	}
}

// TestSessionPackages: a session reads names through the project file of the current directory
// at each input, and a package that is loaded keeps its version for the session.
func TestSessionPackages(t *testing.T) {
	dir, storeDir, add := packagesProject(t)
	t.Chdir(dir)
	var out bytes.Buffer
	s, err := ant.NewSession(context.Background(), ant.WithStore(storeDir), ant.WithStdout(&out), ant.WithStderr(&out))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	eval := func(src string) any {
		t.Helper()
		v, err := s.Eval(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		return v
	}
	eval(`import "yaml" Yaml`)
	if v := eval(`Yaml.version()`); v != "1.2.0" {
		t.Errorf("Yaml.version() = %v", v)
	}
	if typ, err := s.TypeOf("Yaml.version()"); err != nil || typ != "string" {
		t.Errorf("TypeOf: %q, %v", typ, err)
	}
	found := false
	for _, c := range s.Complete("Yaml.", 5) {
		found = found || c.Label == "version"
	}
	if !found {
		t.Errorf("completion after Yaml. does not offer version")
	}

	// A dependency raised from another terminal: the import in force keeps what it loaded, and
	// an input that would load the other version does not load.
	add("example.test/yaml@1.4.0")
	if v := eval(`Yaml.version()`); v != "1.2.0" {
		t.Errorf("Yaml.version() after the lock changed = %v", v)
	}
	_, err = s.Eval(`import "yaml" Again`)
	if err == nil || !strings.Contains(err.Error(), "the session has loaded example.test/yaml at 1.2.0, and this input needs 1.4.0") ||
		!strings.Contains(err.Error(), ":reset") {
		t.Errorf("an input that changes the version of a loaded package: %v", err)
	}
	if v := eval(`Yaml.version()`); v != "1.2.0" {
		t.Errorf("Yaml.version() after the failed input = %v", v)
	}

	// A new session, as :reset starts one, loads the version of the lock.
	s2, err := ant.NewSession(context.Background(), ant.WithStore(storeDir), ant.WithStdout(&out), ant.WithStderr(&out))
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if _, err := s2.Eval(`import "yaml" Yaml`); err != nil {
		t.Fatal(err)
	}
	if v, err := s2.Eval(`Yaml.version()`); err != nil || v != "1.4.0" {
		t.Errorf("in a new session Yaml.version() = %v, %v", v, err)
	}
}

// TestSessionInStore: a session in a directory of a package in the store reads names as a file
// there would: through the package's ant.json, with a field it does not know ignored.
func TestSessionInStore(t *testing.T) {
	_, storeDir, _ := packagesProject(t)
	dir := filepath.Join(storeDir, "example.test")
	hash := pkgtest.Fill(t, storeDir, "example.test/tool", "1.0.0", map[string]string{
		"ant.json": `{ "dependencies": { "yaml": "example.test/yaml@1.2.0" }, "later": true }`,
	})
	entries, err := filepath.Glob(filepath.Join(dir, "tool@1.0.0-*"))
	if err != nil || len(entries) != 1 || hash == "" {
		t.Fatalf("the tree of the package: %v, %v", entries, err)
	}
	t.Chdir(entries[0])
	s, err := ant.NewSession(context.Background(), ant.WithStore(storeDir), ant.WithStdout(&bytes.Buffer{}), ant.WithStderr(&bytes.Buffer{}))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Eval(`import "yaml" Yaml`); err != nil {
		t.Fatal(err)
	}
	if v, err := s.Eval(`Yaml.version()`); err != nil || v != "1.2.0" {
		t.Errorf("Yaml.version() = %v, %v", v, err)
	}
}

// TestSessionPins: a session in a directory with no project file pins packages in its imports,
// and a package that is loaded is a pin of the inputs after it.
func TestSessionPins(t *testing.T) {
	_, storeDir, _ := packagesProject(t)
	t.Chdir(t.TempDir())
	s, err := ant.NewSession(context.Background(), ant.WithStore(storeDir), ant.WithStdout(&bytes.Buffer{}), ant.WithStderr(&bytes.Buffer{}))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Eval(`import "example.test/yaml@1.2.0" Yaml`); err != nil {
		t.Fatal(err)
	}
	if v, err := s.Eval(`Yaml.version()`); err != nil || v != "1.2.0" {
		t.Errorf("Yaml.version() = %v, %v", v, err)
	}
	_, err = s.Eval(`import "example.test/yaml@1.4.0" Other`)
	if err == nil || !strings.Contains(err.Error(), "pinned at 1.4.0 here and at 1.2.0 in an input before") {
		t.Errorf("a pin that disagrees with a package the session has loaded: %v", err)
	}
	if _, err := s.Eval(`import "yaml" Y`); err == nil || !strings.Contains(err.Error(), "no project file") {
		t.Errorf("a name with no project file: %v", err)
	}
}

// TestSessionVendorMoves: ant vendor moves a loaded package from the store into the project's
// ant.vendor, and the session keeps the package it loaded: a later input that imports it again
// gets the same modules, so a value of one of its types is still of that type.
func TestSessionVendorMoves(t *testing.T) {
	storeDir := filepath.Join(t.TempDir(), "store")
	pkgtest.Fill(t, storeDir, "example.org/rec", "1.0.0", map[string]string{
		"ant.json": `{ "main": "rec.ant" }`,
		"rec.ant": "export type P = { x: int }\nexport type Q = { y: int }\nexport type U = P | Q\n\n" +
			"export func make(): U { P{ x: 1 } }\n\nexport func get(u: U): int { if u is P { u.x } else { 0 } }\n",
	})
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "ant.json"), []byte(`{ "dependencies": { "rec": "example.org/rec@1.0.0" } }`), 0o644)
	c := &project.Command{Packages: project.New(store.New(storeDir)), Dir: dir}
	if err := c.Lock(); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	var out bytes.Buffer
	s, err := ant.NewSession(context.Background(), ant.WithStore(storeDir), ant.WithStdout(&out), ant.WithStderr(&out))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, src := range []string{`import "rec" R`, `let p = R.make()`} {
		if _, err := s.Eval(src); err != nil {
			t.Fatalf("%s: %v", src, err)
		}
	}
	if err := c.Vendor(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Eval(`import "rec" R2`); err != nil {
		t.Fatal(err)
	}
	if v, err := s.Eval(`R2.get(p)`); err != nil || fmt.Sprint(v) != "1" {
		t.Errorf("R2.get(p) after ant vendor = %v, %v; want 1", v, err)
	}

	// The session has the package from the store. With the store's tree gone, an input that
	// imports it from ant.vendor would make a second package, and does not load.
	trees, _ := filepath.Glob(filepath.Join(storeDir, "example.org", "rec@1.0.0-*"))
	if len(trees) != 1 {
		t.Fatalf("the store holds %v", trees)
	}
	filepath.WalkDir(trees[0], func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			os.Chmod(p, 0o777)
		}
		return nil
	})
	if err := os.RemoveAll(trees[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Eval(`import "rec" R3`); err == nil || !strings.Contains(err.Error(), "no longer holds it") || !strings.Contains(err.Error(), ":reset") {
		t.Errorf("an import after the session's tree is gone: %v", err)
	}
}

// TestWithFSInternal: under WithFS a program's own files follow the rules of a project, as the
// rule for internal files: an export of a public file may not name an interface of an internal
// one (packages.md section 10). It holds at the root of the fs.FS and below it.
func TestWithFSInternal(t *testing.T) {
	files := map[string]string{
		"ant.json":              "{}",
		"main.ant":              "import \"./lib/sized.ant\" { size }\n\nprintln(size)\n",
		"lib/sized.ant":         "import \"./internal/area.ant\" { Sized }\n\nexport func size(s: Sized): int { s.size() }\n",
		"lib/internal/area.ant": "export interface Sized {\n  size(s: Self): int\n}\n",
	}
	for _, dir := range []string{"", "app/"} {
		fsys := fstest.MapFS{}
		for name, src := range files {
			fsys[dir+name] = &fstest.MapFile{Data: []byte(src)}
		}
		diags, _ := ant.Check([]string{dir + "main.ant"}, ant.WithFS(fsys))
		found := false
		for _, d := range diags {
			found = found || strings.Contains(d.Message, "names the interface Sized of the internal file")
		}
		if !found {
			t.Errorf("in %q: %v, want the internal interface reported", dir, diags)
		}
	}
}

// TestWithProgramAtLoad: WithProgram given to Load names the program for Os.program(), as when
// it is given to Run; without it the name is the path.
func TestWithProgramAtLoad(t *testing.T) {
	fsys := fstest.MapFS{"cmd.ant": {Data: []byte("println(Os.program())\n")}}
	for _, c := range []struct {
		opts []ant.Option
		want string
	}{{nil, "cmd.ant\n"}, {[]ant.Option{ant.WithProgram("tool")}, "tool\n"}} {
		prog, err := ant.Load("cmd.ant", append([]ant.Option{ant.WithFS(fsys)}, c.opts...)...)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := prog.Run(context.Background(), ant.WithStdout(&out)); err != nil || out.String() != c.want {
			t.Errorf("Os.program() = %q, %v; want %q", out.String(), err, c.want)
		}
	}
}
