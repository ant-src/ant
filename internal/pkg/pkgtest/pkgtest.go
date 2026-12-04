// Package pkgtest makes git repositories for the tests of packages: a directory of them stands
// for https://example.test/, through git's own settings, so no test needs a network and ant
// needs no setting for it (spec/packages.md section 7).
package pkgtest

import (
	"crypto/sha256"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"ant-lang.org/internal/pkg"
)

// Host is the host the repositories are fetched from: the package at Host/name is the
// repository name.
const Host = "example.test"

// Repos is a directory of git repositories.
type Repos struct {
	t testing.TB
	// Dir holds the repositories, each a directory with a work tree.
	Dir string
	// Env is the environment that points https://example.test/ at Dir and keeps the machine's
	// own git settings out: what a store runs git with.
	Env []string
}

// New makes an empty directory of repositories. It skips the test when git is not installed.
func New(t testing.TB) *Repos {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &Repos{t: t, Dir: dir, Env: Env("file://"+filepath.ToSlash(dir)+"/", "")}
}

// Env is the environment that points https://example.test/ at base, an address that ends in a
// slash, with global as the user's git settings, or none when it is "".
func Env(base, global string) []string {
	if global == "" {
		global = os.DevNull
	}
	return []string{
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=url." + base + ".insteadOf",
		"GIT_CONFIG_VALUE_0=https://" + Host + "/",
		"GIT_CONFIG_GLOBAL=" + global,
		"GIT_CONFIG_NOSYSTEM=1",
	}
}

// Git runs git in the repository name, making it first when it does not exist, and returns
// what it printed.
func (r *Repos) Git(name string, args ...string) string {
	r.t.Helper()
	dir := filepath.Join(r.Dir, filepath.FromSlash(name))
	if _, err := os.Stat(dir); err != nil {
		if err := os.MkdirAll(dir, 0o777); err != nil {
			r.t.Fatal(err)
		}
		r.run(dir, "init", "-q", "-b", "main")
	}
	return r.run(dir, args...)
}

func (r *Repos) run(dir string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.test", "GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.test",
		"GIT_AUTHOR_DATE=2026-12-04T00:00:00Z", "GIT_COMMITTER_DATE=2026-12-04T00:00:00Z")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// Commit makes the files the whole tree of the repository name, each a path mapped to its
// text, and commits them.
func (r *Repos) Commit(name string, files map[string]string) {
	r.t.Helper()
	r.Git(name, "rm", "-rqf", "--ignore-unmatch", ".")
	dir := filepath.Join(r.Dir, filepath.FromSlash(name))
	for p, text := range files {
		dest := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(dest), 0o777); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(dest, []byte(text), 0o666); err != nil {
			r.t.Fatal(err)
		}
	}
	r.Git(name, "add", "-A")
	r.Git(name, "commit", "-q", "--allow-empty", "-m", "commit")
}

// Tag commits the files as the whole tree of the repository name and tags the commit as the
// version, moving the tag when it exists. A file ant.json of "{}" is added when there is none.
func (r *Repos) Tag(name, version string, files map[string]string) {
	r.t.Helper()
	all := map[string]string{"ant.json": "{}\n"}
	for p, text := range files {
		all[p] = text
	}
	r.Commit(name, all)
	r.Git(name, "tag", "-f", "v"+version)
}

// Fill enters a version of a package into the store in dir from files, each a path mapped to
// its text, as a fetch would, and returns the hash of the tree: a store filled in advance, for
// a test that runs no git. A file ant.json of "{}" is added when there is none.
func Fill(t testing.TB, dir, path, version string, files map[string]string) string {
	t.Helper()
	all := map[string]string{pkg.ManifestName: "{}\n"}
	for p, text := range files {
		all[p] = text
	}
	sums := map[string][sha256.Size]byte{}
	for p, text := range all {
		sums[p] = sha256.Sum256([]byte(text))
	}
	hash := pkg.Hash(sums)
	// the directory of the tree, as the store names it (packages.md section 8)
	digits, err := pkg.HashHex(hash)
	if err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(dir, filepath.FromSlash(pkg.Escape(path))+"@"+pkg.Escape(version)+"-"+digits)
	for p, text := range all {
		dest := filepath.Join(tree, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(dest), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, []byte(text), 0o444); err != nil {
			t.Fatal(err)
		}
	}
	return hash
}

// FillFrom enters every directory under lib whose name is path@version into the store in dir,
// with the files it holds, as Fill does. It is how the programs under tests/packages and the
// examples of the documentation get their packages.
func FillFrom(t testing.TB, dir, lib string) {
	t.Helper()
	filled := 0
	err := filepath.WalkDir(lib, func(tree string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(lib, tree)
		if err != nil {
			return err
		}
		path, version, ok := strings.Cut(filepath.ToSlash(rel), "@")
		if !ok {
			return nil
		}
		files := map[string]string{}
		err = filepath.WalkDir(tree, func(file string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			name, err := filepath.Rel(tree, file)
			if err != nil {
				return err
			}
			text, err := os.ReadFile(file)
			files[filepath.ToSlash(name)] = string(text)
			return err
		})
		if err != nil {
			return err
		}
		Fill(t, dir, path, version, files)
		filled++
		return filepath.SkipDir
	})
	if err != nil {
		t.Fatal(err)
	}
	if filled == 0 {
		t.Fatalf("no packages under %s", lib)
	}
}

// Lock is the text of a lock for the requirements, which holds the lines given: each a path, a
// version and a hash.
func Lock(reqs []pkg.Requirement, lines ...pkg.Locked) string {
	pkg.Sort(lines)
	return string(pkg.FormatLock(pkg.Digest(reqs), lines))
}
