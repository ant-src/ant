package tests

import (
	"regexp"
	"strings"
	"testing"

	"ant-lang.org/internal/lib"
)

// TestMimeTypes holds the table of Http.mimeType to the one stdlib.md lists under Media types:
// the same extensions with the same types, a text type with its charset.
func TestMimeTypes(t *testing.T) {
	row := regexp.MustCompile("^\\| ((?:`\\.[a-z0-9]+` ?)+) *\\| `([^`]+)`")
	ext := regexp.MustCompile("`(\\.[a-z0-9]+)`")
	want := map[string]string{}
	in := false
	for _, line := range readSpec(t, "stdlib.md") {
		if strings.HasPrefix(line, "#") {
			in = line == "### Media types"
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
			if _, dup := want[e[1]]; dup {
				t.Errorf("the spec lists %s twice", e[1])
			}
			want[e[1]] = kind
		}
	}
	if len(want) < 60 {
		t.Fatalf("found only %d extensions in the spec's table", len(want))
	}
	for e, kind := range want {
		if got := lib.MimeTypes[e]; got != kind {
			t.Errorf("%s is %q, and the spec says %q", e, got, kind)
		}
	}
	for e := range lib.MimeTypes {
		if _, ok := want[e]; !ok {
			t.Errorf("%s is not in the spec's table", e)
		}
	}
}
