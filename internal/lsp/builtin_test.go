package lsp

import (
	"strings"
	"testing"

	"ant-lang.org/internal/loader"
)

// geo is a built-in package of a host, as the server is given it.
var geo = loader.Builtin{
	Path: "example.com/geo", Version: "1",
	Src: `//! Geometry of the plane.

// Point is a place.
type Point = { x: int, y: int }

// Point.origin returns the point 0, 0.
func Point.origin(): Point

// Point.shift returns p moved by dx to the right.
func Point.shift(p: Point, dx: int = 1): Point
`,
	Funcs: map[string]bool{"Point.origin": true, "Point.shift": true},
}

const geoURI = "ant:/example.com/geo@1.d.ant"

const geoMain = `import "example.com/geo@1" { Point }

let p = Point.origin().shift(2)
println(p.x)
`

// TestBuiltinPackage: a program that imports a built-in package of the host is analyzed with
// the package's declaration file, which the server gives under a URI of its own.
func TestBuiltinPackage(t *testing.T) {
	c := startWith(t, nil, ClientCapabilities{}, WithBuiltins([]loader.Builtin{geo}))
	uri := c.open("main.ant", geoMain)
	if diags := c.diagnostics(uri); len(diags) != 0 {
		t.Errorf("diagnostics: %+v", diags)
	}
	var h *Hover
	c.call("textDocument/hover", c.pos(uri, at(geoMain, "shift(2)", 1, 0)), &h)
	if h == nil || !strings.Contains(h.Contents.Value, "func Point.shift(p: Point, dx: int = 1): Point") || !strings.Contains(h.Contents.Value, "returns p moved by dx") {
		t.Errorf("hover on shift: %+v", h)
	}
	var locs []Location
	c.call("textDocument/definition", c.pos(uri, at(geoMain, "origin()", 1, 0)), &locs)
	if len(locs) != 1 || locs[0].URI != geoURI || locs[0].Range.Start != at(geo.Src, "func Point.origin", 1, 11) {
		t.Errorf("definition of origin: %+v", locs)
	}
	locs = nil
	c.call("textDocument/definition", c.pos(uri, at(geoMain, `"example.com/geo@1"`, 1, 3)), &locs)
	if len(locs) != 1 || locs[0].URI != geoURI {
		t.Errorf("definition of the import path: %+v", locs)
	}
	var src string
	c.call("ant/source", SourceParams{URI: geoURI}, &src)
	if src != geo.Src {
		t.Errorf("the source of the package: %q", src)
	}
	if err := c.call("ant/source", SourceParams{URI: "ant:/example.com/geo@2.d.ant"}, &src); err == nil {
		t.Error("the source of a version the host does not have")
	}
	var list CompletionList
	c.call("textDocument/completion", c.pos(uri, at(geoMain, "Point.origin", 1, 6)), &list)
	labels := map[string]bool{}
	for _, item := range list.Items {
		labels[item.Label] = true
	}
	if !labels["origin"] || !labels["shift"] {
		t.Errorf("completion after Point.: %v", labels)
	}
	// What the package declares is not the program's to rename.
	var edit WorkspaceEdit
	err := c.call("textDocument/rename", RenameParams{TextDocumentPositionParams: c.pos(uri, at(geoMain, "shift(2)", 1, 0)), NewName: "move"}, &edit)
	if err == nil || !strings.Contains(err.Message, "the rename would change example.com/geo@1, a built-in package") {
		t.Errorf("rename of a function of the package: %v, %+v", err, edit)
	}

	// A version that the host does not have is an error at the import, and so is any built-in
	// package for a server that was given none.
	other := strings.Replace(geoMain, "geo@1", "geo@2", 1)
	c.change(uri, 2, other)
	diags := c.diagnostics(uri)
	if len(diags) == 0 || diags[0].Range.Start.Line != 0 || !strings.Contains(diags[0].Message, "has no built-in package example.com/geo@2; it has example.com/geo@1") {
		t.Errorf("diagnostics for a version the host lacks: %+v", diags)
	}
	none := start(t, nil)
	uri = none.open("main.ant", geoMain)
	if diags := none.diagnostics(uri); len(diags) == 0 || !strings.Contains(diags[0].Message, "has no built-in package example.com/geo@1") {
		t.Errorf("diagnostics with no built-in package: %+v", diags)
	}
}
