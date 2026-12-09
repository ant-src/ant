package lsp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ant-lang.org/internal/pkg"
	"ant-lang.org/internal/pkg/pkgtest"
	"ant-lang.org/internal/pkg/project"
	"ant-lang.org/internal/pkg/store"
)

const yamlSource = `//! A package of the tests.

var unused = 1

// version says which version this is.
export func version(): string { "1.2.0" }

func secret(): int { 42 }
`

// startPackages runs a server that reads packages from a store filled in advance, as ant lsp
// reads them: without fetching. The workspace is a project that requires yaml, and golden for
// its tests.
func startPackages(t *testing.T, files map[string]string) (c *client, storeDir, lock string) {
	t.Helper()
	storeDir = filepath.Join(t.TempDir(), "store")
	yaml := pkgtest.Fill(t, storeDir, "example.test/yaml", "1.2.0", map[string]string{
		"ant.json": `{ "main": "yaml.ant" }`, "yaml.ant": yamlSource, "schema.ant": "export func kind(): string { \"schema\" }\n"})
	golden := pkgtest.Fill(t, storeDir, "example.test/golden", "0.3.0", map[string]string{
		"ant.json": `{ "main": "golden.ant" }`, "golden.ant": "export func same(a: int, b: int): bool { a == b }\n"})
	reqs := []pkg.Requirement{{Path: "example.test/yaml", Version: "1.2.0"}, {Path: "example.test/golden", Version: "0.3.0"}}
	lock = pkgtest.Lock(reqs, pkg.Locked{Path: "example.test/yaml", Version: "1.2.0", Hash: yaml},
		pkg.Locked{Path: "example.test/golden", Version: "0.3.0", Hash: golden})
	all := map[string]string{
		"ant.json": `{ "dependencies": { "yaml": "example.test/yaml@1.2.0" }, "devDependencies": { "golden": "example.test/golden@0.3.0" } }`,
		"ant.lock": lock,
	}
	for name, text := range files {
		all[name] = text
	}
	ps := project.New(store.New(storeDir)).Offline()
	return startWith(t, all, ClientCapabilities{}, WithPackages(ps, ps.Reset)), storeDir, lock
}

// TestPackages: the server resolves a name through the project file, goes to a file of the
// store, completes the names of the project file, and refuses to rename what a package declares.
func TestPackages(t *testing.T) {
	c, storeDir, _ := startPackages(t, map[string]string{"util.ant": "export var u = 1\n", "lib/geo.ant": "export var g = 1\n"})
	src := "import \"yaml\" Yaml\nimport \"yaml/schema.ant\" { kind }\n\nprintln(Yaml.version() + kind())\n"
	uri := c.open("main.ant", src)
	if ds := c.diagnostics(uri); len(ds) != 0 {
		t.Fatalf("diagnostics: %+v", ds)
	}
	var hover Hover
	c.call("textDocument/hover", c.pos(uri, at(src, "version", 1, 1)), &hover)
	if !strings.Contains(hover.Contents.Value, "func version(): string") || !strings.Contains(hover.Contents.Value, "version says which version this is") {
		t.Errorf("hover: %q", hover.Contents.Value)
	}
	var locs []Location
	c.call("textDocument/definition", c.pos(uri, at(src, "version", 1, 1)), &locs)
	real, _ := filepath.EvalSymlinks(storeDir)
	if len(locs) != 1 || !strings.HasPrefix(uriPath(locs[0].URI), real) || !strings.HasSuffix(locs[0].URI, "/yaml.ant") || locs[0].Range.Start.Line != 5 {
		t.Errorf("definition: %+v", locs)
	}

	// what a package declares is not the program's to rename; the name an import gives it is
	if err := c.call("textDocument/rename", RenameParams{TextDocumentPositionParams: c.pos(uri, at(src, "version", 1, 1)), NewName: "v"}, nil); err == nil ||
		!strings.Contains(err.Message, "a file of the package example.test/yaml in the store of packages") {
		t.Errorf("rename of a function of a package: %v", err)
	}
	if err := c.call("textDocument/prepareRename", c.pos(uri, at(src, "kind", 2, 1)), nil); err == nil || !strings.Contains(err.Message, "in the store of packages") {
		t.Errorf("prepareRename of a function of a package: %v", err)
	}
	var edit WorkspaceEdit
	if err := c.call("textDocument/rename", RenameParams{TextDocumentPositionParams: c.pos(uri, at(src, "Yaml", 2, 1)), NewName: "Y"}, &edit); err != nil || len(edit.Changes[uri]) != 2 {
		t.Errorf("rename of the namespace an import binds: %v, %+v", err, edit.Changes)
	}

	// an import path: ./ and ../, the files beside from ./, and the names of the project file
	labels := func(name, src, needle string) map[string]CompletionItem {
		t.Helper()
		u := c.open(name, src)
		var list CompletionList
		c.call("textDocument/completion", CompletionParams{TextDocumentPositionParams: c.pos(u, at(src, needle, 1, len(needle)))}, &list)
		out := map[string]CompletionItem{}
		for _, it := range list.Items {
			out[it.Label] = it
		}
		c.notify("textDocument/didClose", DidCloseTextDocumentParams{TextDocument: TextDocumentIdentifier{URI: u}})
		return out
	}
	got := labels("other.ant", "import \"\n", "\"")
	for _, want := range []string{"./", "../", "./util.ant", "./lib/", "yaml"} {
		if _, ok := got[want]; !ok {
			t.Errorf("an empty import path does not offer %s: %v", want, keysOf(got))
		}
	}
	if _, ok := got["golden"]; ok {
		t.Errorf("a dev dependency is offered outside a test file")
	}
	if _, ok := got["util.ant"]; ok {
		t.Errorf("a file beside is offered without ./")
	}
	if it := got["yaml"]; it.Kind != ItemModule || it.Detail != "example.test/yaml@1.2.0" {
		t.Errorf("the item of a dependency: %+v", it)
	}
	if got := labels("some_test.ant", "import \"go\n", "\"go"); got["golden"].TextEdit == nil || got["golden"].TextEdit.NewText != "golden" {
		t.Errorf("a test file is not offered its dev dependency: %v", keysOf(got))
	}
	if got := labels("other.ant", "import \"./li\n", "./li"); got["lib/"].Label == "" || got["yaml"].Label != "" {
		t.Errorf("after ./: %v", keysOf(got))
	}

	// a private name of a package is not offered to a test file of the program
	test := "import \"yaml\" { }\n"
	u := c.open("names_test.ant", test)
	var list CompletionList
	c.call("textDocument/completion", CompletionParams{TextDocumentPositionParams: c.pos(u, at(test, "{ ", 1, 2))}, &list)
	var names []string
	for _, it := range list.Items {
		names = append(names, it.Label)
	}
	if strings.Join(names, " ") != "version" {
		t.Errorf("the names of a package between an import's braces: %v", names)
	}
}

func keysOf(m map[string]CompletionItem) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestPackagesFaults: the server never fetches, and shows what is wrong with the project at each
// import of a package, since a diagnostic about an ant.json or a lock would not be seen. A file
// of the store that is opened gets no diagnostics.
func TestPackagesFaults(t *testing.T) {
	c, storeDir, lock := startPackages(t, nil)
	src := "import \"yaml\" Yaml\nimport \"./util.ant\" { u }\nimport \"yaml/schema.ant\" { kind }\n\nprintln(Yaml.version() + kind() + String.from(u))\n"
	os.WriteFile(filepath.Join(c.workdir, "util.ant"), []byte("export var u = 1\n"), 0o644)
	uri := c.open("main.ant", src)
	if ds := c.diagnostics(uri); len(ds) != 0 {
		t.Fatalf("diagnostics: %+v", ds)
	}
	atImports := func(what string, texts ...string) {
		t.Helper()
		ds := c.diagnostics(uri)
		var lines []int
		for _, d := range ds {
			if d.Code != "missing-module" {
				continue
			}
			lines = append(lines, d.Range.Start.Line)
			for _, text := range texts {
				if !strings.Contains(d.Message, text) {
					t.Errorf("%s: the diagnostic lacks %q: %s", what, text, d.Message)
				}
			}
		}
		if len(lines) != 2 || lines[0] != 0 || lines[1] != 2 {
			t.Errorf("%s: diagnostics at lines %v, want one at each import of a package: %+v", what, lines, ds)
		}
	}
	changed := func(name string) {
		c.notify("workspace/didChangeWatchedFiles", map[string]any{"changes": []map[string]any{{"uri": c.uri(name), "type": 2}}})
	}

	// the lock is out of date: the project file changed on disk
	lockFile := filepath.Join(c.workdir, "ant.lock")
	lines := strings.SplitAfter(lock, "\n")
	lines[1] = "# requires " + strings.Repeat("0", 64) + "\n"
	os.WriteFile(lockFile, []byte(strings.Join(lines, "")), 0o644)
	changed("ant.lock")
	atImports("a lock out of date", "ant.lock: the lock is out of date", "ant lock")
	os.WriteFile(lockFile, []byte(lock), 0o644)
	changed("ant.lock")
	if ds := c.diagnostics(uri); len(ds) != 0 {
		t.Fatalf("diagnostics after the lock was written again: %+v", ds)
	}

	// a file of the store, opened: nothing is reported for it, though it has a warning
	yaml, _ := filepath.Glob(filepath.Join(storeDir, "example.test", "yaml@1.2.0-*", "yaml.ant"))
	if len(yaml) != 1 {
		t.Fatalf("the store: %v", yaml)
	}
	stored := fileURI(yaml[0])
	c.notify("textDocument/didOpen", DidOpenTextDocumentParams{TextDocument: TextDocumentItem{URI: stored, LanguageID: "ant", Version: 1, Text: yamlSource + "var broken: int = \"\"\n"}})
	if ds := c.diagnostics(stored); len(ds) != 0 {
		t.Errorf("diagnostics of a file of the store: %+v", ds)
	}
	c.notify("textDocument/didClose", DidCloseTextDocumentParams{TextDocument: TextDocumentIdentifier{URI: stored}})

	// the store lacks the package: nothing is fetched, and the message names ant check
	for _, dir := range yaml {
		tree := filepath.Dir(dir)
		filepath.Walk(tree, func(p string, info os.FileInfo, err error) error {
			if err == nil {
				os.Chmod(p, 0o777)
			}
			return nil
		})
		os.RemoveAll(tree)
	}
	changed("ant.lock")
	atImports("a package the store lacks", "example.test/yaml 1.2.0 is not in the store of packages", "ant check")
}

// TestInternalInterface: an export of a file of the project may not name an interface of an
// internal file, read from the directory of the project file, also for a file the editor has
// open, whose path may differ from its real one by a link: the temporary directory on macOS.
func TestInternalInterface(t *testing.T) {
	area := "export interface Sized {\n  size(s: Self): int\n}\n"
	c, _, _ := startPackages(t, map[string]string{"lib/internal/area.ant": area})
	c.open("lib/internal/area.ant", area)
	uri := c.open("lib/sized.ant", "import \"./internal/area.ant\" { Sized }\n\nexport func size(s: Sized): int { s.size() }\n")
	ds := c.diagnostics(uri)
	if len(ds) != 1 || !strings.Contains(ds[0].Message, "names the interface Sized of the internal file") {
		t.Errorf("diagnostics: %+v", ds)
	}
}

// TestOpenPackages: with WithOpenPackages, a program imports packages from an ant.vendor whose
// files, with the project file and the lock, are open documents, as the online editor opens
// them; the disk holds none of them, and none of them is analyzed on its own.
func TestOpenPackages(t *testing.T) {
	c := startWith(t, nil, ClientCapabilities{}, WithOpenPackages())
	root := filepath.Join("..", "..", "testdata", "vendored")
	var main string
	filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Base(path) == ".gitattributes" {
			return err
		}
		data, _ := os.ReadFile(path)
		rel, _ := filepath.Rel(root, path)
		if rel == filepath.Join("app", "main.ant") {
			main = string(data)
			return nil
		}
		c.open(filepath.ToSlash(rel), string(data))
		return nil
	})
	uri := c.open("app/main.ant", main)
	if ds := c.diagnostics(uri); len(ds) != 0 {
		t.Fatalf("diagnostics: %+v", ds)
	}
	var hover Hover
	c.call("textDocument/hover", c.pos(uri, at(main, "hello", 1, 1)), &hover)
	if !strings.Contains(hover.Contents.Value, "func hello(name: string): string") {
		t.Errorf("hover: %q", hover.Contents.Value)
	}
	for _, m := range c.received {
		if strings.HasSuffix(m.URI, "/ant.json") || strings.HasSuffix(m.URI, "/ant.lock") || strings.Contains(m.URI, "/ant.vendor/") {
			t.Errorf("diagnostics published for %s", m.URI)
		}
	}

	// The names of the project file complete an import, read from the open ant.json.
	src := "import \"gr\n"
	u := c.open("app/x.ant", src)
	var list CompletionList
	c.call("textDocument/completion", CompletionParams{TextDocumentPositionParams: c.pos(u, at(src, "gr", 1, 2))}, &list)
	found := false
	for _, it := range list.Items {
		found = found || it.Label == "greet"
	}
	if !found {
		t.Errorf("completion of an import does not offer greet: %+v", list.Items)
	}

	// Without the ant.vendor, the import says to run ant vendor.
	c2 := startWith(t, nil, ClientCapabilities{}, WithOpenPackages())
	for _, name := range []string{"ant.json", "ant.lock"} {
		data, _ := os.ReadFile(filepath.Join(root, "app", name))
		c2.open("app/"+name, string(data))
	}
	uri = c2.open("app/main.ant", main)
	if ds := c2.diagnostics(uri); len(ds) != 1 || !strings.Contains(ds[0].Message, "run ant vendor") {
		t.Errorf("no ant.vendor: %+v", ds)
	}
}

// TestVendorWithoutProject: a file under a directory named ant.vendor is a file of a package only
// when a project file lies beside that directory; otherwise it is analyzed as any file.
func TestVendorWithoutProject(t *testing.T) {
	c := startWith(t, nil, ClientCapabilities{}, WithOpenPackages())
	uri := c.open("notes/ant.vendor/bad.ant", "var x: int = \"s\"\n")
	if ds := c.diagnostics(uri); len(ds) != 1 {
		t.Errorf("diagnostics: %+v, want one", ds)
	}
}

// TestOpenPackagesAtRoot: the online editor opens a folder at the root, /ant.json and
// /ant.vendor/…. Its vendored files are not analyzed on their own, and completion offers none of
// their names as a relative import.
func TestOpenPackagesAtRoot(t *testing.T) {
	c := startWith(t, nil, ClientCapabilities{}, WithOpenPackages())
	root := filepath.Join("..", "..", "testdata", "vendored", "app")
	open := func(rel, text string) string {
		uri := "file:///" + rel
		c.notify("textDocument/didOpen", DidOpenTextDocumentParams{TextDocument: TextDocumentItem{URI: uri, LanguageID: "ant", Version: 1, Text: text}})
		return uri
	}
	filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Base(path) == ".gitattributes" || filepath.Base(path) == "main.ant" {
			return err
		}
		data, _ := os.ReadFile(path)
		rel, _ := filepath.Rel(root, path)
		open(filepath.ToSlash(rel), string(data))
		return nil
	})
	src := "import \"greet\" Greet\n\nprintln(Greet.hello(\"x\"))\ngre\n"
	uri := open("main.ant", src)
	if ds := c.diagnostics(uri); len(ds) != 1 {
		t.Fatalf("diagnostics of main.ant: %+v, want the one for gre", ds)
	}
	for _, m := range c.received {
		if strings.Contains(m.URI, "/ant.vendor/") {
			t.Errorf("diagnostics published for %s", m.URI)
		}
	}
	var list CompletionList
	c.call("textDocument/completion", CompletionParams{TextDocumentPositionParams: c.pos(uri, at(src, "gre\n", 1, 3))}, &list)
	for _, it := range list.Items {
		if it.Detail != "" && strings.Contains(it.Detail, pkg.VendorName) || strings.Contains(fmt.Sprint(it.AdditionalTextEdits), pkg.VendorName) {
			t.Errorf("completion offers a name of ant.vendor: %+v", it)
		}
	}
}
