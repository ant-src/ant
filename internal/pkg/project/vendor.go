package project

import (
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"ant-lang.org/internal/pkg"
	"ant-lang.org/internal/pkg/store"
)

// vendorAttributes is what ant.vendor/.gitattributes holds: git changes no byte of a tree at a
// checkout, whatever the project's own .gitattributes say.
const vendorAttributes = "* -text -filter -ident -working-tree-encoding\n"

// Vendor is ant vendor: it copies the tree of every line of the project's lock into ant.vendor
// beside the project file, keeps a tree that is there and whole, and removes the trees that no
// line names (packages.md section 10). It prints + path version for a tree written and
// - path version for one removed, in the order of the lock.
func (c *Command) Vendor() error {
	file, m, err := c.project()
	if err != nil {
		return err
	}
	if file == "" {
		return errNoProject
	}
	var lines []pkg.Locked
	if reqs := m.Requirements(); len(reqs) > 0 {
		lockFile := filepath.Join(filepath.Dir(file), pkg.LockName)
		data, err := pkg.ReadFile(lockFile)
		if os.IsNotExist(err) {
			return fmt.Errorf("the project has dependencies and no %s beside its %s: run ant lock, which writes it", pkg.LockName, pkg.ManifestName)
		}
		if err != nil {
			return fmt.Errorf("%s: the lock cannot be read: %s", c.show(lockFile), reason(err))
		}
		lock, err := pkg.ParseLock(data)
		if err != nil {
			return fmt.Errorf("%s: the lock is malformed: %s", c.show(lockFile), err)
		}
		if err := lock.InDate(pkg.Digest(reqs)); err != nil {
			return fmt.Errorf("%s: the lock is out of date: %s; run ant lock, which selects again", c.show(lockFile), err)
		}
		// A built-in package has no tree: nothing is copied for its line (section 12).
		for _, l := range lock.Lines {
			if !l.Builtin() {
				lines = append(lines, l)
			}
		}
	}

	dir := filepath.Join(filepath.Dir(file), pkg.VendorName)
	// ant.vendor may be a link, as the store's directory may (packages.md section 10). The
	// searches below run in what it names, and the link itself stays.
	linked := false
	if info, err := os.Lstat(dir); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			dir, linked = real, true
		}
	}
	vendor := store.New(dir)
	tmp := filepath.Join(dir, "tmp")
	removeAll(tmp) // what a killed run left
	defer removeAll(tmp)

	type change struct {
		path, version string
		sign          byte
	}
	var changes []change
	want := map[string]bool{}
	for _, l := range lines {
		tree := vendor.Tree(l.Path, l.Version, l.Hash)
		want[tree] = true
		if whole(tree, l.Hash) {
			continue
		}
		if err := removeAll(tree); err != nil {
			return fmt.Errorf("cannot remove %s: %s", c.show(tree), reason(err))
		}
		src, err := c.storeTree(l)
		if err != nil {
			return err
		}
		if err := copyTree(src.Dir, tree, tmp); err != nil {
			return fmt.Errorf("cannot write %s: %s", c.show(tree), reason(err))
		}
		changes = append(changes, change{l.Path, l.Version, '+'})
		c.vendorWarnings(l, tree)
	}

	// The trees that no line names. The search does not go below a tree, so a tree that holds
	// an ant.vendor of its own keeps it.
	var stale []string
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() || path == dir || path == tmp {
			if path == tmp {
				return filepath.SkipDir
			}
			return nil
		}
		p, rel, ok := store.LocateIn(dir, filepath.Join(path, "_"))
		if !ok || rel != "_" {
			return nil
		}
		if !want[path] {
			stale = append(stale, path)
			changes = append(changes, change{p.Path, p.Version, '-'})
		}
		return filepath.SkipDir
	})
	for _, tree := range stale {
		if err := removeAll(tree); err != nil {
			return fmt.Errorf("cannot remove %s: %s", c.show(tree), reason(err))
		}
		// the directories of its path that are then left empty
		for d := filepath.Dir(tree); d != dir && strings.HasPrefix(d, dir+string(filepath.Separator)); d = filepath.Dir(d) {
			if os.Remove(d) != nil {
				break
			}
		}
	}

	attributes := filepath.Join(dir, ".gitattributes")
	if len(lines) > 0 {
		// Only a regular file is read. Anything else at the name, as a link to a file of
		// another project or a FIFO, is removed and not followed: a file that was there is
		// replaced (packages.md section 10).
		info, err := os.Lstat(attributes)
		same := false
		if err == nil && info.Mode().IsRegular() && info.Size() == int64(len(vendorAttributes)) {
			have, err := os.ReadFile(attributes)
			same = err == nil && string(have) == vendorAttributes
		}
		if !same {
			if err == nil && !info.Mode().IsRegular() {
				if err := removeAll(attributes); err != nil {
					return fmt.Errorf("cannot remove %s: %s", c.show(attributes), reason(err))
				}
			}
			if err := os.WriteFile(attributes, []byte(vendorAttributes), 0o666); err != nil {
				return fmt.Errorf("cannot write %s: %s", c.show(attributes), reason(err))
			}
		}
	} else {
		os.Remove(attributes)
	}
	removeAll(tmp)
	if !linked {
		os.Remove(dir) // when nothing is left in it
	}

	sort.SliceStable(changes, func(i, j int) bool {
		if changes[i].path != changes[j].path {
			return changes[i].path < changes[j].path
		}
		return pkg.Compare(changes[i].version, changes[j].version) < 0
	})
	if c.Stdout != nil {
		for _, ch := range changes {
			fmt.Fprintf(c.Stdout, "%c %s %s\n", ch.sign, ch.path, ch.version)
		}
	}
	return nil
}

// storeTree is the tree of a lock line in the machine's store, fetched into it first under the
// hash of the line when the store lacks it.
func (c *Command) storeTree(l pkg.Locked) (*pkg.Package, error) {
	s := c.Packages.Store
	if s.Has(l.Path, l.Version, l.Hash) {
		return s.Open(l.Path, l.Version, l.Hash), nil
	}
	p, err := s.Fetch(l.Path, l.Version, l.Hash)
	if err != nil {
		return nil, fmt.Errorf("%s", fetchError(err, l.Path, l.Version))
	}
	return p, nil
}

// vendorWarnings says on standard error that a tree holds a file that git or Go reads: a
// .gitattributes, which wins over ant.vendor's own; a .gitignore, which keeps files of the tree
// out of the project's commit; and a go.mod, which makes the tree a Go module of its own that
// go:embed does not enter. The tree is not changed: its hash covers the file.
func (c *Command) vendorWarnings(l pkg.Locked, tree string) {
	if c.Stderr == nil {
		return
	}
	why := map[string]string{
		".gitattributes": "which wins over ant.vendor/.gitattributes, so a checkout may change its line endings",
		".gitignore":     "which keeps files of the tree out of the project's commit",
		"go.mod":         "which makes the tree a Go module of its own, which go:embed does not enter",
	}
	var found []string
	filepath.WalkDir(tree, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && why[d.Name()] != "" {
			rel, _ := filepath.Rel(tree, path)
			found = append(found, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(found)
	for _, f := range found {
		fmt.Fprintf(c.Stderr, "ant: warning: %s %s holds %s, %s\n", l.Path, l.Version, f, why[filepath.Base(f)])
	}
}

// whole reports whether the directory of a tree holds exactly the tree of that hash: only
// regular files and directories, and files whose hash is the hash.
func whole(tree, hash string) bool {
	if info, err := os.Lstat(tree); err != nil || !info.IsDir() {
		return false
	}
	sums := map[string][sha256.Size]byte{}
	ok := true
	err := filepath.WalkDir(tree, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			ok = false
			return filepath.SkipAll
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return err
		}
		rel, err := filepath.Rel(tree, path)
		if err != nil {
			return err
		}
		var sum [sha256.Size]byte
		copy(sum[:], h.Sum(nil))
		sums[filepath.ToSlash(rel)] = sum
		return nil
	})
	return err == nil && ok && pkg.Hash(sums) == hash
}

// copyTree copies the regular files of src into a new directory under tmp and renames it to dst,
// as a tree enters the store. The files are not made read-only: git does not keep that, and a
// later run has to remove them.
func copyTree(src, dst, tmp string) error {
	if err := os.MkdirAll(tmp, 0o777); err != nil {
		return err
	}
	work, err := os.MkdirTemp(tmp, "")
	if err != nil {
		return err
	}
	err = filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		out := filepath.Join(work, rel)
		if err := os.MkdirAll(filepath.Dir(out), 0o777); err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(out, data, 0o666)
	})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o777); err != nil {
		return err
	}
	return os.Rename(work, dst)
}

// removeAll removes a directory and what it holds, making each directory writable first, since
// a tree copied by hand from the store may hold read-only ones.
func removeAll(dir string) error {
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			os.Chmod(path, 0o777)
		}
		return nil
	})
	return os.RemoveAll(dir)
}
