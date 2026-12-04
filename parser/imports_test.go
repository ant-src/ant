package parser

import (
	"reflect"
	"testing"
)

func TestImportPaths(t *testing.T) {
	src := "#!/usr/bin/env ant\n//! doc\n\n// a comment\nimport \"./a.ant\" A\nimport \"yaml\" {\n  parse,\n  dump: write,\n}\n" +
		"/* block */ import \"github.com/a/b@1.2.0/x.ant\" { x }\nimport \"./last.ant\" Last\n\nvar s = \"import\"\nimport \"./late.ant\" Late\n"
	var got []string
	for _, ip := range ImportPaths(src) {
		got = append(got, ip.Path)
	}
	want := []string{"./a.ant", "yaml", "github.com/a/b@1.2.0/x.ant", "./last.ant"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ImportPaths = %q, want %q", got, want)
	}
	if ips := ImportPaths(src); ips[0].Pos.Line != 5 || ips[0].Pos.Col != 1 || ips[1].Pos.Line != 6 {
		t.Errorf("positions = %+v", ips)
	}
	f, err := Parse("x.ant", src[:len(src)-len("import \"./late.ant\" Late\n")], Program)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Imports) != len(want) {
		t.Errorf("the parser reads %d imports", len(f.Imports))
	}
	for i, imp := range f.Imports {
		if imp.Path != want[i] || imp.Pos != ImportPaths(src)[i].Pos {
			t.Errorf("import %d: %q at %v, ImportPaths has %q at %v", i, imp.Path, imp.Pos, want[i], ImportPaths(src)[i].Pos)
		}
	}
	for _, src := range []string{"", "println(1)\n", "import", "import \"x", "import \"./a.ant\" {", "\xff\xfe", "import \"${x}\" A\n"} {
		ImportPaths(src) // nothing to find, and nothing panics
	}
	if got := ImportPaths("import \"./a.ant\" A\nprintln(\"unterminated\n"); len(got) != 1 {
		t.Errorf("an error after the imports loses them: %v", got)
	}
}
