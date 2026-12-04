package loader

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"ant-lang.org/parser"
)

// TestImportForms: a host that gives a program its sources has no store of packages, so a
// relative path works as everywhere, a name or a pinned path is a missing module, and a path in
// none of the four forms is an import error that offers the file beside.
func TestImportForms(t *testing.T) {
	fsys := fstest.MapFS{
		"util.ant":     {Data: []byte("export var x = 1\n")},
		"dir/util.ant": {Data: []byte("export var x = 1\n")},
	}
	cases := []struct{ path, code, msg, help string }{
		{"yaml", "missing-module", "packages cannot be loaded here", ""},
		{"yaml/schema.ant", "missing-module", "packages cannot be loaded here", ""},
		{"github.com/ant-src/yaml@1.2.0", "missing-module", "packages cannot be loaded here", ""},
		{"util.ant", "import", `as "./util.ant"`, `write "./util.ant" for the file beside this one`},
		{"other.ant", "import", `as "./other.ant"`, ""},
		{"github.com/ant-src/yaml", "import", `pinned at a version, as "github.com/ant-src/yaml@1.2.0"`, ""},
		{"github.com/ant-src/yaml@v1.2", "import", "is not a version", ""},
		{"/abs/util.ant", "import", "and not by an absolute one", ""},
		{`C:\util.ant`, "import", "and not by an absolute one", ""},
		{`\\host\util.ant`, "import", "and not by an absolute one", ""},
		{"yaml/a:b.ant", "import", `no \ or :`, ""},
		{`dir\util.ant`, "import", `no \ or :`, ""},
		{"", "import", "an import path is empty", ""},
		{"yaml/../util.ant", "import", "after the name yaml comes a file of the package", ""},
		{"sqlite@1", "import", `"sqlite" is not a package path`, ""},
	}
	for _, c := range cases {
		prog, diags := Load("main.ant", Config{FS: fsys, Mode: parser.Program,
			Sources: map[string]string{"main.ant": "import " + quote(c.path) + " M\nprintln(M.x)\n"}})
		if prog != nil || len(diags) != 1 {
			t.Errorf("import %q: program %v, diagnostics %v", c.path, prog != nil, diags)
			continue
		}
		d := diags[0]
		if string(d.Code) != c.code || !strings.Contains(d.Msg, c.msg) || d.Help != c.help || d.Pos.Line != 1 {
			t.Errorf("import %q: %s at line %d: %s (help %q); want %s with %q and help %q", c.path, d.Code, d.Pos.Line, d.Msg, d.Help, c.code, c.msg, c.help)
		}
	}
	for _, path := range []string{"./util.ant", "./dir/../util.ant", "../util.ant"} {
		root := "main.ant"
		if strings.HasPrefix(path, "../") {
			root = "dir/main.ant"
		}
		if _, diags := Load(root, Config{FS: fsys, Mode: parser.Program,
			Sources: map[string]string{root: "import " + quote(path) + " M\nprintln(M.x)\n"}}); len(diags) > 0 {
			t.Errorf("import %q: %v", path, diags)
		}
	}
}

func quote(s string) string { return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"` }

// TestScanner: the pins of a program are those of its own files, the root and what it imports
// by relative path at any depth, read from the head of each file.
func TestScanner(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	write("tool.ant", "#!/usr/bin/env ant\n// a script\nimport \"example.test/yaml@1.2.0\" Yaml\nimport \"./a.ant\" { a }\nimport \"name\" N\nprintln(a())\nimport \"example.test/late@1.0.0\" L\n")
	write("a.ant", "import \"./b.ant\" { b }\nimport \"./tool.ant\" T\nexport func a(): int { b() }\n")
	write("b.ant", "import \"example.test/yaml@1.2.0/schema.ant\" S\nimport \"example.test/httpx@0.4.1\" H\nexport func b(): int { 1 }\n")
	write("plain.ant", "import \"./plain2.ant\" P\n")
	write("plain2.ant", "syntax error (\n")
	s := NewScanner(Config{Mode: parser.Program})
	var got []string
	for _, pin := range s.Pins(filepath.Join(dir, "tool.ant")) {
		got = append(got, filepath.Base(pin.File)+":"+strings.TrimPrefix(pin.Req.String(), "example.test/"))
		if pin.Pos.Line == 0 {
			t.Errorf("the pin %s has no place", pin.Req)
		}
	}
	if want := "tool.ant:yaml@1.2.0 b.ant:yaml@1.2.0 b.ant:httpx@0.4.1"; strings.Join(got, " ") != want {
		t.Errorf("pins: %v, want %s", got, want)
	}
	if pins := s.Pins(filepath.Join(dir, "plain.ant")); len(pins) != 0 {
		t.Errorf("pins of a program that pins nothing: %v", pins)
	}
}
