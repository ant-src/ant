package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ant-lang.org/internal/pkg"
)

// vendorTree is the directory of a tree in a project's ant.vendor, as the store names it.
func vendorTree(t *testing.T, path, version string, files map[string]string) string {
	t.Helper()
	digits, err := pkg.HashHex(treeHash(files))
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(pkg.VendorName, filepath.FromSlash(path)+"@"+version+"-"+digits)
}

// TestVendor follows a project's ant.vendor through ant vendor and the commands that load a
// program (packages.md section 10).
func TestVendor(t *testing.T) {
	repos, dir := packagesWorld(t, map[string]string{
		"main.ant":      "import \"yaml\" Yaml\n\nprintln(Yaml.version())\n",
		"main_test.ant": "import \"golden\" G\n\ntest \"same\" {\n  assert(G.same(1, 1))\n}\n",
	})
	repos.Tag("ugly", "1.0.0", map[string]string{"ant.json": `{ "main": "ugly.ant" }`, "ugly.ant": "export   let x = 1\n", ".gitattributes": "* text=auto\n"})
	antLine(t, 0, "add", "example.test/yaml@1.2.0")
	out, errOut := antLine(t, 0, "vendor")
	if out != "+ example.test/yaml 1.2.0\n" || errOut != "" {
		t.Errorf("ant vendor: stdout %q, stderr %q", out, errOut)
	}
	trees, _ := filepath.Glob(filepath.Join(pkg.VendorName, "example.test", "yaml@1.2.0-*"))
	if len(trees) != 1 {
		t.Fatalf("ant.vendor holds %v", trees)
	}
	yaml := trees[0]
	if got := read(t, filepath.Join(pkg.VendorName, ".gitattributes")); got != "* -text -filter -ident -working-tree-encoding\n" {
		t.Errorf(".gitattributes: %q", got)
	}
	if info, err := os.Stat(filepath.Join(yaml, "yaml.ant")); err != nil || info.Mode().Perm()&0o200 == 0 {
		t.Errorf("a vendored file is writable: %v", err)
	}
	if out, errOut := antLine(t, 0, "vendor"); out != "" || errOut != "" {
		t.Errorf("a second ant vendor: stdout %q, stderr %q", out, errOut)
	}

	// With ant.vendor, a program loads with an empty store, and nothing is fetched.
	full := os.Getenv("ANT_STORE")
	t.Setenv("ANT_STORE", filepath.Join(t.TempDir(), "empty"))
	if out, errOut := antLine(t, 0, "run", "main.ant"); out != "1.2.0\n" || errOut != "" {
		t.Errorf("ant run from ant.vendor: stdout %q, stderr %q", out, errOut)
	}
	if _, err := os.Stat(os.Getenv("ANT_STORE")); !os.IsNotExist(err) {
		t.Errorf("the store was made: %v", err)
	}
	// A vendored file as a root reads through the project, and the commands change nothing
	// in a tree of ant.vendor.
	antLine(t, 0, "check", filepath.Join(yaml, "yaml.ant"))
	t.Chdir(yaml)
	if _, errOut := antLine(t, 1, "add", "example.test/golden"); !strings.Contains(errOut, "in a tree of ant.vendor") {
		t.Errorf("ant add in a tree of ant.vendor: %q", errOut)
	}
	t.Chdir(dir)
	t.Setenv("ANT_STORE", full)

	// A tree that was changed, or that holds another file, is written again, and what a killed
	// run left in tmp is removed. A file of the directory that is no tree is kept.
	os.WriteFile(filepath.Join(yaml, "yaml.ant"), []byte("changed"), 0o666)
	os.MkdirAll(filepath.Join(pkg.VendorName, "tmp", "123"), 0o777)
	os.WriteFile(filepath.Join(pkg.VendorName, "README"), []byte("kept"), 0o666)
	if out, _ := antLine(t, 0, "vendor"); out != "+ example.test/yaml 1.2.0\n" {
		t.Errorf("ant vendor after an edit: %q", out)
	}
	os.WriteFile(filepath.Join(yaml, ".DS_Store"), nil, 0o666)
	if out, _ := antLine(t, 0, "vendor"); out != "+ example.test/yaml 1.2.0\n" {
		t.Errorf("ant vendor with another file: %q", out)
	}
	if _, err := os.Stat(filepath.Join(pkg.VendorName, "tmp")); !os.IsNotExist(err) {
		t.Errorf("tmp is left: %v", err)
	}

	// A command that writes the lock says what ant.vendor lacks, and a program that needs it
	// does not load until ant vendor runs.
	_, errOut = antLine(t, 0, "add", "--dev", "example.test/golden")
	if !strings.Contains(errOut, "ant: ant.vendor lacks example.test/golden 0.3.0: run ant vendor\n") {
		t.Errorf("ant add: stderr %q", errOut)
	}
	if _, errOut := antLine(t, 2, "test"); !strings.Contains(errOut, "example.test/golden 0.3.0 is not in ant.vendor") || !strings.Contains(errOut, "run ant vendor") {
		t.Errorf("ant test: stderr %q", errOut)
	}
	if out, _ := antLine(t, 0, "vendor"); out != "+ example.test/golden 0.3.0\n" {
		t.Errorf("ant vendor: %q", out)
	}
	antLine(t, 0, "test")

	// The walks of ant fmt and ant check pass over ant.vendor, and a tree that git or Go reads
	// a file of gets a warning.
	antLine(t, 0, "add", "example.test/ugly")
	if _, errOut := antLine(t, 0, "vendor"); !strings.Contains(errOut, "ant: warning: example.test/ugly 1.0.0 holds .gitattributes") {
		t.Errorf("ant vendor of a tree with .gitattributes: stderr %q", errOut)
	}
	if out, _ := antLine(t, 0, "fmt", "--check", "."); out != "" {
		t.Errorf("ant fmt --check . lists %q", out)
	}
	if out, _ := antLine(t, 1, "fmt", "--check", pkg.VendorName); !strings.Contains(out, "ugly.ant") {
		t.Errorf("ant fmt --check ant.vendor lists %q", out)
	}

	// A tree that no line names is removed, and with no dependencies nothing of ant.vendor is
	// left but the files that are not trees.
	if out, _ := antLine(t, 0, "remove", "golden", "ugly"); out != "- example.test/golden 0.3.0\n- example.test/ugly 1.0.0\n" {
		t.Errorf("ant remove: %q", out)
	}
	if out, _ := antLine(t, 0, "vendor"); out != "- example.test/golden 0.3.0\n- example.test/ugly 1.0.0\n" {
		t.Errorf("ant vendor after ant remove: %q", out)
	}
	antLine(t, 0, "remove", "yaml")
	if out, _ := antLine(t, 0, "vendor"); out != "- example.test/yaml 1.2.0\n" {
		t.Errorf("ant vendor with no dependencies: %q", out)
	}
	entries, _ := os.ReadDir(pkg.VendorName)
	if len(entries) != 1 || entries[0].Name() != "README" {
		t.Errorf("ant.vendor holds %v", entries)
	}
}

// TestRunVendored runs a package that was published with an ant.vendor: its packages come from
// there, and only the package itself is fetched.
func TestRunVendored(t *testing.T) {
	repos, _ := packagesWorld(t, nil)
	dep := map[string]string{"ant.json": `{ "main": "dep.ant" }`, "dep.ant": "export func v(): string { \"vendored\" }\n"}
	files := map[string]string{
		"ant.json": `{ "bin": { "tool": "tool.ant" }, "dependencies": { "dep": "example.test/dep@1.0.0" } }`,
		"ant.lock": "# ant lock v1\n",
		"tool.ant": "import \"dep\" Dep\n\nprintln(Dep.v())\n",
	}
	for name, text := range dep {
		files[filepath.ToSlash(filepath.Join(vendorTree(t, "example.test/dep", "1.0.0", dep), name))] = text
	}
	files["ant.lock"] = lockOf(t, "example.test/dep", "1.0.0", treeHash(dep))
	repos.Tag("tool", "1.0.0", files)
	out, errOut := antLine(t, 0, "run", "example.test/tool@1.0.0")
	if out != "vendored\n" || errOut != "ant: fetching example.test/tool 1.0.0\n" {
		t.Errorf("ant run tool@1.0.0: stdout %q, stderr %q", out, errOut)
	}
}

// lockOf is the lock of a project that requires one package at a version, with its hash.
func lockOf(t *testing.T, path, version, hash string) string {
	t.Helper()
	req := pkg.Requirement{Path: path, Version: version}
	return string(pkg.FormatLock(pkg.Digest([]pkg.Requirement{req}), []pkg.Locked{{Path: path, Version: version, Hash: hash}}))
}

// TestVendorLinked: ant.vendor may be a link, and ant vendor then removes the trees that no line
// names in what it links to, and keeps the link. A directory that the run did not empty stays.
func TestVendorLinked(t *testing.T) {
	_, _ = packagesWorld(t, map[string]string{"main.ant": "import \"yaml\" Yaml\n\nprintln(Yaml.version())\n"})
	target := t.TempDir()
	if err := os.Symlink(target, pkg.VendorName); err != nil {
		t.Skip(err)
	}
	os.Mkdir(filepath.Join(target, "mine"), 0o777)
	antLine(t, 0, "add", "example.test/yaml@1.2.0")
	if out, _ := antLine(t, 0, "vendor"); out != "+ example.test/yaml 1.2.0\n" {
		t.Errorf("first ant vendor: %q", out)
	}
	antLine(t, 0, "add", "example.test/yaml@1.4.0")
	if out, _ := antLine(t, 0, "vendor"); out != "- example.test/yaml 1.2.0\n+ example.test/yaml 1.4.0\n" {
		t.Errorf("ant vendor after a raise: %q", out)
	}
	antLine(t, 0, "remove", "yaml")
	if out, _ := antLine(t, 0, "vendor"); out != "- example.test/yaml 1.4.0\n" {
		t.Errorf("ant vendor with no dependencies: %q", out)
	}
	entries, _ := os.ReadDir(target)
	if len(entries) != 1 || entries[0].Name() != "mine" {
		t.Errorf("the link's directory holds %v, want only mine", entries)
	}
	if info, err := os.Lstat(pkg.VendorName); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link is gone: %v", err)
	}
}

// TestVendorAttributesLink: an ant.vendor/.gitattributes that is a link is replaced by a file,
// and what it links to is not written.
func TestVendorAttributesLink(t *testing.T) {
	_, _ = packagesWorld(t, map[string]string{"main.ant": "import \"yaml\" Yaml\n\nprintln(Yaml.version())\n"})
	victim := filepath.Join(t.TempDir(), "victim")
	os.WriteFile(victim, []byte("keep\n"), 0o644)
	os.Mkdir(pkg.VendorName, 0o777)
	attributes := filepath.Join(pkg.VendorName, ".gitattributes")
	if err := os.Symlink(victim, attributes); err != nil {
		t.Skip(err)
	}
	antLine(t, 0, "add", "example.test/yaml@1.2.0")
	antLine(t, 0, "vendor")
	if got := read(t, victim); got != "keep\n" {
		t.Errorf("the link's target was written: %q", got)
	}
	if info, err := os.Lstat(attributes); err != nil || !info.Mode().IsRegular() {
		t.Errorf(".gitattributes is not a regular file: %v", err)
	}
	if got := read(t, attributes); got != "* -text -filter -ident -working-tree-encoding\n" {
		t.Errorf(".gitattributes holds %q", got)
	}
}
