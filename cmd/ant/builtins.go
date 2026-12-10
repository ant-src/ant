package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"ant-lang.org"
	"ant-lang.org/builtin/image"
	"ant-lang.org/builtin/sqlite"
	"ant-lang.org/internal/builtin"
	"ant-lang.org/internal/doc"
	"ant-lang.org/internal/pkg"
	"ant-lang.org/parser"
)

// builtinPackages are the built-in packages of the ant command (spec/packages.md section 12):
// what a program that ant runs imports with nothing fetched.
var builtinPackages = []ant.Package{image.Package, sqlite.Package}

// builtins is builtinPackages as the tools take them: ant add, ant doc, the language server and
// the debugger.
var builtins = sync.OnceValue(func() []builtin.Package {
	out := make([]builtin.Package, 0, len(builtinPackages))
	for _, p := range builtinPackages {
		b, err := builtin.Of(p.Path, p.Version, p.Signatures, p.Funcs)
		if err != nil {
			panic(err) // a package of the command itself
		}
		out = append(out, b)
	}
	return out
})

// withPackages adds what every load of the command takes to opts: the store of packages, which
// is the directory ANT_STORE names, or ant/store in the user's directory for caches
// (spec/packages.md section 8), and the built-in packages. The loads of one command take one
// such list, so that they read a project file and its lock once.
func withPackages(opts ...ant.Option) []ant.Option {
	dir, _ := ant.DefaultStore() // with none, a package is an error when a program imports one
	opts = append(opts, ant.WithStore(dir))
	for _, p := range builtinPackages {
		opts = append(opts, ant.WithPackage(p))
	}
	return opts
}

// isBuiltinArg reports whether an argument names a built-in package of ant: ant/ and a word,
// with or without @ and a version.
func isBuiltinArg(arg string) bool {
	path, _, _ := strings.Cut(arg, "@")
	return pkg.IsBuiltinPath(path)
}

// noBuiltin says that this ant has no built-in package path at version, or at any version when
// version is "", and names the versions of it that it has.
func noBuiltin(path, version string) string {
	_, versions := builtin.Find(builtins(), path, "")
	name := path
	if version != "" {
		name += "@" + version
	}
	msg := "this ant has no built-in package " + name
	for i, v := range versions {
		if i == 0 {
			msg += "; it has "
		} else {
			msg += ", "
		}
		msg += path + "@" + v
	}
	return msg
}

// docBuiltin is ant doc for a built-in package (spec/doc.md section 1), named by its path with
// or without @ and a version: the package's doc and its declarations, or with a name one
// declaration. A package is documented as its declaration file is. Without a version it is the
// highest that this ant has.
func docBuiltin(p *doc.Printer, arg string, names []string, stdout, stderr io.Writer) int {
	path, version, pinned := strings.Cut(arg, "@")
	if pinned && !pkg.IsMajor(version) {
		fmt.Fprintf(stderr, "ant doc: %s\n", pkg.CheckVersionOf(path, version))
		return 2
	}
	b, _ := builtin.Find(builtins(), path, version)
	if b == nil {
		fmt.Fprintf(stderr, "ant doc: %s\n", noBuiltin(path, version))
		return 1
	}
	f, err := parser.Parse(b.File(), b.Src, parser.Declarations)
	if err != nil {
		fmt.Fprintf(stderr, "%s:%v\n", b.File(), err)
		return 2
	}
	if len(names) == 0 {
		if f.Doc != "" {
			p.PrintIndented(stdout, f.Doc)
			if len(f.Decls) > 0 {
				fmt.Fprintln(stdout)
			}
		}
		for _, d := range f.Decls {
			p.PrintSignature(stdout, doc.Sig(d))
		}
		return 0
	}
	if !p.Print(stdout, f.Decls, names[0], f.NamespaceDocs) {
		msg := "ant doc: no declaration " + names[0] + " in " + path + "@" + b.Version
		if hint := doc.Suggest(f.Decls, names[0], f.NamespaceDocs); hint != "" {
			msg += "; " + hint
		}
		fmt.Fprintln(stderr, msg)
		return 1
	}
	return 0
}

// refuseBuiltin reports an argument of ant run that names a built-in package, which has no
// command, and whether it did: its path and a version, or its path alone where the disk has no
// such file.
func refuseBuiltin(arg string, stderr io.Writer) bool {
	if !isBuiltinArg(arg) {
		return false
	}
	if !strings.Contains(arg, "@") {
		if _, err := os.Stat(arg); err == nil {
			return false
		}
	}
	fmt.Fprintf(stderr, "ant: %s is a built-in package, which has no command: a program imports it\n", arg)
	return true
}
