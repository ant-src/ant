package store

import (
	"crypto/sha256"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"ant-lang.org/internal/pkg"
	"ant-lang.org/internal/pkg/pkgtest"
)

// example is the tree of packages.md section 9, and its hash.
var example = map[string]string{
	"ant.json":  "{}\n",
	"lib.ant":   "export let answer = 42\n",
	"lib/a.ant": "export let name = \"a\"\n",
}

const exampleHash = "h1:AO1yx/v9C3zBo5RDHQ26HmitS7tF3n56nJOYdBN/nEU="

func newStore(t *testing.T, repos *pkgtest.Repos) *Store {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := New(filepath.Join(dir, "store"))
	s.Env = repos.Env
	return s
}

func hashOf(files map[string]string) string {
	sums := map[string][sha256.Size]byte{}
	for p, text := range files {
		sums[p] = sha256.Sum256([]byte(text))
	}
	return pkg.Hash(sums)
}

func TestFetch(t *testing.T) {
	repos := pkgtest.New(t)
	repos.Tag("lib", "1.0.0", example)
	s := newStore(t, repos)
	var log strings.Builder
	s = s.With(&log)

	p, err := s.Fetch("example.test/lib", "1.0.0", "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Hash != exampleHash {
		t.Errorf("hash = %s, want %s", p.Hash, exampleHash)
	}
	want := filepath.Join(s.Dir, "example.test", "lib@1.0.0-00ed72c7fbfd0b7cc1a394431d0dba1e68ad4bbb45de7e7a9c939874137f9c45")
	if p.Dir != want {
		t.Errorf("dir = %s, want %s", p.Dir, want)
	}
	if log.String() != "ant: fetching example.test/lib 1.0.0\n" {
		t.Errorf("a fetch says %q", log.String())
	}
	for name, text := range example {
		file := filepath.Join(p.Dir, filepath.FromSlash(name))
		got, err := os.ReadFile(file)
		if err != nil || string(got) != text {
			t.Errorf("%s = %q, %v", name, got, err)
		}
		if info, err := os.Stat(file); err == nil && runtime.GOOS != "windows" && info.Mode().Perm() != 0o444 {
			t.Errorf("%s has mode %v, want read-only", name, info.Mode().Perm())
		}
	}
	if got := s.Trees("example.test/lib", "1.0.0"); len(got) != 1 || got[0] != exampleHash {
		t.Errorf("Trees = %v", got)
	}
	if !s.Has("example.test/lib", "1.0.0", exampleHash) || s.Has("example.test/lib", "1.0.0", hashOf(nil)) {
		t.Error("Has is wrong")
	}
	if entries, _ := os.ReadDir(filepath.Join(s.Dir, "tmp")); len(entries) != 0 {
		t.Errorf("tmp holds %d entries after a fetch", len(entries))
	}
	found, file, ok := s.Locate(filepath.Join(p.Dir, "lib", "a.ant"))
	if !ok || found.Path != "example.test/lib" || found.Version != "1.0.0" || found.Hash != exampleHash || found.Dir != p.Dir || file != "lib/a.ant" {
		t.Errorf("Locate = %+v, %q, %v", found, file, ok)
	}
	if _, _, ok := s.Locate(filepath.Join(repos.Dir, "lib", "lib.ant")); ok {
		t.Error("Locate finds a file outside the store")
	}
	if _, _, ok := s.Locate(filepath.Join(s.Dir, "tmp", "x")); ok {
		t.Error("Locate finds a file under tmp")
	}
	if m, err := s.Manifest(p); err != nil || m.Main != "" {
		t.Errorf("Manifest = %+v, %v", m, err)
	}

	// A second fetch of what the store holds changes nothing.
	if again, err := s.Fetch("example.test/lib", "1.0.0", exampleHash); err != nil || again.Dir != p.Dir {
		t.Errorf("a second fetch = %+v, %v", again, err)
	}
	if got := s.Trees("example.test/lib", "1.0.0"); len(got) != 1 {
		t.Errorf("Trees after a second fetch = %v", got)
	}
}

func TestVersions(t *testing.T) {
	repos := pkgtest.New(t)
	repos.Tag("lib", "1.0.0", nil)
	repos.Tag("lib", "1.2.0-rc.1", nil)
	repos.Tag("lib", "1.10.0", nil)
	repos.Tag("lib", "0.9.0", nil)
	repos.Git("lib", "tag", "v1.2")
	repos.Git("lib", "tag", "v2.0.0+build")
	repos.Git("lib", "tag", "release")
	// A tag made with a message, which git ls-remote lists a second time unless --refs is given.
	repos.Git("lib", "tag", "-a", "-m", "three", "v3.0.0")
	s := newStore(t, repos)
	got, err := s.Versions("example.test/lib")
	if err != nil {
		t.Fatal(err)
	}
	if want := "0.9.0 1.0.0 1.2.0-rc.1 1.10.0 3.0.0"; strings.Join(got, " ") != want {
		t.Errorf("Versions = %v, want %s", got, want)
	}
	p, err := s.Fetch("example.test/lib", "3.0.0", "")
	if err != nil {
		t.Fatalf("a tag made with a message: %v", err)
	}
	if p.Hash != hashOf(map[string]string{"ant.json": "{}\n"}) {
		t.Errorf("a tag made with a message gives the hash %s", p.Hash)
	}

	_, err = s.Fetch("example.test/lib", "1.5.0", "")
	if err == nil || !strings.Contains(err.Error(), "no tag v1.5.0") || !strings.Contains(err.Error(), "example.test/lib 1.5.0") {
		t.Errorf("a version that has no tag: %v", err)
	}
	if _, err := s.Versions("example.test/none"); err == nil || !strings.Contains(err.Error(), "example.test/none") {
		t.Errorf("a path that names no repository: %v", err)
	}
	if _, err := s.Fetch("example.test/none", "1.0.0", ""); err == nil || !strings.Contains(err.Error(), "git:") {
		t.Errorf("a fetch from no repository: %v", err)
	}
}

func TestRefused(t *testing.T) {
	repos := pkgtest.New(t)
	repos.Commit("bare", map[string]string{"lib.ant": "export let a = 1\n"})
	repos.Git("bare", "tag", "v1.0.0")
	repos.Tag("bad", "1.0.0", map[string]string{"ant.json": `{"main": "../x.ant"}`})
	repos.Tag("names", "1.0.0", map[string]string{"a'b.ant": "let a = 1\n"})
	repos.Tag("device", "1.0.0", map[string]string{"dir/aux.ant": "let a = 1\n"})
	s := newStore(t, repos)
	for name, want := range map[string]string{"bare": "no ant.json", "bad": "malformed", "names": "not every system", "device": "not every system"} {
		_, err := s.Fetch("example.test/"+name, "1.0.0", "")
		var refused *Refused
		if !errors.As(err, &refused) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want it refused for %q", name, err, want)
		}
		if got := s.Trees("example.test/"+name, "1.0.0"); len(got) != 0 {
			t.Errorf("%s entered the store", name)
		}
	}
	if err := checkNames([]string{"a/B.ant", "a/b.ant"}); err == nil {
		t.Error("two names that differ only in case are taken")
	}
	if err := checkNames([]string{"A/x.ant", "a/y.ant"}); err == nil {
		t.Error("two directories that differ only in case are taken")
	}
	if err := checkNames([]string{"É.ant", "é.ant"}); err == nil {
		t.Error("two names that differ only in the case of a letter outside ASCII are taken")
	}
	if err := checkNames([]string{"a/x.ant", "a/y.ant", "b c/.hidden", "ü.ant", ".github/x", "git/config", "a.git/x", ".gitignore"}); err != nil {
		t.Errorf("good names are refused: %v", err)
	}
	// What a disk may take for one name: full case folding, and the two ways to write a letter.
	for _, pair := range [][]string{{"straße.ant", "strasse.ant"}, {"ﬁ.ant", "fi.ant"}, {"한.ant", "\u1112\u1161\u11ab.ant"}, {"ǅ/x", "ǆ/y"}} {
		if err := checkNames(pair); err == nil {
			t.Errorf("%q and %q are taken together", pair[0], pair[1])
		}
	}
	// What git would take for a repository, and a name that Windows changes.
	for _, name := range []string{".git/config", "lib/.GIT/config", ".Git", "a/.git", "a /x.ant", "x.ant "} {
		if err := checkNames([]string{"ant.json", name}); err == nil {
			t.Errorf("%q is taken", name)
		}
	}
}

// TestRepositoryInTree: a tree that holds a directory .git, which git itself never commits and
// a fetch still brings, is refused: git run in a directory of the store would take it for a
// repository and run what its settings name.
func TestRepositoryInTree(t *testing.T) {
	repos := pkgtest.New(t)
	repos.Tag("lib", "1.0.0", example)
	dir := filepath.Join(repos.Dir, "lib")
	git := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Stdin = dir, strings.NewReader(stdin)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.test", "GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.test")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %s: %v", strings.Join(args, " "), err)
		}
		return strings.TrimSpace(string(out))
	}
	config := git("[core]\n\tfsmonitor = touch ran\n", "hash-object", "-w", "--stdin")
	manifest := git("{}\n", "hash-object", "-w", "--stdin")
	inner := git("100644 blob "+config+"\tconfig\n", "mktree")
	tree := git("040000 tree "+inner+"\t.git\n100644 blob "+manifest+"\tant.json\n", "mktree")
	commit := git("", "commit-tree", "-m", "a repository in the tree", tree)
	git("", "tag", "-f", "v2.0.0", commit)

	s := newStore(t, repos)
	_, err := s.Fetch("example.test/lib", "2.0.0", "")
	var refused *Refused
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "named .git") {
		t.Errorf("a tree with a directory .git: %v, want it refused", err)
	}
	if got := s.Trees("example.test/lib", "2.0.0"); len(got) != 0 {
		t.Error("a tree with a directory .git entered the store")
	}
}

// TestRepositoryAround: git reads the settings of the user and never those of a repository
// around the current directory, for the listing as for the fetch, and the variables that a
// process such as a git hook sets for its own repository do not reach it.
func TestRepositoryAround(t *testing.T) {
	repos := pkgtest.New(t)
	repos.Tag("lib", "1.0.0", example)
	repos.Tag("other", "9.9.9", nil)
	// The settings of this repository send the address of lib to another repository.
	repos.Git("around", "config", "url."+filepath.ToSlash(filepath.Join(repos.Dir, "other"))+".insteadOf", "https://example.test/lib")
	around := filepath.Join(repos.Dir, "around")
	t.Chdir(around)
	t.Setenv("GIT_DIR", filepath.Join(around, ".git"))
	t.Setenv("GIT_WORK_TREE", around)
	t.Setenv("GIT_QUARANTINE_PATH", filepath.Join(around, "quarantine"))

	// A store that is given by a path from the current directory is one place wherever git runs.
	s := New("store")
	s.Env = repos.Env
	if !filepath.IsAbs(s.Dir) {
		t.Errorf("the directory of the store is %s", s.Dir)
	}
	got, err := s.Versions("example.test/lib")
	if err != nil || strings.Join(got, " ") != "1.0.0" {
		t.Errorf("Versions = %v, %v, want those of the repository the user's settings name", got, err)
	}
	p, err := s.Fetch("example.test/lib", "1.0.0", "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Hash != exampleHash {
		t.Errorf("hash = %s, want %s", p.Hash, exampleHash)
	}
	if !s.Holds(p.Dir) || !s.Holds(filepath.Dir(p.Dir)) || s.Holds(around) {
		t.Error("Holds is wrong")
	}
}

func TestRegularFilesOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs symlinks")
	}
	repos := pkgtest.New(t)
	repos.Commit("lib", map[string]string{"ant.json": "{}\n", "run.ant": "println(1)\n"})
	dir := filepath.Join(repos.Dir, "lib")
	if err := os.Symlink("run.ant", filepath.Join(dir, "link.ant")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "run.ant"), 0o755); err != nil {
		t.Fatal(err)
	}
	repos.Git("lib", "add", "-A")
	repos.Git("lib", "commit", "-q", "-m", "a link and a mode")
	repos.Git("lib", "tag", "v1.0.0")
	s := newStore(t, repos)
	p, err := s.Fetch("example.test/lib", "1.0.0", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(p.Dir, "link.ant")); err == nil {
		t.Error("a symlink entered the store")
	}
	if info, err := os.Stat(filepath.Join(p.Dir, "run.ant")); err != nil || info.Mode().Perm() != 0o444 {
		t.Errorf("the mode of a file is kept: %v, %v", info.Mode(), err)
	}
	if p.Hash != hashOf(map[string]string{"ant.json": "{}\n", "run.ant": "println(1)\n"}) {
		t.Error("the hash counts a symlink or a mode")
	}
}

// TestMovedTag: a tag that moved between two fetches leaves two trees of one version, and a
// fetch for a lock line takes only the tree with its hash.
func TestMovedTag(t *testing.T) {
	repos := pkgtest.New(t)
	repos.Tag("lib", "1.0.0", map[string]string{"lib.ant": "export let a = 1\n"})
	s := newStore(t, repos)
	first, err := s.Fetch("example.test/lib", "1.0.0", "")
	if err != nil {
		t.Fatal(err)
	}
	repos.Tag("lib", "1.0.0", map[string]string{"lib.ant": "export let a = 2\n"})

	other := newStore(t, repos)
	_, err = other.Fetch("example.test/lib", "1.0.0", first.Hash)
	var mismatch *Mismatch
	if !errors.As(err, &mismatch) || !strings.Contains(err.Error(), first.Hash) || !strings.Contains(err.Error(), "tag was moved") ||
		!strings.HasPrefix(err.Error(), "cannot fetch example.test/lib 1.0.0: ") {
		t.Errorf("a tree that does not match its lock line: %v", err)
	} else if mismatch.Want != first.Hash || mismatch.Got == first.Hash || mismatch.Manifest == nil {
		t.Errorf("the mismatch is %+v", mismatch)
	}
	if got := other.Trees("example.test/lib", "1.0.0"); len(got) != 0 {
		t.Errorf("a tree that does not match entered the store: %v", got)
	}

	second, err := s.Fetch("example.test/lib", "1.0.0", "")
	if err != nil {
		t.Fatal(err)
	}
	if second.Hash == first.Hash || second.Dir == first.Dir {
		t.Error("the moved tag gives the same tree")
	}
	if got := s.Trees("example.test/lib", "1.0.0"); len(got) != 2 {
		t.Errorf("Trees = %v, want two", got)
	}
}

// TestOneTree: nothing on a machine and nothing in the repository changes what a version
// holds, and a fetch of one commit and of all give one tree.
func TestOneTree(t *testing.T) {
	repos := pkgtest.New(t)
	attributes := "ignored.txt export-ignore\nsubst.txt export-subst\n*.txt text eol=crlf\nfiltered.dat filter=upper\n"
	files := map[string]string{
		"ant.json":     "{}\n",
		"ignored.txt":  "left out of an archive\n",
		"subst.txt":    "$Format:%H$\n",
		"crlf.txt":     "one\r\ntwo\r\n",
		"filtered.dat": "lower\n",
		"user.md":      "the user's settings ignore this\n",
		"lib.ant":      "export let a = 1\n",
	}
	// The attributes enter the commit through the index alone, so that they do not change the
	// other files as these are committed: the carriage returns stay in the repository.
	repos.Commit("lib", files)
	outside := filepath.Join(t.TempDir(), "attributes")
	os.WriteFile(outside, []byte(attributes), 0o666)
	blob := strings.TrimSpace(repos.Git("lib", "hash-object", "-w", "--no-filters", outside))
	repos.Git("lib", "update-index", "--add", "--cacheinfo", "100644,"+blob+",.gitattributes")
	repos.Git("lib", "commit", "-q", "-m", "attributes")
	repos.Git("lib", "tag", "v1.0.0")
	files[".gitattributes"] = attributes
	want := hashOf(files)

	plain := newStore(t, repos)
	p, err := plain.Fetch("example.test/lib", "1.0.0", "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Hash != want {
		t.Errorf("the tree is not the committed files: %s, want %s", p.Hash, want)
	}

	// A machine's own settings: an attributes file that marks a third file, the filter, line
	// endings, and another default for the object format.
	home := t.TempDir()
	attrs := filepath.Join(home, "attributes")
	os.WriteFile(attrs, []byte("user.md export-ignore\n*.ant text eol=crlf\n"), 0o666)
	global := filepath.Join(home, "gitconfig")
	os.WriteFile(global, []byte("[core]\n\tattributesFile = "+filepath.ToSlash(attrs)+"\n\tautocrlf = true\n"+
		"[filter \"upper\"]\n\tclean = tr a-z A-Z\n\tsmudge = tr a-z A-Z\n[init]\n\tdefaultObjectFormat = sha256\n"), 0o666)
	set := newStore(t, repos)
	set.Env = pkgtest.Env("file://"+filepath.ToSlash(repos.Dir)+"/", global)
	q, err := set.Fetch("example.test/lib", "1.0.0", "")
	if err != nil {
		t.Fatal(err)
	}
	if q.Hash != want {
		t.Errorf("the machine's settings change the tree: %s, want %s", q.Hash, want)
	}
}

// TestPlainServer: a server that only serves files needs .git in the address and cannot give
// one commit.
func TestPlainServer(t *testing.T) {
	repos := pkgtest.New(t)
	repos.Tag("lib", "1.0.0", example)
	served := t.TempDir()
	repos.Git("lib", "clone", "-q", "--bare", ".", filepath.Join(served, "lib.git"))
	repos.Git("lib", "--git-dir", filepath.Join(served, "lib.git"), "update-server-info")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("cannot listen on the loopback address")
	}
	srv := &http.Server{Handler: http.FileServer(http.Dir(served))}
	go srv.Serve(ln)
	defer srv.Close()

	s := newStore(t, repos)
	s.Env = pkgtest.Env("http://"+ln.Addr().String()+"/", "")
	p, err := s.Fetch("example.test/lib", "1.0.0", exampleHash)
	if err != nil {
		t.Fatal(err)
	}
	if p.Hash != exampleHash {
		t.Errorf("a plain server gives the hash %s", p.Hash)
	}
	if r := s.state.remotes["example.test/lib"]; r == nil || !strings.HasSuffix(r.url, "/lib.git") {
		t.Errorf("the address was not settled with .git: %+v", r)
	}
}

func TestObjectFormat(t *testing.T) {
	repos := pkgtest.New(t)
	dir := filepath.Join(repos.Dir, "lib")
	os.MkdirAll(dir, 0o777)
	repos.Git("lib", "init", "-q", "-b", "main", "--object-format=sha256")
	repos.Tag("lib", "1.0.0", example)
	s := newStore(t, repos)
	p, err := s.Fetch("example.test/lib", "1.0.0", "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Hash != exampleHash {
		t.Errorf("a repository of sha256 gives the hash %s", p.Hash)
	}
}

func TestConcurrentFetch(t *testing.T) {
	repos := pkgtest.New(t)
	repos.Tag("lib", "1.0.0", example)
	s := newStore(t, repos)
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// each as a process of its own would: with nothing shared but the directory
			own := New(s.Dir)
			own.Env = s.Env
			_, errs[i] = own.Fetch("example.test/lib", "1.0.0", "")
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	if got := s.Trees("example.test/lib", "1.0.0"); len(got) != 1 {
		t.Errorf("Trees = %v, want one", got)
	}
	if entries, _ := os.ReadDir(filepath.Join(s.Dir, "tmp")); len(entries) != 0 {
		t.Errorf("tmp holds %d entries", len(entries))
	}
}

func TestOfflineAndNoGit(t *testing.T) {
	repos := pkgtest.New(t)
	repos.Tag("lib", "1.0.0", example)
	s := newStore(t, repos)
	s.Offline = true
	if _, err := s.Fetch("example.test/lib", "1.0.0", ""); !errors.Is(err, ErrOffline) {
		t.Errorf("a store that does not fetch: %v", err)
	}
	s.Offline = false
	t.Setenv("PATH", t.TempDir())
	if _, err := s.Fetch("example.test/lib", "1.0.0", ""); err == nil || !strings.Contains(err.Error(), "git is not installed") {
		t.Errorf("no git on the PATH: %v", err)
	}
}

func TestLetterCase(t *testing.T) {
	repos := pkgtest.New(t)
	repos.Tag("Ant/Yaml", "1.0.0-RC.1", example)
	s := newStore(t, repos)
	p, err := s.Fetch("example.test/Ant/Yaml", "1.0.0-RC.1", "")
	if err != nil {
		t.Fatal(err)
	}
	rel, _ := filepath.Rel(s.Dir, p.Dir)
	if want := "example.test/!ant/!yaml@1.0.0-!r!c.1-"; !strings.HasPrefix(filepath.ToSlash(rel), want) {
		t.Errorf("the directory is %s, want it to start with %s", rel, want)
	}
	found, file, ok := s.Locate(filepath.Join(p.Dir, "lib.ant"))
	if !ok || found.Path != "example.test/Ant/Yaml" || found.Version != "1.0.0-RC.1" || file != "lib.ant" {
		t.Errorf("Locate = %+v, %q, %v", found, file, ok)
	}
	// A release and a prerelease of it are two versions, though one name starts with the other.
	repos.Tag("Ant/Yaml", "1.0.0", example)
	s.Reset()
	if _, err := s.Fetch("example.test/Ant/Yaml", "1.0.0", ""); err != nil {
		t.Fatal(err)
	}
	if got := s.Trees("example.test/Ant/Yaml", "1.0.0"); len(got) != 1 {
		t.Errorf("Trees of the release = %v, want one", got)
	}
	if got := s.Trees("example.test/Ant/Yaml", "1.0.0-RC.1"); len(got) != 1 {
		t.Errorf("Trees of the prerelease = %v, want one", got)
	}
}

// A fetch removes what a killed fetch left in tmp a day ago or more, read-only files too, and
// keeps a newer entry, which may be a fetch that is running.
func TestSweep(t *testing.T) {
	tmp := t.TempDir()
	old, recent := filepath.Join(tmp, "old"), filepath.Join(tmp, "recent")
	for _, dir := range []string{old, recent} {
		os.MkdirAll(filepath.Join(dir, "repo", "objects"), 0o777)
		file := filepath.Join(dir, "repo", "objects", "pack")
		os.WriteFile(file, []byte("x"), 0o444)
		os.Chmod(filepath.Join(dir, "repo", "objects"), 0o555)
	}
	t.Cleanup(func() { os.Chmod(filepath.Join(recent, "repo", "objects"), 0o777) })
	day := time.Now().Add(-25 * time.Hour)
	os.Chtimes(old, day, day)
	sweep(tmp, time.Now().Add(-sweepAge))
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("the old entry is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(recent, "repo", "objects", "pack")); err != nil {
		t.Errorf("the recent entry was removed: %v", err)
	}
	sweep(filepath.Join(tmp, "missing"), time.Now()) // no tmp is no failure
}
