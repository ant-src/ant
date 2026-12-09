package pkg

import (
	"strings"
	"testing"
)

// TestBuiltinForms reads the forms of a built-in package (packages.md section 12): its path,
// its version of one number, its requirement and its line.
func TestBuiltinForms(t *testing.T) {
	for _, v := range []string{"0", "1", "12", "100"} {
		if !IsMajor(v) || LineOf(v) != v {
			t.Errorf("%q is a version of a built-in package, and its own line", v)
		}
	}
	for _, v := range []string{"", "01", "00", "-1", "+1", "1.0", "1.0.0", "v1", "1 ", "one", "１"} {
		if IsMajor(v) {
			t.Errorf("IsMajor(%q)", v)
		}
	}
	for _, p := range []string{"ant/image", "ant/sqlite3", "ant/a"} {
		if !IsBuiltinPath(p) || CheckPackage(p) != nil || CheckDependencyName(p) != nil {
			t.Errorf("%q is the path and the name of a built-in package", p)
		}
		if CheckPath(p) == nil {
			t.Errorf("CheckPath(%q) = nil: it is not the path of a repository", p)
		}
	}
	for _, p := range []string{"ant", "ant/", "ant/Image", "ant/3d", "ant/image/png", "ant/my-image", "ant/my_image", "ant/image.x", "Ant/image", "image", "antx/image", "std/image"} {
		if IsBuiltinPath(p) || CheckPackage(p) == nil {
			t.Errorf("%q is not a package path", p)
		}
	}
	if err := CheckPackage("ant/Image"); err == nil || !strings.Contains(err.Error(), "ant/ and one word") {
		t.Errorf("the error for a path under ant/ says its form: %v", err)
	}
	for _, n := range []string{"ant", "ant/Image", "ant/a/b"} {
		if CheckDependencyName(n) == nil {
			t.Errorf("CheckDependencyName(%q) = nil", n)
		}
	}
	if CheckDependencyName("ant-image") != nil || CheckDependencyName("antler") != nil {
		t.Error("a name that only starts with ant is a name")
	}

	good := map[string]bool{"ant/image@0": true, "ant/image@12": true, "example.com/db@1": true, "example.com/db@1.2.0": false}
	for s, builtin := range good {
		r, err := ParseRequirement(s)
		if err != nil || r.Builtin() != builtin || r.String() != s {
			t.Errorf("ParseRequirement(%q) = %v, %v", s, r, err)
		}
	}
	for _, s := range []string{"ant/image@1.0.0", "ant/image@0.1", "ant/image@01", "ant/image", "ant@0", "ant/Image@0", "image@0", "ant/image@", "example.com/db@1.2"} {
		if _, err := ParseRequirement(s); err == nil {
			t.Errorf("ParseRequirement(%q) = nil, want an error", s)
		}
	}
	if _, err := ParseRequirement("ant/image"); err == nil || !strings.Contains(err.Error(), "ant/image@0") {
		t.Errorf("the error for a built-in package with no version shows one: %v", err)
	}
	if _, err := ParseRequirement("ant/image@1.0.0"); err == nil || !strings.Contains(err.Error(), "a version of one number") {
		t.Errorf("the error for three numbers under ant/: %v", err)
	}

	// Versions of one number are ordered as numbers, and come before those of three.
	if Compare("2", "10") >= 0 || Compare("10", "9") <= 0 || Compare("3", "3") != 0 || Compare("1", "0.1.0") >= 0 || Compare("1.0.0", "2") <= 0 {
		t.Error("versions of one number are not ordered as numbers")
	}

	p := NewBuiltin("ant/image", "0")
	if !p.Builtin() || p.Hash != BuiltinHash || p.Line() != "0" {
		t.Errorf("NewBuiltin = %+v", p)
	}
	file := BuiltinFile("example.com/db", "12")
	if path, version, ok := BuiltinOfFile(file); !ok || path != "example.com/db" || version != "12" || file != "ant:/example.com/db@12.d.ant" {
		t.Errorf("BuiltinOfFile(%q) = %q, %q, %v", file, path, version, ok)
	}
	for _, f := range []string{"ant:/prelude.d.ant", "ant:/ant/image@0.ant", "/ant/image@0.d.ant", "ant:/ant/image@1.0.0.d.ant", "ant:/image@0.d.ant"} {
		if _, _, ok := BuiltinOfFile(f); ok {
			t.Errorf("BuiltinOfFile(%q) is true", f)
		}
	}
}

func TestBuiltinImports(t *testing.T) {
	cases := []struct {
		path string
		want Import
	}{
		{"ant/image", Import{Form: Named, Name: "ant/image"}},
		{"ant/image@0", Import{Form: Pinned, Path: "ant/image", Version: "0"}},
		{"ant/sqlite3@12", Import{Form: Pinned, Path: "ant/sqlite3", Version: "12"}},
		{"example.com/db@1", Import{Form: Pinned, Path: "example.com/db", Version: "1"}},
	}
	for _, c := range cases {
		got, err := ParseImport(c.path)
		if err != nil || got != c.want || !got.Builtin() {
			t.Errorf("ParseImport(%q) = %+v, %v, want %+v", c.path, got, err, c.want)
		}
	}
	// A plain name may stand for a built-in package, which only its ant.json tells.
	if got, _ := ParseImport("image0"); got.Builtin() {
		t.Error("a plain name is not known to be a built-in package")
	}
	bad := map[string]string{
		"ant":                       "ant is not the name of a dependency",
		"ant/":                      "ant is not the name of a dependency",
		"ant/Image":                 "ant is not the name of a dependency",
		"ant/image/png.ant":         "ant/image is a built-in package, which is one module",
		"ant/image@0/png.ant":       "ant/image@0 is a built-in package, which is one module",
		"ant/image@1.0.0":           "pinned at a version of one number",
		"ant/image@":                "pinned at a version of one number",
		"ant/image@01":              "pinned at a version of one number",
		"example.com/db@1/file.ant": "example.com/db@1 is a built-in package, which is one module",
		"image@0":                   "is not a package path",
	}
	for path, want := range bad {
		_, err := ParseImport(path)
		if fe, ok := err.(*FormError); !ok || !strings.Contains(fe.Msg, want) || fe.Offer != "" {
			t.Errorf("ParseImport(%q) = %v, want %q", path, err, want)
		}
	}
}

func TestBuiltinManifest(t *testing.T) {
	src := `{
  "dependencies": {
    "ant/image": "ant/image@0",
    "db": "example.com/db@2",
    "image1": "ant/image@1",
    "yaml": "github.com/ant-src/yaml@2.0.1"
  },
  "devDependencies": {
    "ant/sqlite": "ant/sqlite@3"
  }
}
`
	m, err := ParseManifest([]byte(src), OfProject)
	if err != nil {
		t.Fatal(err)
	}
	if string(m.Format()) != src {
		t.Errorf("Format:\n%s", m.Format())
	}
	if req, _ := m.Lookup("ant/image"); !req.Builtin() || req.Line() != "0" {
		t.Errorf("ant/image = %v", req)
	}
	bad := map[string]string{
		`{"dependencies": {"ant": "ant/image@0"}}`:                               `"ant" is not the name of a dependency`,
		`{"dependencies": {"ant/image": "ant/sqlite@1"}}`:                        "the name ant/image stands only for the built-in package of that path, and not for ant/sqlite",
		`{"dependencies": {"ant/image": "example.com/image@1.0.0"}}`:             "the name ant/image stands only for the built-in package of that path",
		`{"dependencies": {"ant/Image": "ant/image@0"}}`:                         "is not a name",
		`{"dependencies": {"image": "ant/image@1.0.0"}}`:                         "a built-in package has a version of one number",
		`{"dependencies": {"image": "image@0"}}`:                                 "is not a package path",
		`{"dependencies": {"ant/image": "ant/image@0", "image": "ant/image@0"}}`: "both name ant/image in line 0",
		`{"bin": {"ant/image": "cli.ant"}}`:                                      "is not a name",
	}
	for src, want := range bad {
		if _, err := ParseManifest([]byte(src), OfProject); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", src, err, want)
		}
	}
}

func TestBuiltinLock(t *testing.T) {
	requirements := []Requirement{{"ant/image", "0"}, {"x.test/a", "1.0.0"}}
	digest := Digest(requirements)
	lines := []Locked{{"x.test/a", "1.0.0", h1}, {"ant/image", "10", BuiltinHash}, {"ant/image", "2", BuiltinHash}, {"ant/image", "0", BuiltinHash}}
	text := FormatLock(digest, lines)
	want := "# ant lock v1\n# requires " + digest + "\nant/image 0 builtin\nant/image 2 builtin\nant/image 10 builtin\nx.test/a 1.0.0 " + h1 + "\n"
	if string(text) != want {
		t.Fatalf("FormatLock:\n%s\nwant:\n%s", text, want)
	}
	l, err := ParseLock(text)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.InDate(digest); err != nil {
		t.Errorf("three versions of a built-in package are three lines: %v", err)
	}
	if line, ok := l.Find("ant/image", "2"); !ok || !line.Builtin() || line.Version != "2" {
		t.Errorf("Find = %+v, %v", line, ok)
	}
	// The digest counts a built-in package as any requirement, by its line path@version.
	if Digest([]Requirement{{"x.test/a", "1.0.0"}}) == digest || Digest([]Requirement{{"ant/image", "1"}, {"x.test/a", "1.0.0"}}) == digest {
		t.Error("the digest does not tell the requirement of a built-in package")
	}
	head := "# ant lock v1\n# requires " + digest + "\n"
	bad := map[string]string{
		"ant/image 0 " + h1 + "\n":  "ant/image 0 is a built-in package, whose line has the word builtin in place of a hash",
		"x.test/a 1.0.0 builtin\n":  "the word builtin is for a built-in package, whose version is one number, and 1.0.0 is not one",
		"ant/image 1.0.0 builtin\n": "a built-in package has a version of one number",
		"ant/Image 0 builtin\n":     "ant/ and one word",
		"image 0 builtin\n":         "is not a package path",
		"ant/image 01 builtin\n":    "is not a version",
		"x.test/a 1 " + h1 + "\n":   "x.test/a 1 is a built-in package",
	}
	for line, want := range bad {
		if _, err := ParseLock([]byte(head + line)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", line, err, want)
		}
	}
	if l, err := ParseLock([]byte(head + "x.test/a 1 builtin\n")); err != nil || !l.Lines[0].Builtin() {
		t.Errorf("a built-in package of a host: %v", err)
	}
}

func TestBuiltinSelect(t *testing.T) {
	// A built-in package is selected as it is asked for, and is not read: it is not in the graph.
	g := graph{"x.test/thumbs@0.2.0": {"ant/image@0", "x.test/yaml@1.4.0"}}
	sel, err := Select(reqs(t, "x.test/thumbs@0.2.0", "ant/image@1", "x.test/db@2"), g)
	if err != nil {
		t.Fatal(err)
	}
	if got := selection(sel); got != "ant/image@0 ant/image@1 x.test/db@2 x.test/thumbs@0.2.0 x.test/yaml@1.4.0" {
		t.Errorf("selected %s", got)
	}
	for _, s := range sel {
		if s.Path == "ant/image" && s.Version == "0" && s.By != "x.test/thumbs 0.2.0" {
			t.Errorf("ant/image 0 was asked for by %q", s.By)
		}
	}
	// A path is a built-in package or a repository, in one line or in two.
	for _, roots := range [][]string{{"x.test/db@1", "x.test/db@1.2.0"}, {"x.test/db@2", "x.test/db@1.2.0"}} {
		_, err := Select(reqs(t, roots...), graph{})
		if err == nil || !strings.Contains(err.Error(), "x.test/db as a built-in package, at "+roots[0][len("x.test/db@"):]+", and as a repository, at 1.2.0") {
			t.Errorf("%v: %v", roots, err)
		}
	}
}
