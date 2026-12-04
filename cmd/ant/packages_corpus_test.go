package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"ant-lang.org/internal/pkg/pkgtest"
)

// packagesDir holds the programs that import packages (tests/README.md). Its lib directory is
// the store's content: each directory there named path@version holds the files of that version.
// Every other directory is a project, with an ant.json, or a directory of scripts, with none.
// A program ends in a trailer, as the programs under tests/run do:
//
//	// out: <line>     one expected line of standard output, in order
//	// exit: <n>       the expected exit status; default 0
//	// err: <text>     standard error must contain this text; may repeat
//	// check: <text>   ant check reports an error that contains this text; may repeat
//
// A file without a trailer is a module that the programs import. A test file is run by ant test
// and any other program by ant run. A program passes ant check unless its trailer has a check
// line, and one that does not load, with exit status 2, fails ant check with the same messages.
const packagesDir = "../../tests/packages"

// TestPackagesCorpus runs the programs under tests/packages against a store that is filled in
// advance, with no git on the PATH. A project with dependencies and no ant.lock gets its lock
// from ant lock, which the store alone is enough for. A lock that is committed is used as it is.
func TestPackagesCorpus(t *testing.T) {
	src, err := filepath.Abs(packagesDir)
	if err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(t.TempDir(), "store")
	fillStore(t, store, filepath.Join(src, "lib"))
	t.Setenv("ANT_STORE", store)
	t.Setenv("PATH", t.TempDir())

	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	ran := 0
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "lib" {
			continue
		}
		dir := filepath.Join(work, e.Name())
		if err := os.CopyFS(dir, os.DirFS(filepath.Join(src, e.Name()))); err != nil {
			t.Fatal(err)
		}
		t.Run(e.Name(), func(t *testing.T) {
			t.Chdir(dir)
			if exists("ant.json") && !exists("ant.lock") {
				antLine(t, 0, "lock")
			}
			programs, err := filepath.Glob("*.ant")
			if err != nil {
				t.Fatal(err)
			}
			for _, file := range programs {
				text := read(t, file)
				i := strings.LastIndex(text, "\n// expect\n")
				if i < 0 {
					continue
				}
				ran++
				t.Run(strings.TrimSuffix(file, ".ant"), func(t *testing.T) {
					packagesProgram(t, file, text[i+len("\n// expect\n"):], store)
				})
			}
		})
	}
	if ran == 0 {
		t.Fatalf("no programs under %s", packagesDir)
	}
}

// packagesProgram runs one program of the corpus and compares what it does with its trailer.
func packagesProgram(t *testing.T, file, trailer, store string) {
	var out, errs, checks []string
	exit := 0
	for _, line := range strings.Split(strings.TrimRight(trailer, "\n"), "\n") {
		key, rest, _ := strings.Cut(line, ":")
		rest = strings.TrimPrefix(rest, " ")
		switch key {
		case "// out":
			out = append(out, rest)
		case "// exit":
			n, err := strconv.Atoi(rest)
			if err != nil {
				t.Fatalf("bad exit line %q", line)
			}
			exit = n
		case "// err":
			errs = append(errs, rest)
		case "// check":
			checks = append(checks, rest)
		default:
			t.Fatalf("unexpected trailer line %q", line)
		}
	}
	command := "run"
	if strings.HasSuffix(file, "_test.ant") {
		command = "test"
	}
	var stdout, stderr strings.Builder
	status := run([]string{command, file}, strings.NewReader(""), &stdout, &stderr)
	want := strings.Join(out, "\n")
	if len(out) > 0 {
		want += "\n"
	}
	if got := elapsedText.ReplaceAllString(stdout.String(), "(0.00s)"); got != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", got, want)
	}
	if status != exit {
		t.Errorf("exit status %d, want %d\nstderr:\n%s", status, exit, stderr.String())
	}
	for _, text := range errs {
		if !strings.Contains(stderr.String(), text) {
			t.Errorf("stderr lacks %q:\n%s", text, stderr.String())
		}
	}
	// A trace names a file of a package by the package, and never by its place in the store.
	if exit == 1 && strings.Contains(stderr.String(), store) {
		t.Errorf("the report of a panic names the store:\n%s", stderr.String())
	}

	var cout, cerr strings.Builder
	status = run([]string{"check", file}, strings.NewReader(""), &cout, &cerr)
	if exit == 2 {
		checks = append(checks, errs...)
	}
	if len(checks) == 0 {
		if status != 0 || cout.Len() > 0 || cerr.Len() > 0 {
			t.Errorf("ant check: status %d\nstdout: %s\nstderr: %s", status, cout.String(), cerr.String())
		}
		return
	}
	if status == 0 {
		t.Errorf("ant check passes the program")
	}
	for _, text := range checks {
		if !strings.Contains(cerr.String(), text) {
			t.Errorf("ant check: stderr lacks %q:\n%s", text, cerr.String())
		}
	}
}

// fillStore enters every directory under lib whose name is path@version into the store, as a
// fetch of that version would.
func fillStore(t *testing.T, store, lib string) {
	t.Helper()
	filled := 0
	err := filepath.WalkDir(lib, func(dir string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(lib, dir)
		if err != nil {
			return err
		}
		path, version, ok := strings.Cut(filepath.ToSlash(rel), "@")
		if !ok {
			return nil
		}
		files := map[string]string{}
		err = filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			name, err := filepath.Rel(dir, file)
			if err != nil {
				return err
			}
			files[filepath.ToSlash(name)] = read(t, file)
			return nil
		})
		if err != nil {
			return err
		}
		pkgtest.Fill(t, store, path, version, files)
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

func exists(file string) bool {
	_, err := os.Stat(file)
	return err == nil
}
