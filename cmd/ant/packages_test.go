package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ant-lang.org/internal/pkg/pkgtest"
)

// packagesWorld makes the repositories of two packages, points https://example.test/ at them
// with git's own settings, gives the command an empty store, and moves to a new directory.
func packagesWorld(t *testing.T, files map[string]string) (repos *pkgtest.Repos, dir string) {
	t.Helper()
	repos = pkgtest.New(t)
	for _, kv := range repos.Env {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	t.Setenv("ANT_STORE", filepath.Join(t.TempDir(), "store"))
	for _, v := range []string{"1.2.0", "1.4.0"} {
		repos.Tag("yaml", v, map[string]string{
			"ant.json": `{ "main": "yaml.ant" }`,
			"yaml.ant": "//! A package of the tests.\n\nvar unused = 1\n\nexport func version(): string { \"" + v + "\" }\n\n" +
				"export func parse(s: string): int {\n  if s == \"\" {\n    panic(\"nothing to parse\")\n  }\n  String.length(s)\n}\n\n" +
				"func secret(): int { 42 }\n",
		})
	}
	repos.Tag("golden", "0.3.0", map[string]string{
		"ant.json":   `{ "main": "golden.ant" }`,
		"golden.ant": "export func same(a: int, b: int): bool { a == b }\n",
	})
	dir, err := filepath.EvalSymlinks(tree(t, files))
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	return repos, dir
}

// antLine runs ant with args and checks its exit status. It returns what it wrote.
func antLine(t *testing.T, status int, args ...string) (out, errOut string) {
	t.Helper()
	var o, e strings.Builder
	if got := run(args, strings.NewReader(""), &o, &e); got != status {
		t.Fatalf("ant %s: status %d, want %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), got, status, o.String(), e.String())
	}
	return o.String(), e.String()
}

// TestPackagesProject follows a project through the commands: ant add writes the project file
// and the lock, ant run, ant check and ant test load the package, and a lock that is out of date
// stops each of them before anything runs.
func TestPackagesProject(t *testing.T) {
	_, dir := packagesWorld(t, map[string]string{
		"main.ant":      "import \"yaml\" Yaml\n\nprintln(\"${Yaml.version()} ${Yaml.parse(Os.args()[0])}\")\n",
		"main_test.ant": "import \"golden\" G\nimport \"yaml\" Yaml\n\ntest \"parse\" {\n  assert(G.same(Yaml.parse(\"abc\"), 3))\n}\n",
	})
	out, errOut := antLine(t, 0, "add", "example.test/yaml@1.2.0")
	if out != "+ example.test/yaml 1.2.0\n" || errOut != "ant: fetching example.test/yaml 1.2.0\n" {
		t.Errorf("ant add: stdout %q, stderr %q", out, errOut)
	}
	out, _ = antLine(t, 0, "add", "example.test/golden", "--dev")
	if out != "+ example.test/golden 0.3.0\n" {
		t.Errorf("ant add --dev: stdout %q", out)
	}
	want := "{\n  \"dependencies\": {\n    \"yaml\": \"example.test/yaml@1.2.0\"\n  },\n  \"devDependencies\": {\n    \"golden\": \"example.test/golden@0.3.0\"\n  }\n}\n"
	if got := read(t, "ant.json"); got != want {
		t.Errorf("ant.json:\n%s", got)
	}

	if out, errOut := antLine(t, 0, "run", "main.ant", "abc"); out != "1.2.0 3\n" || errOut != "" {
		t.Errorf("ant run: stdout %q, stderr %q", out, errOut)
	}
	if out, errOut := antLine(t, 0, "main.ant", "abc"); out != "1.2.0 3\n" || errOut != "" {
		t.Errorf("ant main.ant: stdout %q, stderr %q", out, errOut)
	}
	// A warning in a package is not the program's to fix, so ant check reports none of them.
	if out, errOut := antLine(t, 0, "check", "-strict"); out != "" || errOut != "" {
		t.Errorf("ant check: stdout %q, stderr %q", out, errOut)
	}
	if out, _ := antLine(t, 0, "test"); !strings.Contains(out, "ok") {
		t.Errorf("ant test: %q", out)
	}

	// A frame in a package is named by the package, its version and the file, and not by its
	// place in the store, so a trace reads the same on every machine.
	_, errOut = antLine(t, 1, "run", "main.ant", "")
	if !strings.Contains(errOut, "panic: nothing to parse") || !strings.Contains(errOut, "example.test/yaml@1.2.0/yaml.ant:9:") ||
		strings.Contains(errOut, os.Getenv("ANT_STORE")) {
		t.Errorf("the report of a panic in a package:\n%s", errOut)
	}

	// An error in how a package is used is reported at the program's own line, and a private
	// name of a package is private to a test file of the program too.
	os.WriteFile("bad.ant", []byte("import \"yaml\" Yaml\n\nprintln(Yaml.parse(1))\n"), 0o644)
	if _, errOut := antLine(t, 1, "check", "bad.ant"); !strings.Contains(errOut, "bad.ant:3:") {
		t.Errorf("ant check bad.ant:\n%s", errOut)
	}
	os.WriteFile("private_test.ant", []byte("import \"yaml\" Yaml\n\ntest \"secret\" {\n  assert(Yaml.secret() == 42)\n}\n"), 0o644)
	if _, errOut := antLine(t, 1, "check", "private_test.ant"); !strings.Contains(errOut, "secret is not exported") {
		t.Errorf("ant check private_test.ant:\n%s", errOut)
	}
	os.Remove("bad.ant")
	os.Remove("private_test.ant")

	// On another machine the lock says what to fetch: ant run fetches what the program
	// imports, and ant test what its test files import as well.
	t.Setenv("ANT_STORE", filepath.Join(t.TempDir(), "store"))
	if out, errOut := antLine(t, 0, "run", "main.ant", "abc"); out != "1.2.0 3\n" || errOut != "ant: fetching example.test/yaml 1.2.0\n" {
		t.Errorf("ant run with an empty store: stdout %q, stderr %q", out, errOut)
	}
	if _, errOut := antLine(t, 0, "test"); errOut != "ant: fetching example.test/golden 0.3.0\n" {
		t.Errorf("ant test with a store that lacks the dev dependency: stderr %q", errOut)
	}

	// ant update raises within the line, and the program runs the new version.
	if out, _ := antLine(t, 0, "update"); out != "- example.test/yaml 1.2.0\n+ example.test/yaml 1.4.0\n" {
		t.Errorf("ant update: %q", out)
	}
	if out, _ := antLine(t, 0, "run", "main.ant", "abc"); out != "1.4.0 3\n" {
		t.Errorf("ant run after ant update: %q", out)
	}

	// A requirement changed by hand puts the lock out of date: nothing loads, with status 2,
	// until ant lock selects again.
	os.WriteFile("ant.json", []byte(strings.Replace(read(t, "ant.json"), "yaml@1.4.0", "yaml@1.2.0", 1)), 0o644)
	// A second test file: the lock is reported once, however many files meet it.
	os.WriteFile("other_test.ant", []byte("import \"yaml\" Yaml\n\ntest \"other\" {\n  assert(Yaml.parse(\"\") == 0)\n}\n"), 0o644)
	defer os.Remove("other_test.ant")
	for _, args := range [][]string{{"run", "main.ant", "abc"}, {"check"}, {"test"}, {"test", "-nocheck"}} {
		out, errOut := antLine(t, 2, args...)
		if !strings.Contains(errOut, "ant.lock: the lock is out of date: the requirements changed since it was written; run ant lock") ||
			strings.Contains(out, "1.4.0") {
			t.Errorf("ant %s with a lock out of date:\nstdout: %s\nstderr: %s", strings.Join(args, " "), out, errOut)
		}
		if n := strings.Count(errOut, "the lock is out of date"); n != 1 {
			t.Errorf("ant %s reports the lock %d times", strings.Join(args, " "), n)
		}
	}
	if out, _ := antLine(t, 2, "check", "-json"); !strings.HasPrefix(out, `{"path":"ant.lock","line":0,"column":0,"severity":"error","code":"missing-module",`) {
		t.Errorf("ant check -json with a lock out of date: %s", out)
	}
	if out, _ := antLine(t, 0, "lock"); out != "+ example.test/yaml 1.2.0\n- example.test/yaml 1.4.0\n" {
		t.Errorf("ant lock: %q", out)
	}
	os.Remove("other_test.ant")
	antLine(t, 0, "check")

	// ant remove, and from a directory below: the project file is the nearest above.
	os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	t.Chdir(filepath.Join(dir, "sub"))
	if out, _ := antLine(t, 0, "remove", "golden"); out != "- example.test/golden 0.3.0\n" {
		t.Errorf("ant remove: %q", out)
	}
	t.Chdir(dir)
	if _, errOut := antLine(t, 2, "check", "main_test.ant"); !strings.Contains(errOut, "has no dependency named golden") {
		t.Errorf("ant check after ant remove:\n%s", errOut)
	}
}

// TestPackagesUsage: wrong usage of the four commands is status 2, and any other failure 1.
func TestPackagesUsage(t *testing.T) {
	packagesWorld(t, map[string]string{"main.ant": "println(1)\n"})
	for _, c := range []struct {
		status int
		line   string
		want   string
	}{
		{2, "add", "ant add: ant add takes a package"},
		{2, "add yaml", "is not a package path"},
		{2, "add example.test/yaml@v1.2", "is not a version"},
		{2, "add -x example.test/yaml", "ant add: unknown flag -x\nusage: ant add [--dev] [name:]<path>[@version]...\n"},
		{2, "remove", "ant remove takes the name of a dependency"},
		{2, "remove --dev yaml", "unknown flag --dev"},
		{2, "lock a.ant b.ant", "takes one script at most"},
		{1, "remove yaml", "ant remove: there is no project file"},
		{1, "update", "ant update: there is no project file"},
		{1, "lock", "ant lock: there is no project file"},
		{1, "lock missing.ant", "ant lock: missing.ant cannot be read"},
		{1, "add example.test/nothing", "ant add: cannot list the versions of example.test/nothing"},
		{1, "add example.test/yaml@9.9.9", "ant add: example.test/yaml has no version 9.9.9"},
	} {
		status, out, errOut := antRun(c.line)
		if status != c.status || out != "" || !strings.Contains(errOut, c.want) {
			t.Errorf("ant %s: status %d, stdout %q, stderr %q; want status %d and %q", c.line, status, out, errOut, c.status, c.want)
		}
	}
	// An operand that is empty, as a variable of a shell with nothing in it gives, is no file: it
	// does not stand for the project.
	var out, errOut strings.Builder
	if status := run([]string{"lock", ""}, strings.NewReader(""), &out, &errOut); status != 1 || !strings.Contains(errOut.String(), `ant lock: "" is not a file`) {
		t.Errorf("ant lock \"\": status %d, stderr %q", status, errOut.String())
	}
	if _, err := os.Stat("ant.json"); err == nil {
		t.Errorf("a command that failed made an ant.json")
	}
}

// TestPackagesScript: a script with no project file pins its packages in its imports, runs with
// no lock, and gets one from ant lock file.ant.
func TestPackagesScript(t *testing.T) {
	packagesWorld(t, map[string]string{
		"tool.ant": "#!/usr/bin/env ant\nimport \"example.test/yaml@1.2.0\" Yaml\n\nprintln(Yaml.version())\n",
		"two.ant":  "import \"example.test/yaml@1.4.0\" Yaml\n\nprintln(Yaml.version())\n",
		"bad.ant":  "import \"example.test/yaml@1.2.0\" Yaml\n\nprintln(Yaml.nope())\n",
	})
	if out, errOut := antLine(t, 0, "tool.ant"); out != "1.2.0\n" || errOut != "ant: fetching example.test/yaml 1.2.0\n" {
		t.Errorf("ant tool.ant: stdout %q, stderr %q", out, errOut)
	}
	if out, errOut := antLine(t, 0, "tool.ant"); out != "1.2.0\n" || errOut != "" {
		t.Errorf("ant tool.ant again: stdout %q, stderr %q", out, errOut)
	}
	// Two scripts may pin differently, so ant check checks each as a program of its own.
	_, errOut := antLine(t, 1, "check")
	if !strings.Contains(errOut, "bad.ant:3:") || strings.Contains(errOut, "two.ant") || strings.Contains(errOut, "tool.ant") {
		t.Errorf("ant check of three scripts:\n%s", errOut)
	}
	if out, _ := antLine(t, 0, "lock", "tool.ant"); out != "+ example.test/yaml 1.2.0\n" || !strings.HasPrefix(read(t, "tool.ant.lock"), "# ant lock v1\n# requires ") {
		t.Errorf("ant lock tool.ant: %q", out)
	}
	t.Setenv("ANT_STORE", filepath.Join(t.TempDir(), "store"))
	if out, errOut := antLine(t, 0, "tool.ant"); out != "1.2.0\n" || errOut != "ant: fetching example.test/yaml 1.2.0\n" {
		t.Errorf("ant tool.ant under its lock: stdout %q, stderr %q", out, errOut)
	}
	os.WriteFile("tool.ant", []byte(strings.Replace(read(t, "tool.ant"), "1.2.0", "1.4.0", 1)), 0o644)
	if _, errOut := antLine(t, 2, "tool.ant"); !strings.Contains(errOut, "tool.ant.lock: the lock is out of date") || !strings.Contains(errOut, "run ant lock tool.ant") {
		t.Errorf("ant tool.ant with a lock out of date:\n%s", errOut)
	}
}

// TestPackagesREPL: the REPL reads names through the project file of the current directory, at
// each input, and a package that is loaded keeps its version for the session.
func TestPackagesREPL(t *testing.T) {
	packagesWorld(t, nil)
	antLine(t, 0, "add", "example.test/yaml@1.2.0")
	var out, errOut strings.Builder
	in := strings.Join([]string{
		`import "yaml" Yaml`,
		`Yaml.version()`,
		`import "golden" G`,
		`Yaml.parse("abcd")`,
	}, "\n") + "\n"
	if status := run(nil, strings.NewReader(in), &out, &errOut); status != 0 {
		t.Errorf("status %d", status)
	}
	if !strings.Contains(out.String(), "\"1.2.0\"\n") && !strings.Contains(out.String(), "1.2.0\n") || !strings.Contains(out.String(), "4\n") {
		t.Errorf("stdout:\n%s", out.String())
	}
	if !strings.Contains(errOut.String(), "has no dependency named golden") {
		t.Errorf("stderr:\n%s", errOut.String())
	}
}

// TestPackagesCode: ant code reads a package from the store as the language server does, goes
// to a file of the store, and never fetches.
func TestPackagesCode(t *testing.T) {
	packagesWorld(t, map[string]string{"main.ant": "import \"yaml\" Yaml\n\nprintln(Yaml.version())\n"})
	antLine(t, 0, "add", "example.test/yaml@1.2.0")
	out, errOut := antLine(t, 0, "code", "def", "main.ant:3:14")
	if !strings.Contains(out, filepath.Join("example.test", "yaml@1.2.0-")) || !strings.Contains(out, "yaml.ant:5:") || errOut != "" {
		t.Errorf("ant code def: stdout %q, stderr %q", out, errOut)
	}
	if out, _ := antLine(t, 0, "code", "type", "main.ant:3:14"); !strings.Contains(out, "func version(): string") {
		t.Errorf("ant code type: %q", out)
	}
	if _, errOut := antLine(t, 1, "code", "rename", "main.ant:3:14", "v"); !strings.Contains(errOut, "in the store of packages") {
		t.Errorf("ant code rename of a function of a package: %q", errOut)
	}
	// with an empty store nothing is fetched, and the answer says what is missing
	t.Setenv("ANT_STORE", filepath.Join(t.TempDir(), "store"))
	status, out, errOut := antRun("code def main.ant:3:14")
	if status == 0 || strings.Contains(errOut, "fetching") || !strings.Contains(out+errOut, "ant check") {
		t.Errorf("ant code def with an empty store: status %d, stdout %q, stderr %q", status, out, errOut)
	}
}
