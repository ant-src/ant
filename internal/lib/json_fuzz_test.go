package lib

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"ant-lang.org/value"
)

// FuzzJSON checks that the JSON decoder never panics and that a decoded value survives a round
// trip through stringify and parse unchanged.
func FuzzJSON(f *testing.F) {
	for _, seed := range []string{
		`{"a": [1, 2.5, "x", null, true], "b": {"c": {}}}`, `[]`, `""`, `1e400`, `-0`, `"é😀"`,
		`{"a":1}{"b":2}`, `[1,`, `nul`, `{"k": "v", "k": "w"}`, `"\ud800"`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, src string) {
		v, err := parseJSON(src)
		if err != nil {
			return
		}
		var sb strings.Builder
		if stringify(&sb, v, value.Ancestors{}, "") != "" {
			t.Fatal("a decoded value cannot be cyclic")
		}
		again, err := parseJSON(sb.String())
		if err != nil {
			t.Fatalf("stringify gave %q, which does not parse: %v", sb.String(), err)
		}
		if !value.Equal(v, again) {
			t.Fatalf("round trip changed %s to %s", value.Render(v), value.Render(again))
		}
	})
}

// FuzzWriteJSONString checks writeJSONString against encoding/json without HTML escaping, whose
// output it keeps, on any string, valid UTF-8 or not.
func FuzzWriteJSONString(f *testing.F) {
	for _, seed := range []string{"", "plain", "q\"b\\", "\n\t\x01\x7f", "é😀  ", "a\xffb\xc3", "\xe2\x80", "�"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(s); err != nil {
			t.Fatal(err)
		}
		var sb strings.Builder
		writeJSONString(&sb, s)
		if want := strings.TrimSuffix(buf.String(), "\n"); sb.String() != want {
			t.Fatalf("writeJSONString(%q) = %s, want %s", s, sb.String(), want)
		}
	})
}
