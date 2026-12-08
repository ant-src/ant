// Package store keeps packages on a machine, one directory for each tree of a version, and
// fetches them from their repositories with the git command (spec/packages.md sections 7 to 9).
package store

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"ant-lang.org/internal/pkg"
)

// A Store is a directory of packages. Its methods may be called from several goroutines.
type Store struct {
	// Dir is the store's directory. It is made when a package first enters it.
	Dir string
	// Log is where a fetch says that it fetches, in one line; nil says nothing.
	Log io.Writer
	// Offline keeps the store from running git, as the language server reads: a package the
	// store lacks is then an error whose message names ant check, which fetches.
	Offline bool
	// Env is added to the environment git runs with, which is the process's.
	Env []string

	state *state
}

// state is what the copies of a store share (With).
type state struct {
	mu      sync.Mutex
	real    string             // Dir with its links resolved, once it exists
	absent  bool               // Dir did not exist when last looked for
	remotes map[string]*remote // the address and the tags of each package asked for, until Reset
}

// New is a store in dir, which is taken from the current directory when it is not absolute. With
// "" for dir it holds nothing and fetches nothing: a machine with no directory for it.
func New(dir string) *Store {
	if dir != "" {
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
	}
	return &Store{Dir: dir, state: &state{}}
}

// DefaultDir is the store of the ant command: ANT_STORE, or ant/store in the user's directory
// for caches, the one Os.cacheDir gives.
func DefaultDir() (string, error) {
	if dir := os.Getenv("ANT_STORE"); dir != "" {
		return filepath.Abs(dir)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("no directory for the store of packages: %s; set ANT_STORE", err)
	}
	return filepath.Join(cache, "ant", "store"), nil
}

// With is the store writing its fetches to log, with the addresses and tags it has read.
func (s *Store) With(log io.Writer) *Store {
	c := *s
	c.Log = log
	return &c
}

// Reset forgets the addresses and the tags read so far, which are kept for a package until a
// command ends, or one input of a REPL.
func (s *Store) Reset() {
	s.state.mu.Lock()
	s.state.remotes, s.state.absent = nil, false
	s.state.mu.Unlock()
}

// Tree is the directory of a tree in the store: the path, @, the version, - and the hash as 64
// hexadecimal digits, with the segments of the path as directories above it, and an upper-case
// letter written as ! and the lower-case one.
func (s *Store) Tree(path, version, hash string) string {
	return filepath.Join(s.Dir, filepath.FromSlash(TreeName(path, version, hash)))
}

// Has reports whether the store holds the tree of a version with that hash.
func (s *Store) Has(path, version, hash string) bool {
	if s.Dir == "" {
		return false
	}
	info, err := os.Stat(s.Tree(path, version, hash))
	return err == nil && info.IsDir()
}

// Trees lists the hashes of the trees of a version that the store holds: the directories whose
// names differ only in the hash.
func (s *Store) Trees(path, version string) []string {
	if s.Dir == "" {
		return nil
	}
	base := filepath.Join(s.Dir, filepath.FromSlash(pkg.Escape(path))+"@"+pkg.Escape(version)+"-")
	entries, _ := os.ReadDir(filepath.Dir(base))
	var out []string
	for _, e := range entries {
		digits, ok := strings.CutPrefix(e.Name(), filepath.Base(base))
		if !ok || !e.IsDir() {
			continue
		}
		if hash, ok := pkg.HashOfHex(digits); ok {
			out = append(out, hash)
		}
	}
	sort.Strings(out)
	return out
}

// Open is the package whose tree the store holds under that hash.
func (s *Store) Open(path, version, hash string) *pkg.Package {
	dir := s.Tree(path, version, hash)
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	return &pkg.Package{Path: path, Version: version, Hash: hash, Dir: dir}
}

// Locate finds the package that holds the file at a real path, one with its links resolved,
// and the file's path from the package root. It is false for a file outside the store.
func (s *Store) Locate(file string) (*pkg.Package, string, bool) {
	root := s.realDir()
	if root == "" {
		return nil, "", false
	}
	return LocateIn(root, file)
}

// LocateIn finds the tree of a directory in the store's layout, root, that holds file, and the
// file's path from the tree's root, from the two paths alone. It is false for a file outside
// such a tree. A project's ant.vendor has the layout too.
func LocateIn(root, file string) (*pkg.Package, string, bool) {
	rel, err := filepath.Rel(root, file)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, "", false
	}
	p, tree, rest, ok := ParseTree(filepath.ToSlash(rel))
	if !ok {
		return nil, "", false
	}
	p.Dir = filepath.Join(root, filepath.FromSlash(tree))
	return p, rest, true
}

// ParseTree reads rel, a slash path from the root of a directory in the store's layout: the
// package whose tree holds it, with no Dir, the tree's own path from the root, and the rest of
// rel from the tree's root. It is false for a path that is in no tree.
func ParseTree(rel string) (p *pkg.Package, tree, rest string, ok bool) {
	elems := strings.Split(rel, "/")
	for i, elem := range elems {
		last, after, found := strings.Cut(elem, "@")
		if !found {
			continue
		}
		// the version, a dash, and the 64 digits of the hash
		if len(after) < 66 || after[len(after)-65] != '-' {
			return nil, "", "", false
		}
		hash, ok := pkg.HashOfHex(after[len(after)-64:])
		path, okPath := pkg.Unescape(strings.Join(append(append([]string(nil), elems[:i]...), last), "/"))
		version, okVersion := pkg.Unescape(after[:len(after)-65])
		if !ok || !okPath || !okVersion || pkg.CheckPath(path) != nil || pkg.CheckVersion(version) != nil {
			return nil, "", "", false
		}
		return &pkg.Package{Path: path, Version: version, Hash: hash}, strings.Join(elems[:i+1], "/"), strings.Join(elems[i+1:], "/"), true
	}
	return nil, "", "", false
}

// TreeName is the path of a tree's directory from the root of a directory in the store's
// layout, with / between its segments.
func TreeName(path, version, hash string) string {
	digits, err := pkg.HashHex(hash)
	if err != nil {
		digits = "invalid"
	}
	return pkg.Escape(path) + "@" + pkg.Escape(version) + "-" + digits
}

// Holds reports whether a real path is the store's directory or lies under it.
func (s *Store) Holds(path string) bool {
	root := s.realDir()
	if root == "" {
		return false
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

// realDir is the store's directory with its links resolved, or "" while it does not exist. That
// it does not exist is kept until a fetch makes it, or Reset, since every module of a program
// asks.
func (s *Store) realDir() string {
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	if s.state.real == "" && s.Dir != "" && !s.state.absent {
		if real, err := filepath.EvalSymlinks(s.Dir); err == nil {
			s.state.real = real
		} else {
			s.state.absent = true
		}
	}
	return s.state.real
}

// A Refused is the error for a package that is not one: its repository has no ant.json or a
// malformed one, or its tree breaks a rule for file names.
type Refused struct {
	Path, Version, Why string
}

func (e *Refused) Error() string {
	return fmt.Sprintf("%s %s is refused: %s", e.Path, e.Version, e.Why)
}

// Manifest reads the ant.json of a package in the store, which is checked whenever it is read:
// another ant may have stored a package that this one refuses.
func (s *Store) Manifest(p *pkg.Package) (*pkg.Manifest, error) {
	data, err := pkg.ReadFile(filepath.Join(p.Dir, pkg.ManifestName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, &Refused{p.Path, p.Version, "it has no ant.json"}
		}
		return nil, fmt.Errorf("cannot read the ant.json of %s %s: %s", p.Path, p.Version, err)
	}
	m, err := pkg.ParseManifest(data, pkg.OfDependency)
	if err != nil {
		return nil, &Refused{p.Path, p.Version, "its ant.json is malformed: " + err.Error()}
	}
	return m, nil
}
