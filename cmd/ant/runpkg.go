package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"ant-lang.org"
	"ant-lang.org/internal/pkg"
	proj "ant-lang.org/internal/pkg/project"
	"ant-lang.org/internal/pkg/store"
)

// A packageArg is an argument of ant run that names a package: path@version, or
// path@version/file, where the version may be latest (packages.md section 11).
type packageArg struct {
	path, version, file string
}

// parsePackageArg reads an argument whose text before its first @ is a package path. ok is false
// for any other argument, which is a file. A version or a file that is not in its form is an
// error, with ok set.
func parsePackageArg(arg string) (a packageArg, ok bool, err error) {
	path, rest, found := strings.Cut(arg, "@")
	if !found || pkg.CheckPath(path) != nil {
		return a, false, nil
	}
	version, file, hasFile := strings.Cut(rest, "/")
	if version != "latest" {
		if err := pkg.CheckVersion(version); err != nil {
			return a, true, fmt.Errorf("%s: %s, or latest", arg, err)
		}
	}
	if hasFile {
		if err := pkg.CheckFile(file); err != nil {
			return a, true, fmt.Errorf("%s: %s", arg, err)
		}
	}
	return packageArg{path, version, file}, true, nil
}

// runTarget is the file that ant run loads for its argument: the argument itself, or for a
// package the file of its tree in the store, fetched first when the store lacks it. A failure
// before the program runs is status 2, with the message written to stderr.
func runTarget(arg string, stderr io.Writer) (file string, status int) {
	if refuseBuiltin(arg, stderr) {
		return "", 2
	}
	a, ok, err := parsePackageArg(arg)
	if err != nil {
		fmt.Fprintf(stderr, "ant: %s\n", err)
		return "", 2
	}
	if !ok {
		// A package path with no version, where the disk has no such file.
		if !strings.Contains(arg, "@") && !strings.HasSuffix(arg, ".ant") && pkg.CheckPath(arg) == nil {
			if _, err := os.Stat(arg); err != nil {
				fmt.Fprintf(stderr, "ant: %s names a package and no version: run %s@latest, or name a version, as %s@1.2.0\n", arg, arg, arg)
				return "", 2
			}
		}
		return arg, 0
	}
	fail := func(format string, args ...any) (string, int) {
		fmt.Fprintf(stderr, "ant: "+format+"\n", args...)
		return "", 2
	}
	dir, _ := ant.DefaultStore()
	ps := proj.New(store.New(dir)).With(stderr)
	version := a.version
	if version == "latest" {
		if version, err = ps.Latest(a.path); err != nil {
			return fail("%s", err)
		}
	}
	p, err := ps.Tree(a.path, version)
	if err != nil {
		return fail("%s", err)
	}
	m, err := ps.Store.Manifest(p)
	if err != nil {
		return fail("%s", err)
	}
	name := a.path + "@" + version
	if a.file != "" {
		file = filepath.Join(p.Dir, filepath.FromSlash(a.file))
		if info, err := os.Lstat(file); err != nil || !info.Mode().IsRegular() {
			return fail("%s holds no file %s", name, a.file)
		}
		return file, 0
	}
	switch len(m.Bin) {
	case 1:
		for _, f := range m.Bin {
			return filepath.Join(p.Dir, filepath.FromSlash(f)), 0
		}
	case 0:
		why := "its ant.json has no bin"
		if m.Main != "" {
			why += fmt.Sprintf(", and its main, %s, is a library that a program imports", m.Main)
		}
		return fail("%s has no command: %s", name, why)
	}
	names := make([]string, 0, len(m.Bin))
	for n := range m.Bin {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		fmt.Fprintf(&b, "\n  %s: ant run %s/%s", n, name, m.Bin[n])
	}
	return fail("%s has %d commands; run one by its file:%s", name, len(names), b.String())
}
