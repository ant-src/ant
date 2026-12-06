package pkg

import (
	"bytes"
	"crypto/sha256"
	"io"
	"strings"
	"testing"

	"golang.org/x/mod/sumdb/dirhash"
)

func TestCheckPath(t *testing.T) {
	good := []string{
		"github.com/ant-src/yaml", "git.example.org/yaml", "github.com/Ant-Src/yaml", "example.test/a/b/c",
		"1.example/x", "a.b/x_y.z~w", "host.example/v2", "a.b/x.gitx",
	}
	for _, p := range good {
		if err := CheckPath(p); err != nil {
			t.Errorf("CheckPath(%q) = %v, want nil", p, err)
		}
	}
	bad := []string{
		"", "yaml", "sqlite", "github.com", "github.com/", "GitHub.com/a/b", "localhost/x", "github.com//yaml",
		"github.com/a/../b", "github.com/a/.b", "github.com/a/b.", ".github.com/a", "github.com./a", "-a.b/x",
		"github.com/a@b", "github.com/a:b", "github.com/a b", "github.com/con", "github.com/CON.txt", "github.com/a/lpt1",
		"nul.example/x", "github.com/progra~1", "github.com/a~12.b", "github.com/a/yaml.git", "github.com/a/yaml.GIT",
		"github.com/ünï/x", "a..b/x", "github.com/a/b..c",
	}
	for _, p := range bad {
		if err := CheckPath(p); err == nil {
			t.Errorf("CheckPath(%q) = nil, want an error", p)
		}
	}
	if err := CheckPath("github.com/a/yaml.git"); err == nil || !strings.Contains(err.Error(), "github.com/a/yaml") {
		t.Errorf("the error for a path with .git offers the path without it: %v", err)
	}
}

func TestVersions(t *testing.T) {
	for _, v := range []string{"1.2.0", "0.0.1", "1.2.0-rc.1", "10.20.30", "1.0.0-RC.1", "1.0.0-0.3.7", "1.0.0-x-y"} {
		if err := CheckVersion(v); err != nil {
			t.Errorf("CheckVersion(%q) = %v", v, err)
		}
	}
	for _, v := range []string{"", "1", "1.2", "v1.2.0", "1.2.0+build", "1.2.0-", "01.2.0", "1.2.0-01", "1.2.x", "latest", "1.2.0 "} {
		if err := CheckVersion(v); err == nil {
			t.Errorf("CheckVersion(%q) = nil, want an error", v)
		}
	}
	if Compare("1.2.0-rc.1", "1.2.0") >= 0 || Compare("1.10.0", "1.9.3") <= 0 || Compare("1.2.0", "1.2.0") != 0 {
		t.Error("versions are not ordered as Semantic Versioning orders them")
	}
	lines := map[string]string{"1.2.0": "1", "1.9.3": "1", "0.3.1": "0.3", "0.4.0": "0.4", "2.0.0-rc.1": "2", "0.0.5": "0.0", "12.1.1": "12"}
	for v, want := range lines {
		if got := LineOf(v); got != want {
			t.Errorf("LineOf(%q) = %q, want %q", v, got, want)
		}
	}
	tags := map[string]string{"v1.2.0": "1.2.0", "v1.2.0-rc.1": "1.2.0-rc.1", "v1.2": "", "v1.2.0+build": "", "1.2.0": "", "release": "", "vv1.2.0": ""}
	for tag, want := range tags {
		if got, _ := FromTag(tag); got != want {
			t.Errorf("FromTag(%q) = %q, want %q", tag, got, want)
		}
	}
}

func TestHighest(t *testing.T) {
	versions := []string{"1.2.0", "1.4.0", "1.9.0", "2.0.1", "2.1.0-rc.1", "0.3.0", "0.3.2", "0.4.0-beta", "3.0.0-rc.1", "3.0.0-rc.2"}
	cases := []struct{ line, want string }{
		{"", "2.0.1"}, {"1", "1.9.0"}, {"2", "2.0.1"}, {"0.3", "0.3.2"}, {"0.4", "0.4.0-beta"}, {"3", "3.0.0-rc.2"},
	}
	for _, c := range cases {
		if got, ok := Highest(versions, c.line); !ok || got != c.want {
			t.Errorf("Highest(line %q) = %q, %v, want %q", c.line, got, ok, c.want)
		}
	}
	if _, ok := Highest(versions, "4"); ok {
		t.Error("Highest finds a version in a line that has none")
	}
	if got, ok := Highest([]string{"1.0.0-rc.1", "0.9.0-rc.1"}, ""); !ok || got != "1.0.0-rc.1" {
		t.Errorf("with no release the highest prerelease stands in: got %q", got)
	}
}

func TestNamesAndFiles(t *testing.T) {
	for _, n := range []string{"yaml", "yaml1", "Yaml", "a-b_c", "x"} {
		if !IsName(n) {
			t.Errorf("IsName(%q) = false", n)
		}
	}
	for _, n := range []string{"", "1yaml", "_x", "a.b", "a/b", "a@1", "ü", "-a"} {
		if IsName(n) {
			t.Errorf("IsName(%q) = true", n)
		}
	}
	for _, f := range []string{"a.ant", "dir/a.ant", "a b/c.ant", ".hidden/a.ant", "a~b/c.ant", "~/a.ant", "a~1b.ant"} {
		if err := CheckFile(f); err != nil {
			t.Errorf("CheckFile(%q) = %v", f, err)
		}
	}
	for _, f := range []string{"", "/a.ant", "a//b.ant", "./a.ant", "a/../b.ant", "a/", "..", `..\..\a.ant`, `a\b.ant`, "C:a.ant", "a/b:c.ant",
		"internal./a.ant", "internal /a.ant", "a.ant.", "a.ant ", "INTERN~1/a.ant", "dir/A~12.ANT"} {
		if err := CheckFile(f); err == nil {
			t.Errorf("CheckFile(%q) = nil, want an error", f)
		}
	}
}

func TestParseImport(t *testing.T) {
	cases := []struct {
		path string
		want Import
	}{
		{"./a.ant", Import{Form: Relative}},
		{"../dir/a.ant", Import{Form: Relative}},
		{"yaml", Import{Form: Named, Name: "yaml"}},
		{"yaml/dir/file.ant", Import{Form: Named, Name: "yaml", File: "dir/file.ant"}},
		{"github.com/ant-src/yaml@1.2.0", Import{Form: Pinned, Path: "github.com/ant-src/yaml", Version: "1.2.0"}},
		{"github.com/ant-src/yaml@1.2.0-rc.1/schema.ant", Import{Form: Pinned, Path: "github.com/ant-src/yaml", Version: "1.2.0-rc.1", File: "schema.ant"}},
	}
	for _, c := range cases {
		got, err := ParseImport(c.path)
		if err != nil || got != c.want {
			t.Errorf("ParseImport(%q) = %+v, %v, want %+v", c.path, got, err, c.want)
		}
	}
	bad := map[string]string{
		"util.ant":                      "./util.ant",
		"lib/util.ant":                  "", // a name and a file: not a form error
		"lib.d/util.ant":                "./lib.d/util.ant",
		"/abs/util.ant":                 "",
		`C:\x\util.ant`:                 "",
		"":                              "",
		"yaml/../x.ant":                 "",
		"yaml/":                         "",
		"github.com/a/b@v1.2.0":         "",
		"github.com/a/b@1.2":            "",
		"github.com/a/b@1.2.0/../x.ant": "",
		"sqlite@1":                      "",
		"github.com/a/b.git@1.2.0":      "",
	}
	for path, offer := range bad {
		_, err := ParseImport(path)
		if path == "lib/util.ant" {
			if err != nil {
				t.Errorf("ParseImport(%q) = %v, want a name and a file", path, err)
			}
			continue
		}
		fe, ok := err.(*FormError)
		if !ok {
			t.Errorf("ParseImport(%q) = %v, want a form error", path, err)
			continue
		}
		if fe.Offer != offer {
			t.Errorf("ParseImport(%q) offers %q, want %q", path, fe.Offer, offer)
		}
	}
}

// summary is the ant.json of the Summary in packages.md.
const summary = `{
  "dependencies": {
    "yaml": "github.com/ant-src/yaml@2.0.1",
    "yaml1": "github.com/ant-src/yaml@1.2.0"
  },
  "devDependencies": {
    "golden": "github.com/someone/golden@0.3.0"
  }
}
`

func TestManifest(t *testing.T) {
	m, err := ParseManifest([]byte(summary), OfProject)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Dependencies["yaml1"]; got != (Requirement{"github.com/ant-src/yaml", "1.2.0"}) {
		t.Errorf("yaml1 = %v", got)
	}
	if req, dev := m.Lookup("golden"); !dev || req.Path != "github.com/someone/golden" {
		t.Errorf("golden = %v, dev %v", req, dev)
	}
	if got := string(m.Format()); got != summary {
		t.Errorf("Format:\n%s\nwant:\n%s", got, summary)
	}
	if got := Digest(m.Requirements()); got != "61a7971b85f92a156f37699716c2ed36d58e7679f24732241babc44c053c4402" {
		t.Errorf("the digest of the Summary is %s", got)
	}
	if got := string((&Manifest{}).Format()); got != "{}\n" {
		t.Errorf("an empty manifest is written %q", got)
	}
	full := &Manifest{Main: "serve.ant", Bin: map[string]string{"serve": "cli.ant", "a": "a <b>.ant"},
		Dependencies: map[string]Requirement{"b": {"x.test/b", "1.0.0"}, "a": {"x.test/a", "0.1.0"}}}
	want := "{\n  \"main\": \"serve.ant\",\n  \"bin\": {\n    \"a\": \"a <b>.ant\",\n    \"serve\": \"cli.ant\"\n  },\n" +
		"  \"dependencies\": {\n    \"a\": \"x.test/a@0.1.0\",\n    \"b\": \"x.test/b@1.0.0\"\n  }\n}\n"
	if got := string(full.Format()); got != want {
		t.Errorf("Format:\n%s\nwant:\n%s", got, want)
	}
	again, err := ParseManifest(full.Format(), OfProject)
	if err != nil || !bytes.Equal(again.Format(), full.Format()) {
		t.Errorf("a manifest read again differs: %v", err)
	}
}

func TestManifestErrors(t *testing.T) {
	for _, src := range []string{"{}", " { } \n", `{"main": "a.ant"}`, `{"bin": {"serve": "cli.ant"}}`,
		`{"main": "internals/a.ant"}`, `{"main": "internal.ant"}`, `{"bin": {"gen": "internal/gen.ant"}}`} {
		if _, err := ParseManifest([]byte(src), OfProject); err != nil {
			t.Errorf("ParseManifest(%s) = %v", src, err)
		}
	}
	bad := []string{
		``, `[]`, `"x"`, `{} {}`, `{"main": 1}`, `{"main": "../a.ant"}`, `{"main": "a.ant", "main": "b.ant"}`,
		`{"main": "..\\..\\a.ant"}`, `{"bin": {"x": "C:x.ant"}}`,
		`{"main": "internal/a.ant"}`, `{"main": "src/Internal/a.ant"}`,
		`{"bin": []}`, `{"bin": {"a.b": "x.ant"}}`, `{"bin": {"a": 1}}`, `{"bin": {"a": "/x.ant"}}`,
		`{"dependencies": {"a": "x.test/a"}}`, `{"dependencies": {"a": "x.test/a@1.2"}}`, `{"dependencies": {"a": "a@1.2.0"}}`,
		`{"dependencies": {"a.b": "x.test/a@1.2.0"}}`, `{"dependencies": {"a": "x.test/a@1.2.0", "a": "x.test/a@1.3.0"}}`,
		`{"dependencies": {"a": "x.test/a@1.2.0"}, "devDependencies": {"a": "x.test/b@1.2.0"}}`,
		`{"dependencies": {"a": "x.test/a@1.2.0", "b": "x.test/a@1.3.0"}}`,
		`{"dependencies": {"a": "x.test/a@1.2.0"}, "devDependencies": {"b": "x.test/a@1.9.0"}}`,
		`{"scripts": {}}`, `{"name": "x"}`, `{"main": "a.ant",}`, "{\"main\": \"\xff.ant\"}", `{"dependencies": {"sqlite": "sqlite@1"}}`,
	}
	for _, src := range bad {
		if _, err := ParseManifest([]byte(src), OfProject); err == nil {
			t.Errorf("ParseManifest(%s) = nil, want an error", src)
		}
	}
	// Two lines of one package are two entries.
	if _, err := ParseManifest([]byte(`{"dependencies": {"a": "x.test/a@1.2.0", "a2": "x.test/a@2.0.0", "a03": "x.test/a@0.3.0", "a04": "x.test/a@0.4.0"}}`), OfProject); err != nil {
		t.Errorf("two lines of one package: %v", err)
	}
	// A dependency's ant.json: an unknown field is ignored, and devDependencies are not read.
	dep := `{"scripts": {"x": [1, {"y": null}]}, "main": "a.ant", "devDependencies": {"bad name": 1}, "dependencies": {"b": "x.test/b@1.0.0"}}`
	m, err := ParseManifest([]byte(dep), OfDependency)
	if err != nil {
		t.Fatalf("a dependency's ant.json: %v", err)
	}
	if m.Main != "a.ant" || len(m.Dependencies) != 1 || m.DevDependencies != nil {
		t.Errorf("a dependency's ant.json reads as %+v", m)
	}
	// As the root of a program it is read as a dependency's, and devDependencies too.
	root, err := ParseManifest([]byte(`{"scripts": 1, "devDependencies": {"g": "x.test/g@0.1.0"}}`), OfRoot)
	if err != nil || len(root.DevDependencies) != 1 {
		t.Errorf("the ant.json of a root in the store reads as %+v, %v", root, err)
	}
	for _, src := range []string{`{"main": "../a.ant"}`, `{"dependencies": {"a": "x.test/a"}}`, `{"bin": {"a": ""}}`, `{"main": "a.ant", "main": "a.ant"}`, `{"main": "internal/a.ant"}`} {
		if _, err := ParseManifest([]byte(src), OfDependency); err == nil {
			t.Errorf("a dependency's ant.json %s is not refused", src)
		}
	}
}

func TestInternal(t *testing.T) {
	for file, want := range map[string]bool{
		"internal/scan.ant": true, "json/internal/num.ant": true, "Internal/x.ant": true, "a/INTERNAL/b/c.ant": true,
		"internals/x.ant": false, "internal.ant": false, "a/internal.ant": false, "x.ant": false, "my-internal/x.ant": false,
	} {
		if got := Internal(file); got != want {
			t.Errorf("Internal(%q) = %v, want %v", file, got, want)
		}
	}
}

func TestDigest(t *testing.T) {
	a := []Requirement{{"x.test/a", "1.0.0"}, {"x.test/b", "0.2.0"}}
	b := []Requirement{{"x.test/b", "0.2.0"}, {"x.test/a", "1.0.0"}, {"x.test/a", "1.0.0"}}
	if Digest(a) != Digest(b) {
		t.Error("the digest depends on the order or on a repeated requirement")
	}
	if Digest(a) == Digest(a[:1]) {
		t.Error("the digest does not change with the requirements")
	}
	if got := Digest(nil); got != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Errorf("the digest of no requirements is %s", got)
	}
}

const h1, h2 = "h1:AO1yx/v9C3zBo5RDHQ26HmitS7tF3n56nJOYdBN/nEU=", "h1:47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU="

func TestLock(t *testing.T) {
	digest := Digest([]Requirement{{"x.test/a", "1.0.0"}})
	lines := []Locked{{"x.test/b", "0.2.0", h2}, {"x.test/a", "1.10.0", h1}, {"x.test/a", "1.9.0", h2}, {"x.test/a", "0.3.0", h1}}
	text := FormatLock(digest, lines)
	want := "# ant lock v1\n# requires " + digest + "\nx.test/a 0.3.0 " + h1 + "\nx.test/a 1.9.0 " + h2 + "\nx.test/a 1.10.0 " + h1 + "\nx.test/b 0.2.0 " + h2 + "\n"
	if string(text) != want {
		t.Fatalf("FormatLock:\n%s\nwant:\n%s", text, want)
	}
	l, err := ParseLock(text)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(FormatLock(l.Requires[0], l.Lines), text) {
		t.Error("a lock read and written again differs")
	}
	if err := l.InDate(digest); err == nil || !strings.Contains(err.Error(), "two lines for x.test/a in line 1") {
		t.Errorf("two versions of one line: %v", err)
	}
	if got, ok := l.Find("x.test/a", "0.3"); !ok || got.Version != "0.3.0" {
		t.Errorf("Find = %v, %v", got, ok)
	}
	if _, ok := l.Find("x.test/a", "2"); ok {
		t.Error("Find finds a line the lock does not have")
	}

	one := "# ant lock v1\n# requires " + digest + "\nx.test/a 1.0.0 " + h1 + "\n"
	read := func(text string) *Lock {
		t.Helper()
		l, err := ParseLock([]byte(text))
		if err != nil {
			t.Fatalf("ParseLock(%q) = %v", text, err)
		}
		return l
	}
	if err := read(one).InDate(digest); err != nil {
		t.Errorf("a lock in date: %v", err)
	}
	if err := read(one).InDate(Digest(nil)); err == nil {
		t.Error("a lock for other requirements is in date")
	}
	// What a reader takes: carriage returns, a blank line, no last newline, any order.
	lenient := "# ant lock v1\r\n\r\nx.test/a 1.0.0 " + h1 + "\r\n# requires " + digest
	if err := read(lenient).InDate(digest); err != nil {
		t.Errorf("a lock from a checkout on Windows: %v", err)
	}
	// Both sides of a merge: two requires lines are enough for the commands, and out of date.
	merged := read(one + "# requires " + Digest(nil) + "\nx.test/b 1.0.0 " + h2 + "\nx.test/a 1.0.0 " + h1 + "\n")
	if err := merged.InDate(digest); err == nil {
		t.Error("a lock with two requires lines is in date")
	}
	if hashes, err := merged.Hashes(); err != nil || hashes["x.test/a@1.0.0"] != h1 || hashes["x.test/b@1.0.0"] != h2 {
		t.Errorf("Hashes = %v, %v", hashes, err)
	}
	if _, err := read(one + "x.test/a 1.0.0 " + h2 + "\n").Hashes(); err == nil || !strings.Contains(err.Error(), h1) || !strings.Contains(err.Error(), h2) {
		t.Errorf("two hashes for one version: %v", err)
	}
	if err := read(one + "x.test/A 1.0.0 " + h2 + "\n").InDate(digest); err == nil || !strings.Contains(err.Error(), "letter case") {
		t.Errorf("two paths that differ in case: %v", err)
	}
	for _, text := range []string{
		"", "x.test/a 1.0.0 " + h1 + "\n", "# ant lock v0\n", "# ant lock vx\n", "# ant lock v1\n# other\n",
		"# ant lock v+1\n", "# ant lock v01\n", "# ant lock v\n", "# ant lock v1 \n", "# ant lock v1\nx.test/a 1.0.0 " + h1 + "\n# ant lock v1\n",
		"# ant lock v1\n# requires abc\n", "# ant lock v1\nx.test/a 1.0.0\n", "# ant lock v1\nx.test/a  1.0.0 " + h1 + "\n",
		"# ant lock v1\nx.test/a 1.0 " + h1 + "\n", "# ant lock v1\nx.test/a 1.0.0 h1:abc\n", "# ant lock v1\nx.test/a 1.0.0 " + h1[3:] + "\n",
		"# ant lock v1\n<<<<<<< HEAD\nx.test/a 1.0.0 " + h1 + "\n=======\n>>>>>>> other\n", "# ant lock v1\nsqlite 1 builtin\n",
	} {
		if _, err := ParseLock([]byte(text)); err == nil {
			t.Errorf("ParseLock(%q) = nil, want it malformed", text)
		}
	}
	for _, v := range []string{"2", "10", "99999999999999999999999"} {
		if _, err := ParseLock([]byte("# ant lock v" + v + "\n")); err == nil || !strings.Contains(err.Error(), "format v"+v+", which a newer ant reads") {
			t.Errorf("a lock of the higher format %s: %v", v, err)
		}
	}
}

// tree is the example tree of packages.md section 9.
var tree = map[string]string{
	"ant.json":  "{}\n",
	"lib.ant":   "export let answer = 42\n",
	"lib/a.ant": "export let name = \"a\"\n",
}

func TestHash(t *testing.T) {
	sums := map[string][sha256.Size]byte{}
	var files []string
	for p, text := range tree {
		sums[p] = sha256.Sum256([]byte(text))
		files = append(files, p)
	}
	got := Hash(sums)
	if got != h1 {
		t.Errorf("the hash of the example tree is %s, want %s", got, h1)
	}
	want, err := dirhash.Hash1(files, func(name string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(tree[name])), nil
	})
	if err != nil || got != want {
		t.Errorf("Hash = %s, dirhash.Hash1 = %s, %v", got, want, err)
	}
	digits, err := HashHex(got)
	if err != nil || digits != "00ed72c7fbfd0b7cc1a394431d0dba1e68ad4bbb45de7e7a9c939874137f9c45" {
		t.Errorf("HashHex = %s, %v", digits, err)
	}
	if back, ok := HashOfHex(digits); !ok || back != got {
		t.Errorf("HashOfHex = %s, %v", back, ok)
	}
	for _, bad := range []string{"", "h1:", "h1:abc", got[3:], "h2:" + got[3:], got + "=", "h1:" + strings.Repeat("A", 44)} {
		if _, err := HashHex(bad); err == nil {
			t.Errorf("HashHex(%q) = nil, want an error", bad)
		}
	}
}

// graph is a Source over requirements written as "path@version".
type graph map[string][]string

func (g graph) Requirements(path, version string) ([]Requirement, error) {
	var out []Requirement
	for _, s := range g[path+"@"+version] {
		r, err := ParseRequirement(s)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func reqs(t *testing.T, list ...string) []Requirement {
	t.Helper()
	var out []Requirement
	for _, s := range list {
		r, err := ParseRequirement(s)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func selection(sel []Selected) string {
	var parts []string
	for _, s := range sel {
		parts = append(parts, s.Path+"@"+s.Version)
	}
	return strings.Join(parts, " ")
}

func TestSelect(t *testing.T) {
	// The example of packages.md section 2.
	g := graph{"x.test/httpx@0.4.1": {"x.test/yaml@1.4.0"}}
	sel, err := Select(reqs(t, "x.test/yaml@1.2.0", "x.test/httpx@0.4.1"), g)
	if err != nil {
		t.Fatal(err)
	}
	if got := selection(sel); got != "x.test/httpx@0.4.1 x.test/yaml@1.4.0" {
		t.Errorf("selected %s", got)
	}
	for _, s := range sel {
		if s.Path == "x.test/yaml" && s.By != "x.test/httpx 0.4.1" {
			t.Errorf("yaml 1.4.0 was asked for by %q", s.By)
		}
		if s.Path == "x.test/httpx" && s.By != "" {
			t.Errorf("httpx was asked for by %q, want a root", s.By)
		}
	}

	// Two lines of one package are two packages, and the requirements of a version that a
	// higher one replaces are followed too.
	g = graph{
		"x.test/a@1.0.0": {"x.test/c@0.3.0", "x.test/d@1.0.0"},
		"x.test/a@1.1.0": {"x.test/c@0.4.0"},
		"x.test/b@2.0.0": {"x.test/a@1.1.0", "x.test/c@0.3.5"},
		"x.test/d@1.0.0": {"x.test/b@2.0.0"}, // a cycle among packages
	}
	sel, err = Select(reqs(t, "x.test/a@1.0.0", "x.test/b@2.0.0"), g)
	if err != nil {
		t.Fatal(err)
	}
	if got := selection(sel); got != "x.test/a@1.1.0 x.test/b@2.0.0 x.test/c@0.3.5 x.test/c@0.4.0 x.test/d@1.0.0" {
		t.Errorf("selected %s", got)
	}

	// The result does not depend on the order of the roots.
	again, _ := Select(reqs(t, "x.test/b@2.0.0", "x.test/a@1.0.0"), g)
	if selection(again) != selection(sel) {
		t.Errorf("selection depends on the order: %s", selection(again))
	}

	if sel, err := Select(nil, g); err != nil || len(sel) != 0 {
		t.Errorf("no requirements select %v, %v", sel, err)
	}
	_, err = Select(reqs(t, "x.test/a@1.0.0", "x.test/A@1.0.0"), graph{})
	if err == nil || !strings.Contains(err.Error(), "x.test/A") || !strings.Contains(err.Error(), "x.test/a") {
		t.Errorf("two paths that differ in case: %v", err)
	}
}

func TestEscape(t *testing.T) {
	cases := map[string]string{"github.com/Ant-Src/yaml": "github.com/!ant-!src/yaml", "github.com/a/b": "github.com/a/b", "1.0.0-RC.1": "1.0.0-!r!c.1"}
	for in, want := range cases {
		if got := Escape(in); got != want {
			t.Errorf("Escape(%q) = %q, want %q", in, got, want)
		}
		if back, ok := Unescape(want); !ok || back != in {
			t.Errorf("Unescape(%q) = %q, %v", want, back, ok)
		}
	}
	for _, bad := range []string{"a!", "a!B", "aB", "a!1"} {
		if _, ok := Unescape(bad); ok {
			t.Errorf("Unescape(%q) is taken", bad)
		}
	}
}
