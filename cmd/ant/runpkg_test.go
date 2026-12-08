package main

import (
	"crypto/sha256"
	"os"
	"strings"
	"testing"

	"ant-lang.org/internal/pkg"
	"ant-lang.org/internal/pkg/pkgtest"
)

// treeHash is the hash of a package's files, as a fetch of them gives it (packages.md section 9).
func treeHash(files map[string]string) string {
	sums := map[string][sha256.Size]byte{}
	for p, text := range files {
		sums[p] = sha256.Sum256([]byte(text))
	}
	return pkg.Hash(sums)
}

// TestRunPackage runs commands of packages with ant run path@version (packages.md section 11),
// from a directory whose own ant.json is malformed: the current directory's project is not read.
func TestRunPackage(t *testing.T) {
	repos, _ := packagesWorld(t, map[string]string{"ant.json": "{ not json"})
	dep := func(v string) map[string]string {
		return map[string]string{"ant.json": `{ "main": "dep.ant" }`, "dep.ant": "export func v(): string { \"" + v + "\" }\n"}
	}
	repos.Tag("dep", "1.0.0", dep("1.0.0"))
	repos.Tag("dep", "1.1.0", dep("1.1.0"))
	serve := func(cli string, lock bool) map[string]string {
		files := map[string]string{
			"ant.json": `{ "main": "lib.ant", "bin": { "serve": "cli.ant" }, "dependencies": { "dep": "example.test/dep@1.0.0" } }`,
			"lib.ant":  "export let x = 1\n",
			"cli.ant":  cli,
		}
		if lock {
			// The lock names dep 1.1.0, above the 1.0.0 that selection gives: a run that reads
			// it prints 1.1.0.
			files["ant.lock"] = pkgtest.Lock([]pkg.Requirement{{Path: "example.test/dep", Version: "1.0.0"}},
				pkg.Locked{Path: "example.test/dep", Version: "1.1.0", Hash: treeHash(dep("1.1.0"))})
		}
		return files
	}
	cli := "import \"dep\" Dep\n\nprintln(Dep.v())\nprintln(Os.program())\nfor a in Os.args() {\n  println(a)\n}\n"
	repos.Tag("serve", "1.0.0", serve(cli, true))
	repos.Tag("serve", "1.1.0", serve(cli, false))
	repos.Tag("serve", "2.0.0-rc.1", serve("println(\"rc\")\n", false))
	repos.Tag("tools", "1.0.0", map[string]string{"ant.json": `{ "bin": { "b": "b.ant", "a": "a.ant" } }`, "a.ant": "println(\"a\")\n", "b.ant": "println(\"b\")\n"})
	repos.Tag("lib", "1.0.0", map[string]string{"ant.json": `{ "main": "lib.ant" }`, "lib.ant": "export let x = 1\n"})

	// Its one command, with the package's own lock, and the arguments after it.
	out, errOut := antLine(t, 0, "run", "example.test/serve@1.0.0", "a", "b")
	if out != "1.1.0\nexample.test/serve@1.0.0\na\nb\n" {
		t.Errorf("ant run serve@1.0.0: stdout %q", out)
	}
	if !strings.Contains(errOut, "ant: fetching example.test/serve 1.0.0\n") {
		t.Errorf("ant run serve@1.0.0: stderr %q", errOut)
	}
	// From the store the second time.
	if _, errOut := antLine(t, 0, "run", "example.test/serve@1.0.0"); errOut != "" {
		t.Errorf("a second run: stderr %q", errOut)
	}
	// A file by its path, and a package with no lock, which selects.
	if out, _ := antLine(t, 0, "run", "example.test/serve@1.1.0/cli.ant"); out != "1.0.0\nexample.test/serve@1.1.0/cli.ant\n" {
		t.Errorf("ant run serve@1.1.0/cli.ant: stdout %q", out)
	}
	// latest is the highest release, not the prerelease.
	if out, _ := antLine(t, 0, "run", "example.test/serve@latest"); out != "1.0.0\nexample.test/serve@latest\n" {
		t.Errorf("ant run serve@latest: stdout %q", out)
	}
	if out, _ := antLine(t, 0, "run", "example.test/tools@latest/b.ant"); out != "b\n" {
		t.Errorf("ant run tools@latest/b.ant: stdout %q", out)
	}

	fails := func(want string, args ...string) {
		t.Helper()
		if _, errOut := antLine(t, 2, args...); !strings.Contains(errOut, want) {
			t.Errorf("ant %s: stderr %q, want %q", strings.Join(args, " "), errOut, want)
		}
	}
	fails("example.test/tools@1.0.0 has 2 commands; run one by its file:\n  a: ant run example.test/tools@1.0.0/a.ant\n  b: ant run example.test/tools@1.0.0/b.ant\n", "run", "example.test/tools@1.0.0")
	fails("example.test/lib@1.0.0 has no command: its ant.json has no bin, and its main, lib.ant, is a library", "run", "example.test/lib@1.0.0")
	fails("example.test/serve@1.0.0 holds no file nope.ant", "run", "example.test/serve@1.0.0/nope.ant")
	fails(`"v1.0.0" is not a version`, "run", "example.test/serve@v1.0.0")
	fails("example.test/serve names a package and no version: run example.test/serve@latest", "run", "example.test/serve")
	fails("the repository has no tag v9.9.9", "run", "example.test/serve@9.9.9")
	fails("example.test/serve@1.0.0 names a package: run it with ant run example.test/serve@1.0.0", "example.test/serve@1.0.0")

	// A tag that moved: with two trees of the version in the store, the version is fetched
	// again, what the server serves now runs, and a warning names the hashes.
	dir := os.Getenv("ANT_STORE")
	pkgtest.Fill(t, dir, "example.test/serve", "1.0.0", serve("println(\"old\")\n", true))
	repos.Tag("serve", "1.0.0", serve("println(\"moved\")\n", true))
	out, errOut = antLine(t, 0, "run", "example.test/serve@1.0.0")
	if out != "moved\n" || !strings.Contains(errOut, "ant: warning: the tag of example.test/serve 1.0.0 was moved") {
		t.Errorf("a moved tag: stdout %q, stderr %q", out, errOut)
	}
}
