package lsp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ant-lang.org/ast"
	"ant-lang.org/internal/codes"
	"ant-lang.org/internal/diag"
	"ant-lang.org/internal/loader"
	"ant-lang.org/internal/pkg"
	"ant-lang.org/internal/token"
)

// publishAll publishes the diagnostics of every open document.
func (s *Server) publishAll() {
	for _, d := range s.docs {
		if d.path != "" && !s.packageFile(d.path) {
			s.publish(d)
		}
	}
}

// publish analyzes d as the root of its program and publishes its diagnostics: its own, and one
// on each import whose module has errors of its own.
func (s *Server) publish(d *document) {
	a := s.analyze(d)
	out := []Diagnostic{}
	root := a.module().File
	if a.module().Pkg != nil {
		// A file of a package in the store, opened from a program that uses it: it is not the
		// user's to change, so nothing is reported for it.
		version := d.version
		s.conn.notify("textDocument/publishDiagnostics", PublishDiagnosticsParams{URI: d.uri, Version: &version, Diagnostics: out})
		return
	}
	for _, dg := range a.diags {
		if dg.Path == root.Path {
			out = append(out, s.lspDiagnostic(a, a.diagRange(root.Path, dg.Pos, dg.End), dg))
		}
	}
	for _, imp := range root.Imports {
		if imp.Module < 0 || imp.Module >= len(a.prog.Modules) {
			continue
		}
		// The module's own first error, else the first error of a module it imports, at any
		// depth: a broken import is visible from every file that depends on it.
		first := a.firstError(imp.Module, map[int]bool{})
		if first == nil {
			continue
		}
		dg := Diagnostic{Range: s.rng(d, imp.PathPos, imp.PathEnd), Severity: 1, Code: string(first.Code), Source: "ant",
			Message: fmt.Sprintf("%s has errors: %s", imp.Path, first.String())}
		if loc, ok := a.location(first.Path, first.Pos, first.Pos); ok {
			dg.RelatedInformation = []DiagnosticRelatedInformation{{Location: loc, Message: first.Msg}}
		}
		out = append(out, dg)
	}
	version := d.version
	s.conn.notify("textDocument/publishDiagnostics", PublishDiagnosticsParams{URI: d.uri, Version: &version, Diagnostics: out})
}

// firstError is the first diagnostic of the module at index i, or of a module it imports, found
// depth first in import order, or nil when the whole subtree is clean.
func (a *analysis) firstError(i int, seen map[int]bool) *loader.Diagnostic {
	if i < 0 || i >= len(a.prog.Modules) || seen[i] {
		return nil
	}
	seen[i] = true
	m := a.prog.Modules[i]
	for k := range a.diags {
		if a.diags[k].Path == m.File.Path && !a.diags[k].Warning {
			return &a.diags[k]
		}
	}
	for _, imp := range m.File.Imports {
		if first := a.firstError(imp.Module, seen); first != nil {
			return first
		}
	}
	return nil
}

// diagRange is the range a diagnostic at pos covers (diag.Span): the token there when it is a
// keyword or an operator, as in a syntax error; else the innermost expression or declaration that
// starts there; else the token or word there. A diagnostic that names its end covers pos to end.
func (a *analysis) diagRange(path string, pos, end ast.Pos) Range {
	d := a.doc(path)
	if d == nil || pos.Line == 0 {
		return Range{}
	}
	var toks []token.Token
	if m, ok := a.modules[path]; ok && m.Layout != nil {
		toks = m.Layout.Tokens
	}
	from, to := diag.Span(a.file(path), toks, d.text, d.lines, pos)
	if end.Line > 0 {
		from, to = d.offsetOf(pos), d.offsetOf(end)
	}
	return Range{Start: d.position(from, a.server.utf16), End: d.position(to, a.server.utf16)}
}

// lspDiagnostic is the diagnostic dg as the server publishes it, over rng: its message with its
// help on a line of its own, and its related places as related information.
func (s *Server) lspDiagnostic(a *analysis, rng Range, dg loader.Diagnostic) Diagnostic {
	out := Diagnostic{Range: rng, Severity: 1, Code: string(dg.Code), Source: "ant", Message: dg.Msg}
	if dg.Warning {
		out.Severity = 2
	}
	if dg.Code == codes.UnusedImport || dg.Code == codes.UnusedVariable {
		out.Tags = []int{1} // editors fade what is unused
	}
	if dg.Help != "" {
		out.Message += "\nhelp: " + dg.Help
	}
	for _, r := range dg.Related {
		if loc, ok := a.location(r.Path, r.Pos, r.Pos); ok {
			out.RelatedInformation = append(out.RelatedInformation, DiagnosticRelatedInformation{Location: loc, Message: r.Msg})
		}
	}
	return out
}

// packageFile reports whether path is a project file, a lock, or a file of an ant.vendor that
// lies beside a project file (packages.md section 10). A client with no disk opens them so that
// the server can read packages (WithOpenPackages): none is analyzed on its own.
func (s *Server) packageFile(path string) bool {
	base := filepath.Base(path)
	if base == pkg.ManifestName || base == pkg.LockName || strings.HasSuffix(base, ".ant.lock") {
		return true
	}
	slashed := filepath.ToSlash(path)
	i := strings.Index(slashed, "/"+pkg.VendorName+"/")
	if i < 0 {
		return false
	}
	// slashed[:i+1] keeps the / of a project at the root, as /ant.json in the online editor
	manifest := filepath.Join(filepath.FromSlash(slashed[:i+1]), pkg.ManifestName)
	if _, open := s.byPath()[manifest]; open {
		return true
	}
	info, err := os.Stat(manifest)
	return err == nil && !info.IsDir()
}
