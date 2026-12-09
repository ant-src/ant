package lsp

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"ant-lang.org/ast"
	"ant-lang.org/internal/pkg"
	"ant-lang.org/parser"
)

// workspaceFile is a .ant file of the workspace, parsed: an open document as it is, or a file on
// disk as it was when last modified.
type workspaceFile struct {
	doc     *document
	file    *ast.File
	modTime int64
	size    int64
	version int
	// broken is set when the file has syntax errors, so that its imports may be incomplete.
	broken bool
}

// workspaceFiles lists the parsed .ant files of the workspace: every open document but the files
// of packages, and every other file under the workspace folders (walk).
func (s *Server) workspaceFiles() []*workspaceFile {
	if s.files == nil {
		s.files = map[string]*workspaceFile{}
	}
	open := s.byPath()
	var out []*workspaceFile
	for path, d := range open {
		if !strings.HasSuffix(path, ".ant") || s.packageFile(path) {
			// a project file, a lock, or a file of an ant.vendor, which the walk skips too
			continue
		}
		f := s.files[path]
		if f == nil || f.doc != d || f.version != d.version || f.version == 0 {
			parsed, _, errs := parser.ParseRecover(path, d.text)
			f = &workspaceFile{doc: d, file: parsed, version: d.version, broken: len(errs) > 0}
			s.files[path] = f
		}
		out = append(out, f)
	}
	for path := range s.files {
		if open[path] == nil {
			delete(s.files, path)
		}
	}
	for _, f := range s.walk() {
		if open[f.doc.path] == nil {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].doc.path < out[j].doc.path })
	return out
}

// walk lists the parsed .ant files under the workspace folders, skipping entries that start
// with a dot and node_modules. While the client watches the files, the last walk stands until
// it reports a change, so that completion, which asks again with each character typed, does not
// walk the folders each time.
func (s *Server) walk() []*workspaceFile {
	if s.watching && s.walked != nil && s.walkedGen == s.diskGen {
		return s.walked
	}
	if s.disk == nil {
		s.disk = map[string]*workspaceFile{}
	}
	seen := map[string]bool{}
	out := []*workspaceFile{}
	s.unreadable = nil
	for _, root := range s.roots {
		// A folder that is a symbolic link is walked through its target, which WalkDir would not
		// enter, and its files are named under the link.
		target, err := filepath.EvalSymlinks(root)
		if err != nil {
			s.unreadable = append(s.unreadable, root)
			continue
		}
		filepath.WalkDir(target, func(p string, e os.DirEntry, err error) error {
			if rel, rerr := filepath.Rel(target, p); rerr == nil {
				p = filepath.Join(root, rel)
			}
			if err != nil {
				s.unreadable = append(s.unreadable, p)
				return nil
			}
			if e.IsDir() {
				if p != root && (strings.HasPrefix(e.Name(), ".") || e.Name() == "node_modules" || pkg.SkipsVendor(p)) {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(p, ".ant") || seen[p] {
				return nil
			}
			seen[p] = true
			info, err := e.Info()
			if err != nil {
				s.unreadable = append(s.unreadable, p)
				return nil
			}
			// parsed again only when its size or modification time changed
			f := s.disk[p]
			if f == nil || f.modTime != info.ModTime().UnixNano() || f.size != info.Size() {
				src, err := os.ReadFile(p)
				if err != nil {
					s.unreadable = append(s.unreadable, p)
					return nil
				}
				parsed, _, errs := parser.ParseRecover(p, string(src))
				f = &workspaceFile{doc: newDocument(fileURI(p), 0, string(src)), file: parsed, modTime: info.ModTime().UnixNano(), size: info.Size(), broken: len(errs) > 0}
				s.disk[p] = f
			}
			out = append(out, f)
			return nil
		})
	}
	for path := range s.disk {
		if !seen[path] {
			delete(s.disk, path)
		}
	}
	sort.Strings(s.unreadable)
	s.walked, s.walkedGen = out, s.diskGen
	return out
}
