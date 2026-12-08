package store

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/mod/module"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"ant-lang.org/internal/pkg"
)

// remote is what git ls-remote said of a package's repository: the address that answered and
// the versions its tags name.
type remote struct {
	url    string
	format string // the object format of the repository, sha1 or sha256
	tags   map[string]bool
	err    error
}

// ErrOffline is the error of a store that does not fetch, for what it would have to.
var ErrOffline = errors.New("the store does not fetch")

// Versions lists the versions of a package: those that the tags of its repository name.
func (s *Store) Versions(path string) ([]string, error) {
	r, err := s.remote(path)
	if err != nil {
		return nil, fmt.Errorf("cannot list the versions of %s: %w", path, err)
	}
	out := make([]string, 0, len(r.tags))
	for v := range r.tags {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return pkg.Compare(out[i], out[j]) < 0 })
	return out, nil
}

// remote lists the tags of a package's repository, once until Reset. The address is https://
// and the path, and when git fails there, the same with .git at the end; when neither answers,
// the first failure is the error.
func (s *Store) remote(path string) (*remote, error) {
	if s.Offline {
		return nil, ErrOffline
	}
	s.state.mu.Lock()
	r := s.state.remotes[path]
	s.state.mu.Unlock()
	if r != nil {
		return r, r.err
	}
	r = &remote{url: "https://" + path, tags: map[string]bool{}}
	list := func(url string) ([]byte, error) {
		return s.git("", nil, "ls-remote", "-q", "--tags", "--refs", "--end-of-options", url)
	}
	out, err := list(r.url)
	if err != nil {
		var again error
		if out, again = list(r.url + ".git"); again == nil {
			r.url += ".git"
			err = nil
		}
	}
	r.err = err
	for _, line := range strings.Split(string(out), "\n") {
		id, ref, ok := strings.Cut(line, "\t")
		tag, isTag := strings.CutPrefix(ref, "refs/tags/")
		if !ok || !isTag {
			continue
		}
		// The format is written out when the repository is made, since a default in the user's
		// git settings would otherwise decide, and a fetch into the other format fails.
		if r.format = "sha1"; len(id) == 64 {
			r.format = "sha256"
		}
		if v, ok := pkg.FromTag(tag); ok {
			r.tags[v] = true
		}
	}
	s.state.mu.Lock()
	if s.state.remotes == nil {
		s.state.remotes = map[string]*remote{}
	}
	s.state.remotes[path] = r
	s.state.mu.Unlock()
	return r, r.err
}

// gitPlace are the variables that say where git's repository and its parts are, which a process
// that ant runs in, such as a git hook, may have set for a repository of its own.
var gitPlace = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_IMPLICIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_QUARANTINE_PATH", "GIT_COMMON_DIR", "GIT_NAMESPACE", "GIT_SHALLOW_FILE",
	"GIT_GRAFT_FILE", "GIT_PREFIX"}

// command is git with the environment of the process. Git's own prompts are off where the user
// has not set them, so a login that is refused is an error and not a question.
//
// Git reads the settings of the user and of the system, and never those of a repository around
// the current directory: they would apply to the listing of the tags and not to the fetch, and a
// directory that was unpacked from somewhere may hold a repository that is not the user's. So
// git is told its repository: repo, or with none a path that is no repository.
func (s *Store) command(repo string, args ...string) *exec.Cmd {
	if repo != "" {
		args = append([]string{"-C", repo}, args...)
	}
	cmd := exec.Command("git", args...)
	set := map[string]bool{}
	for _, kv := range append(os.Environ(), s.Env...) {
		name, _, _ := strings.Cut(kv, "=")
		keep := true
		for _, place := range gitPlace {
			if strings.EqualFold(name, place) {
				keep = false
			}
		}
		if keep {
			cmd.Env = append(cmd.Env, kv)
			set[strings.ToUpper(name)] = true
		}
	}
	if !set["GIT_TERMINAL_PROMPT"] {
		cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0")
	}
	if !set["GCM_INTERACTIVE"] {
		cmd.Env = append(cmd.Env, "GCM_INTERACTIVE=never")
	}
	if repo == "" {
		repo = os.DevNull
	}
	cmd.Env = append(cmd.Env, "GIT_DIR="+repo)
	return cmd
}

// git runs git and returns what it wrote to standard output. A failure holds what it wrote to
// standard error.
func (s *Store) git(repo string, stdin io.Reader, args ...string) ([]byte, error) {
	cmd := s.command(repo, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, gitError(err, stderr.String())
	}
	return stdout.Bytes(), nil
}

func gitError(err error, stderr string) error {
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New("git is not installed: a package is fetched with the git command")
	}
	if msg := strings.TrimSpace(stderr); msg != "" {
		return errors.New("git: " + strings.ReplaceAll(msg, "\n", "\n  "))
	}
	return fmt.Errorf("git: %s", err)
}

// A Mismatch is the error of a fetch whose tree does not have the hash that was asked for: the
// tag was moved, or the lock was changed. The tree is dropped. Manifest is its ant.json, for a
// command that reads a version it may not select (packages.md section 6).
type Mismatch struct {
	Path, Version, Got, Want string
	Manifest                 *pkg.Manifest
}

func (e *Mismatch) Error() string {
	return fmt.Sprintf("cannot fetch %s %s: its tree has the hash %s, and the lock has %s: the tag was moved, or the lock was changed",
		e.Path, e.Version, e.Got, e.Want)
}

// Fetch fetches a version of a package from its repository and enters its tree into the store.
// When want is a hash, the tree must have it: a tree that does not is dropped and never enters
// the store, which is a *Mismatch, and neither does a package that is refused.
func (s *Store) Fetch(path, version, want string) (*pkg.Package, error) {
	fail := func(err error) (*pkg.Package, error) {
		var refused *Refused
		var mismatch *Mismatch
		if errors.As(err, &refused) || errors.As(err, &mismatch) || errors.Is(err, ErrOffline) {
			return nil, err
		}
		return nil, fmt.Errorf("cannot fetch %s %s: %w", path, version, err)
	}
	if s.Dir == "" && !s.Offline {
		return fail(errors.New("there is no directory for the store of packages: set ANT_STORE to one"))
	}
	r, err := s.remote(path)
	if err != nil {
		return fail(err)
	}
	if !r.tags[version] {
		return fail(fmt.Errorf("the repository has no tag v%s", version))
	}
	if s.Log != nil {
		fmt.Fprintf(s.Log, "ant: fetching %s %s\n", path, version)
	}
	if err := os.MkdirAll(filepath.Join(s.Dir, "tmp"), 0o777); err != nil {
		return fail(err)
	}
	sweep(filepath.Join(s.Dir, "tmp"), time.Now().Add(-sweepAge))
	s.state.mu.Lock()
	s.state.absent = false
	s.state.mu.Unlock()
	tmp, err := os.MkdirTemp(filepath.Join(s.Dir, "tmp"), "")
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(tmp)

	// One version, into an empty repository of its own. A server of plain files cannot give
	// one commit, so the fetch runs again for all of them; the tree is the same.
	repo, ref := filepath.Join(tmp, "repo"), "refs/tags/v"+version
	if _, err := s.git("", nil, "init", "-q", "--bare", "--object-format="+r.format, repo); err != nil {
		return fail(err)
	}
	if _, err := s.git(repo, nil, "fetch", "-q", "-f", "--depth=1", "--no-tags", "--end-of-options", r.url, ref+":"+ref); err != nil {
		if _, err := s.git(repo, nil, "fetch", "-q", "-f", "--no-tags", "--end-of-options", r.url, ref+":"+ref); err != nil {
			return fail(err)
		}
	}

	// Its files as they are committed: the list, then the bytes of each. Neither command reads
	// a setting or an attribute.
	list, err := s.git(repo, nil, "ls-tree", "-r", "-z", "--full-tree", "--end-of-options", ref)
	if err != nil {
		return fail(err)
	}
	var files, ids []string
	for _, entry := range strings.Split(string(list), "\x00") {
		meta, name, ok := strings.Cut(entry, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 3 {
			continue
		}
		// Regular files only: a symlink (120000) and a submodule (160000) are left out.
		if fields[0] == "100644" || fields[0] == "100755" {
			files, ids = append(files, name), append(ids, fields[2])
		}
	}
	if err := checkNames(files); err != nil {
		return fail(&Refused{path, version, err.Error()})
	}
	if !contains(files, pkg.ManifestName) {
		return fail(&Refused{path, version, "its repository has no ant.json, so it is not a package"})
	}
	tree := filepath.Join(tmp, "tree")
	sums, err := s.write(repo, tree, files, ids)
	if err != nil {
		return fail(err)
	}
	hash := pkg.Hash(sums)
	p := &pkg.Package{Path: path, Version: version, Hash: hash, Dir: tree}
	m, err := s.Manifest(p)
	if err != nil {
		return fail(err)
	}
	if want != "" && hash != want {
		return fail(&Mismatch{Path: path, Version: version, Got: hash, Want: want, Manifest: m})
	}

	// The files are made read-only and the directory is renamed into place. When another
	// process got there first, the rename fails and the new directory is dropped.
	for _, name := range files {
		os.Chmod(filepath.Join(tree, filepath.FromSlash(name)), 0o444)
	}
	dir := s.Tree(path, version, hash)
	if err := os.MkdirAll(filepath.Dir(dir), 0o777); err != nil {
		return fail(err)
	}
	if err := os.Rename(tree, dir); err != nil && !s.Has(path, version, hash) {
		return fail(err)
	}
	return s.Open(path, version, hash), nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// write reads the bytes of each file from git cat-file and writes them under dir, each file
// created new and never over one that is there. It returns the SHA-256 of each, taken from the
// same bytes and not read back from the disk.
func (s *Store) write(repo, dir string, files, ids []string) (map[string][sha256.Size]byte, error) {
	cmd := s.command(repo, "cat-file", "--batch")
	var stderr bytes.Buffer
	cmd.Stdin, cmd.Stderr = strings.NewReader(strings.Join(ids, "\n")+"\n"), &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, gitError(err, "")
	}
	sums := map[string][sha256.Size]byte{}
	out := bufio.NewReaderSize(stdout, 1<<16)
	read := func() error {
		for i, name := range files {
			// object type size, a newline, the bytes, and a newline
			header, err := out.ReadString('\n')
			fields := strings.Fields(header)
			if err != nil || len(fields) != 3 || fields[0] != ids[i] || fields[1] != "blob" {
				return fmt.Errorf("git cat-file gave %q for %s", strings.TrimSpace(header), name)
			}
			size, err := strconv.ParseInt(fields[2], 10, 64)
			if err != nil {
				return fmt.Errorf("git cat-file gave %q for %s", strings.TrimSpace(header), name)
			}
			dest := filepath.Join(dir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(dest), 0o777); err != nil {
				return unwritten(name, err)
			}
			f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
			if errors.Is(err, fs.ErrExist) {
				return fmt.Errorf("this disk cannot hold the file %q beside another file of the tree: it takes the two names for one", name)
			}
			if err != nil {
				return unwritten(name, err)
			}
			h := sha256.New()
			_, err = io.CopyN(io.MultiWriter(f, h), out, size)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return unwritten(name, err)
			}
			if b, err := out.ReadByte(); err != nil || b != '\n' {
				return fmt.Errorf("git cat-file ended %s early", name)
			}
			sums[name] = [sha256.Size]byte(h.Sum(nil))
		}
		return nil
	}
	err = read()
	if err != nil {
		io.Copy(io.Discard, out)
	}
	if werr := cmd.Wait(); werr != nil && err == nil {
		err = gitError(werr, stderr.String())
	}
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		// an empty tree has no directory yet
		if err := os.MkdirAll(dir, 0o777); err != nil {
			return nil, err
		}
	}
	return sums, nil
}

// unwritten is the error for a file of a tree that could not be written, without its place under
// tmp, which is gone when the message is read.
func unwritten(name string, err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return fmt.Errorf("cannot write the file %q: %s", name, err)
}

// checkNames reports why a machine could not hold a tree, or should not. A file's path has to be
// one that every system can write, by Go's rule for a file of a module, with no segment that
// ends in a space, which Windows drops. No segment is .git in any letter case: git would take
// the directory around it for a repository, and run what its settings name. And no two paths, of
// a file or of a directory above one, may be the same to a disk that does not tell case apart.
func checkNames(files []string) error {
	folded := map[string]string{}
	for _, name := range files {
		if err := module.CheckFilePath(name); err != nil {
			return fmt.Errorf("the file %q has a name that not every system can write: %s", name, reason(err))
		}
		for _, seg := range strings.Split(name, "/") {
			if strings.HasSuffix(seg, " ") {
				return fmt.Errorf("the file %q has a name that not every system can write: a segment ends in a space", name)
			}
			if strings.EqualFold(seg, ".git") {
				return fmt.Errorf("the file %q is in a tree that git would take for a repository: no file or directory of a package is named .git", name)
			}
		}
		for p := name; p != "."; p = path.Dir(p) {
			fold := fold(p)
			if other, ok := folded[fold]; ok && other != p {
				return fmt.Errorf("%q and %q differ only in letter case, or in how one letter is written, and a disk that does not tell case apart cannot hold both", other, p)
			}
			folded[fold] = p
		}
	}
	return nil
}

// reason is the error of module.CheckFilePath without the path, which the message already has.
func reason(err error) string {
	var ipe *module.InvalidPathError
	if errors.As(err, &ipe) && ipe.Err != nil {
		return ipe.Err.Error()
	}
	return err.Error()
}

// fold maps a path to a text that is the same for the paths a disk may take for one: those that
// are equal without regard to letter case, by Unicode's canonical caseless matching. So are
// straße and strasse, and a letter of Hangul written as one character and as its parts.
func fold(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return norm.NFD.String(cases.Fold().String(norm.NFD.String(s)))
		}
	}
	return strings.ToLower(s)
}

// sweepAge is how old an entry of tmp has to be before a fetch removes it.
const sweepAge = 24 * time.Hour

// sweep removes the entries of tmp that a killed fetch left: those last changed before cutoff.
// A failure is ignored, and an entry that another process removed first is no failure. The
// files of a fetch may be read-only, and git makes some directories so, so each directory is
// made writable before what it holds is removed.
func sweep(tmp string, cutoff time.Time) {
	entries, err := os.ReadDir(tmp)
	if err != nil {
		return
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.ModTime().Before(cutoff) {
			continue
		}
		dir := filepath.Join(tmp, e.Name())
		filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				os.Chmod(path, 0o777)
			}
			return nil
		})
		os.RemoveAll(dir)
	}
}
