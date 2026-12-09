package project_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ant-lang.org/internal/loader"
	"ant-lang.org/internal/pkg"
	"ant-lang.org/internal/pkg/project"
	"ant-lang.org/parser"
)

// builtins are the built-in packages of the ant of these tests: two versions of ant/image.
var builtins = []pkg.Requirement{{Path: "ant/image", Version: "0"}, {Path: "ant/image", Version: "1"}}

// imageDecls is the declaration file of each of them.
const imageDecls = "type Image = { width: int }\nfunc Image.new(width: int): Image\n"

func hostBuiltins() []loader.Builtin {
	var out []loader.Builtin
	for _, b := range builtins {
		out = append(out, loader.Builtin{Path: b.Path, Version: b.Version, Src: imageDecls, Funcs: map[string]bool{"Image.new": true}})
	}
	return out
}

// builtin runs a command of an ant that has the built-in packages.
func (w *world) builtin(do func(c *project.Command) error) (stdout, stderr string, err error) {
	w.t.Helper()
	var out, errOut bytes.Buffer
	w.ps.Reset()
	err = do(&project.Command{Packages: w.ps, Dir: w.dir, Stdout: &out, Stderr: &errOut, Builtins: builtins})
	return out.String(), errOut.String(), err
}

// loadBuiltin loads a program in a host that has the built-in packages.
func (w *world) loadBuiltin(name string) (*loader.Program, []loader.Diagnostic) {
	w.t.Helper()
	w.ps.Reset()
	return loader.Load(filepath.Join(w.dir, filepath.FromSlash(name)), loader.Config{Mode: parser.Program, Packages: w.ps, Builtins: hostBuiltins()})
}

// TestBuiltinCommands runs the commands on a project that requires built-in packages
// (packages.md section 12): nothing is fetched, and the lock has a line for each.
func TestBuiltinCommands(t *testing.T) {
	w := newWorld(t)
	w.yaml("1.2.0", "1.3.0")
	lines := func() string {
		t.Helper()
		var out []string
		for _, line := range strings.Split(strings.TrimSpace(w.read("ant.lock")), "\n")[2:] {
			if i := strings.Index(line, " h1:"); i >= 0 {
				line = line[:i] + " h1"
			}
			out = append(out, line)
		}
		return strings.Join(out, "; ")
	}
	ok := func(wantOut, wantLines string, do func(c *project.Command) error) {
		t.Helper()
		out, errOut, err := w.builtin(do)
		if err != nil || out != wantOut || errOut != "" {
			t.Fatalf("printed %q, %q, error %v; want %q", out, errOut, err, wantOut)
		}
		if wantLines == "" {
			if w.exists("ant.lock") {
				t.Errorf("the lock is there:\n%s", w.read("ant.lock"))
			}
		} else if got := lines(); got != wantLines {
			t.Errorf("lock lines %q, want %q", got, wantLines)
		}
	}
	fail := func(want string, wrongUsage bool, do func(c *project.Command) error) {
		t.Helper()
		json := w.read("ant.json")
		_, _, err := w.builtin(do)
		var usage *project.UsageError
		if err == nil || !strings.Contains(err.Error(), want) || errors.As(err, &usage) != wrongUsage {
			t.Errorf("error %v; want one with %q (wrong usage: %v)", err, want, wrongUsage)
		}
		if w.read("ant.json") != json {
			t.Error("a command that failed changed the project file")
		}
	}

	// ant add names the entry by the path and writes the highest version this ant has.
	ok("+ ant/image 1\n", "ant/image 1 builtin", add("ant/image"))
	if got := w.read("ant.json"); got != "{\n  \"dependencies\": {\n    \"ant/image\": \"ant/image@1\"\n  }\n}\n" {
		t.Errorf("ant.json:\n%s", got)
	}
	if w.log.Len() > 0 {
		t.Errorf("a built-in package was fetched: %s", w.log.String())
	}
	if entries, _ := os.ReadDir(w.store.Dir); len(entries) > 0 {
		t.Errorf("the store holds %v", entries)
	}

	// A version that is written moves the entry, and one that is not keeps what it has.
	ok("+ ant/image 0\n- ant/image 1\n", "ant/image 0 builtin", add("ant/image@0"))
	ok("", "ant/image 0 builtin", add("ant/image"))
	fail("this ant has no built-in package ant/sqlite", false, add("ant/sqlite"))
	fail("this ant has no built-in package ant/image@7; it has ant/image@0 and ant/image@1", false, add("ant/image@7"))
	// A plain name holds a second version beside it.
	ok("+ ant/image 1\n", "ant/image 0 builtin; ant/image 1 builtin", add("image1:ant/image@1"))
	ok("", "ant/image 0 builtin; ant/image 1 builtin", add("ant/image@1")) // the entry of that line
	fail("ant/image is in the project file as ant/image and image1: say which is meant", false, add("ant/image"))
	fail("is a built-in package of another host, which this ant does not have", false, add(host+"/db@1"))
	fail("already names ant/image in line 1", false, add("other:ant/image@1"))
	fail("a built-in package is ant/ and one word", true, add("ant/Image"))
	fail("a built-in package has a version of one number", true, add("ant/image@1.0.0"))
	fail(`"ant" is not the name of a dependency`, true, add("ant:ant/image"))
	fail("the name ant/image stands only for the built-in package of that path, and not for ant/sqlite", true, add("ant/image:ant/sqlite"))
	fail("the name ant/image stands only for the built-in package of that path", true, add("ant/image:"+host+"/yaml"))
	fail("the last segment of "+host+"/ant is not a name", false, add(host+"/ant"))

	// Beside a repository: ant update raises the repository, and leaves the built-in packages.
	ok("+ "+host+"/yaml 1.2.0\n", "ant/image 0 builtin; ant/image 1 builtin; "+host+"/yaml 1.2.0 h1", add(host+"/yaml@1.2.0"))
	ok("- "+host+"/yaml 1.2.0\n+ "+host+"/yaml 1.3.0\n", "ant/image 0 builtin; ant/image 1 builtin; "+host+"/yaml 1.3.0 h1",
		func(c *project.Command) error { return c.Update(nil) })
	ok("", "ant/image 0 builtin; ant/image 1 builtin; "+host+"/yaml 1.3.0 h1", func(c *project.Command) error { return c.Update([]string{"ant/image", "image1"}) })

	// ant vendor copies the tree of the repository, and nothing for a built-in package.
	ok("+ "+host+"/yaml 1.3.0\n", "ant/image 0 builtin; ant/image 1 builtin; "+host+"/yaml 1.3.0 h1", func(c *project.Command) error { return c.Vendor() })
	if w.exists("ant.vendor/ant") {
		t.Error("ant.vendor holds a directory for a built-in package")
	}
	// A command that writes the lock says nothing of them: ant.vendor lacks no tree.
	ok("", "ant/image 0 builtin; ant/image 1 builtin; "+host+"/yaml 1.3.0 h1", func(c *project.Command) error { return c.Lock() })

	// A program of the project imports them by name, with ant.vendor in the store's place.
	w.write("main.ant", "import \"ant/image\" { Image }\nimport \"image1\" One\nimport \"yaml\" Yaml\nexport let a = Image.new(1)\nexport let b = One.Image.new(2)\nexport let v = Yaml.version()\n")
	prog, diags := w.loadBuiltin("main.ant")
	if len(diags) > 0 {
		t.Fatalf("load: %v", diags)
	}
	var names []string
	for _, m := range prog.Modules {
		if m.Builtin {
			names = append(names, m.File.Path)
			if m.Pkg == nil || !m.Pkg.Builtin() || m.File.Declarations {
				t.Errorf("%s: package %v", m.File.Path, m.Pkg)
			}
		}
	}
	if got := strings.Join(names, " "); got != "ant:/ant/image@0.d.ant ant:/ant/image@1.d.ant" {
		t.Errorf("built-in modules: %s", got)
	}

	ok("- ant/image 1\n", "ant/image 0 builtin; "+host+"/yaml 1.3.0 h1", func(c *project.Command) error { return c.Remove([]string{"image1"}) })
	ok("- ant/image 0\n", host+"/yaml 1.3.0 h1", func(c *project.Command) error { return c.Remove([]string{"ant/image"}) })
	ok("- "+host+"/yaml 1.3.0\n", "", func(c *project.Command) error { return c.Remove([]string{"yaml"}) })

	// A project of built-in packages alone has no tree: ant vendor leaves no ant.vendor.
	ok("+ ant/image 1\n", "ant/image 1 builtin", add("ant/image"))
	ok("- "+host+"/yaml 1.3.0\n", "ant/image 1 builtin", func(c *project.Command) error { return c.Vendor() })
	if w.exists("ant.vendor") {
		t.Error("ant vendor left an ant.vendor for a project with no tree")
	}

	// ant lock writes the line of a package that this ant does not have, and the load says so.
	w.write("ant.json", `{ "dependencies": { "ant/sqlite": "ant/sqlite@3", "db": "`+host+`/db@2", "old": "ant/image@7" } }`)
	ok("- ant/image 1\n+ ant/image 7\n+ ant/sqlite 3\n+ "+host+"/db 2\n", "ant/image 7 builtin; ant/sqlite 3 builtin; "+host+"/db 2 builtin",
		func(c *project.Command) error { return c.Lock() })
	w.write("main.ant", "import \"old\" { Image }\n")
	_, diags = w.loadBuiltin("main.ant")
	if len(diags) != 1 || diags[0].Code != "missing-module" ||
		diags[0].Msg != `cannot import "old": the host that runs the program has no built-in package ant/image@7; it has ant/image@0 and ant/image@1` {
		t.Errorf("load: %v", diags)
	}
	// A program that never imports it loads.
	w.write("main.ant", "export let n = 1\n")
	if _, diags := w.loadBuiltin("main.ant"); len(diags) > 0 {
		t.Errorf("load: %v", diags)
	}
}

// TestBuiltinImports resolves the imports of built-in packages and reports those that cannot be.
func TestBuiltinImports(t *testing.T) {
	w := newWorld(t)
	fails := func(src, code string, texts ...string) {
		t.Helper()
		w.write("main.ant", src)
		prog, diags := w.loadBuiltin("main.ant")
		if prog != nil || len(diags) != 1 {
			t.Fatalf("%q: program %v, diagnostics %v; want one diagnostic", src, prog != nil, diags)
		}
		if string(diags[0].Code) != code {
			t.Errorf("%q: code %s, want %s", src, diags[0].Code, code)
		}
		for _, text := range texts {
			if !strings.Contains(diags[0].Msg+"\n"+diags[0].Help, text) {
				t.Errorf("%q: message lacks %q:\n%s\n%s", src, text, diags[0].Msg, diags[0].Help)
			}
		}
	}
	loads := func(src string) {
		t.Helper()
		w.write("main.ant", src)
		if _, diags := w.loadBuiltin("main.ant"); len(diags) > 0 {
			t.Errorf("%q: %v", src, diags)
		}
	}

	// A script pins it, and no lock is needed: nothing is selected that could change.
	loads("import \"ant/image@0\" { Image }\nexport let a = Image.new(1)\n")
	loads("import \"ant/image@0\" Zero\nimport \"ant/image@1\" One\n")
	fails("import \"ant/image\" { Image }\n", "missing-module", "the program has no project file", `write "ant/image@1", which pins the built-in package`)
	fails("import \"ant/sqlite\" Sqlite\n", "missing-module", "the program has no project file")
	fails("import \"ant/image@2\" { Image }\n", "missing-module", "has no built-in package ant/image@2; it has ant/image@0 and ant/image@1")
	fails("import \"ant/image@0/png.ant\" Png\n", "import", "ant/image@0 is a built-in package, which is one module")
	fails("import \"ant/image/png.ant\" Png\n", "import", "ant/image is a built-in package, which is one module")
	fails("import \"ant\" Ant\n", "import", "ant is not the name of a dependency")

	// ant lock for the script writes the lock beside it, which is then read.
	script := filepath.Join(w.dir, "main.ant")
	w.write("main.ant", "import \"ant/image@0\" { Image }\n")
	out, _, err := w.builtin(func(c *project.Command) error { return c.LockScript(script) })
	if err != nil || out != "+ ant/image 0\n" || !strings.HasSuffix(w.read("main.ant.lock"), "\nant/image 0 builtin\n") {
		t.Errorf("ant lock main.ant: %q, %v", out, err)
	}
	loads("import \"ant/image@0\" { Image }\n")
	os.Remove(script + ".lock")

	// In a project: the name needs an entry, a pin is refused, and a plain name takes no file.
	w.write("ant.json", `{ "dependencies": { "image0": "ant/image@0" }, "devDependencies": { "ant/image": "ant/image@1" } }`)
	if _, _, err := w.builtin(func(c *project.Command) error { return c.Lock() }); err != nil {
		t.Fatal(err)
	}
	loads("import \"image0\" { Image }\n")
	fails("import \"ant/image\" { Image }\n", "import", "ant/image is a dev dependency, which only a test file imports")
	fails("import \"ant/image@0\" { Image }\n", "import", "the program has a project file", "run `ant add ant/image@0`")
	fails("import \"image0/png.ant\" Png\n", "import", "ant/image@0 is a built-in package, which is one module")
	fails("import \"ant/sqlite\" Sqlite\n", "missing-module", "has no dependency named ant/sqlite", "run `ant add ant/sqlite`")
	w.write("main_test.ant", "import \"ant/image\" { Image }\n")
	if _, diags := w.loadBuiltin("main_test.ant"); len(diags) > 0 {
		t.Errorf("a test file imports a dev dependency: %v", diags)
	}

	// A lock whose line does not fit the requirement is out of date.
	lock := w.read("ant.lock")
	w.write("ant.lock", strings.Replace(lock, "ant/image 0 builtin\n", "", 1))
	fails("import \"image0\" { Image }\n", "missing-module", "the lock is out of date: it has no line for ant/image in line 0")
}

// TestBuiltinInPackage has a package of the store that requires a built-in package: its line is
// in the lock of the project, and a file of the package imports it by the name its own ant.json
// gives.
func TestBuiltinInPackage(t *testing.T) {
	w := newWorld(t)
	w.repos.Tag("thumbs", "0.2.0", map[string]string{
		"ant.json":   `{ "main": "thumbs.ant", "dependencies": { "ant/image": "ant/image@0" } }`,
		"thumbs.ant": "import \"ant/image\" { Image }\nexport func thumb(): Image { Image.new(1) }\n",
	})
	out, _, err := w.builtin(add(host + "/thumbs"))
	if err != nil || out != "+ ant/image 0\n+ "+host+"/thumbs 0.2.0\n" {
		t.Fatalf("ant add: %q, %v", out, err)
	}
	if !strings.Contains(w.read("ant.lock"), "\nant/image 0 builtin\n") {
		t.Errorf("lock:\n%s", w.read("ant.lock"))
	}
	// The project has version 1 under the same name, which is another package.
	if _, _, err := w.builtin(add("ant/image@1")); err != nil {
		t.Fatal(err)
	}
	w.write("main.ant", "import \"thumbs\" { thumb }\nimport \"ant/image\" { Image }\nexport let a = thumb()\nexport let b = Image.new(2)\n")
	prog, diags := w.loadBuiltin("main.ant")
	if len(diags) > 0 {
		t.Fatalf("load: %v", diags)
	}
	of := map[string]string{} // the built-in module each module imports
	for _, m := range prog.Modules {
		for _, imp := range m.File.Imports {
			if target := prog.Modules[imp.Module]; target.Builtin {
				of[filepath.Base(m.Path)] = target.File.Path
			}
		}
	}
	if of["thumbs.ant"] != "ant:/ant/image@0.d.ant" || of["main.ant"] != "ant:/ant/image@1.d.ant" {
		t.Errorf("imports: %v", of)
	}
}
