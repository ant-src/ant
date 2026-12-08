package project

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"ant-lang.org/internal/pkg"
	"ant-lang.org/internal/pkg/store"
)

// files is where the steps of loading read a project, a lock and an ant.vendor: the disk, with
// real paths, or the fs.FS a host gave, with its slash paths from the root of the file system
// (packages.md section 10).
type files interface {
	stat(name string) (fs.FileInfo, error)
	// lstat does not follow a link at the end of name, where there are links.
	lstat(name string) (fs.FileInfo, error)
	readFile(name string) ([]byte, error) // at most one byte past pkg.MaxFileSize
	join(elem ...string) string
	dir(name string) string
	// real is name with its links resolved, where there are links.
	real(name string) string
	// locate finds the tree of a directory in the store's layout that holds file.
	locate(root, file string) (*pkg.Package, string, bool)
	// up is the directory above dir, and false at the top.
	up(dir string) (string, bool)
	sep() string
}

// disk is the file system of the operating system.
type disk struct{}

func (disk) lstat(name string) (fs.FileInfo, error)                { return os.Lstat(name) }
func (disk) stat(name string) (fs.FileInfo, error)                 { return os.Stat(name) }
func (disk) readFile(name string) ([]byte, error)                  { return pkg.ReadFile(name) }
func (disk) join(elem ...string) string                            { return filepath.Join(elem...) }
func (disk) dir(name string) string                                { return filepath.Dir(name) }
func (disk) sep() string                                           { return string(filepath.Separator) }
func (disk) locate(root, file string) (*pkg.Package, string, bool) { return store.LocateIn(root, file) }

func (disk) real(name string) string {
	if real, err := filepath.EvalSymlinks(name); err == nil {
		return real
	}
	return name
}

func (disk) up(dir string) (string, bool) {
	parent := filepath.Dir(dir)
	return parent, parent != dir
}

// fsys is a host's fs.FS. It has no links to resolve, and its top is ".".
type fsys struct{ fs fs.FS }

func (f fsys) stat(name string) (fs.FileInfo, error)  { return fs.Stat(f.fs, name) }
func (f fsys) lstat(name string) (fs.FileInfo, error) { return fs.Stat(f.fs, name) }
func (f fsys) readFile(name string) ([]byte, error)   { return pkg.ReadFileFS(f.fs, name) }
func (fsys) join(elem ...string) string               { return path.Join(elem...) }
func (fsys) dir(name string) string                   { return path.Dir(name) }
func (fsys) real(name string) string                  { return name }
func (fsys) sep() string                              { return "/" }

func (fsys) up(dir string) (string, bool) {
	parent := path.Dir(dir)
	return parent, dir != "." && dir != "" && parent != dir
}

func (fsys) locate(root, file string) (*pkg.Package, string, bool) {
	rel, ok := strings.CutPrefix(file, root+"/")
	if root == "." {
		rel, ok = file, true
	}
	if !ok {
		return nil, "", false
	}
	p, tree, rest, ok := store.ParseTree(rel)
	if !ok {
		return nil, "", false
	}
	p.Dir = path.Join(root, tree)
	return p, rest, true
}

// A vendorDir is a project's ant.vendor, which stands in for the store: a directory in the store's
// layout that is read and never fetched into (packages.md section 10).
type vendorDir struct {
	dir   string
	files files
}

// tree is the directory of a tree in it.
func (v *vendorDir) tree(path, version, hash string) string {
	return v.files.join(v.dir, store.TreeName(path, version, hash))
}

// has reports whether it holds the tree of a version with that hash.
func (v *vendorDir) has(path, version, hash string) bool {
	info, err := v.files.stat(v.tree(path, version, hash))
	return err == nil && info.IsDir()
}

// open is the package whose tree it holds under that hash.
func (v *vendorDir) open(path, version, hash string) *pkg.Package {
	return &pkg.Package{Path: path, Version: version, Hash: hash, Dir: v.files.real(v.tree(path, version, hash))}
}
