package tests

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"ant-lang.org/internal/lib"
)

// TestMimeTypes holds the table of Http.mimeType to the one stdlib.md lists under Media types,
// and the table on the function's docs page to both: the same extensions with the same types, a
// text type with its charset.
func TestMimeTypes(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("..", "docs", "lib", "Http", "mimeType.md"))
	if err != nil {
		t.Fatal(err)
	}
	tables := map[string]map[string]string{
		"the spec":      mimeTable(t, readSpec(t, "stdlib.md"), "### Media types"),
		"the docs page": mimeTable(t, strings.Split(string(page), "\n"), "## Scope"),
	}
	for where, want := range tables {
		if len(want) < 60 {
			t.Fatalf("found only %d extensions in the table of %s", len(want), where)
		}
		for e, kind := range want {
			if got := lib.MimeTypes[e]; got != kind {
				t.Errorf("%s is %q, and %s says %q", e, got, where, kind)
			}
		}
		for e := range lib.MimeTypes {
			if _, ok := want[e]; !ok {
				t.Errorf("%s is not in the table of %s", e, where)
			}
		}
	}
}

// mimeTable reads the rows of the media type table under a heading: extensions, then their type.
func mimeTable(t *testing.T, lines []string, heading string) map[string]string {
	t.Helper()
	row := regexp.MustCompile("^\\| ((?:`\\.[a-z0-9]+` ?)+) *\\| `([^`]+)`")
	ext := regexp.MustCompile("`(\\.[a-z0-9]+)`")
	table := map[string]string{}
	in := false
	for _, line := range lines {
		if strings.HasPrefix(line, "#") {
			in = line == heading
		}
		m := row.FindStringSubmatch(line)
		if !in || m == nil {
			continue
		}
		kind := m[2]
		if strings.HasPrefix(kind, "text/") {
			kind += "; charset=utf-8"
		}
		for _, e := range ext.FindAllStringSubmatch(m[1], -1) {
			if _, dup := table[e[1]]; dup {
				t.Errorf("%s is listed twice under %s", e[1], heading)
			}
			table[e[1]] = kind
		}
	}
	return table
}
