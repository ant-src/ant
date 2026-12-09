// Package builtin holds a host's built-in packages (spec/packages.md section 12) in the form
// that the loader, the interpreter and the tools take them, so that the ant package, which a
// host gives them to, and the ant command, which hands its own to the language server and the
// debugger, lower them in one place.
package builtin

import (
	"fmt"
	"strconv"
	"strings"

	"ant-lang.org/internal/interp"
	"ant-lang.org/internal/loader"
	"ant-lang.org/internal/pkg"
	"ant-lang.org/value"
)

// A Package is a built-in package: its path, its version, its declaration file, and the Go
// function of each func the file declares, by the name it is declared under.
type Package struct {
	Path, Version string
	Src           string
	Funcs         map[string]interp.Native
}

// Of lowers a package as a host gives it. R is the host's view of the running program, which
// the interpreter's goroutine implements. A function's error becomes a panic with its message,
// a nil result is void, and text that is not UTF-8 is decoded, as for a function of a host's
// namespace. It reports a path or a version that is not one.
func Of[R any, F ~func(R, []value.Value) (value.Value, error)](path string, version int, src string, funcs map[string]F) (Package, error) {
	if err := pkg.CheckPackage(path); err != nil {
		return Package{}, fmt.Errorf("built-in package: %v", err)
	}
	if version < 0 {
		return Package{}, fmt.Errorf("built-in package %s: the version %d is below 0", path, version)
	}
	p := Package{Path: path, Version: strconv.Itoa(version), Src: src, Funcs: make(map[string]interp.Native, len(funcs))}
	for name, f := range funcs {
		p.Funcs[name] = func(g *interp.Goroutine, args []value.Value) value.Value {
			v, err := f(any(g).(R), args)
			if err != nil {
				g.Panic("%s", strings.TrimSpace(err.Error()))
			}
			if v == nil {
				return value.Void
			}
			return value.TextIn(v) // text from the host is outside text (section 11, String)
		}
	}
	return p, nil
}

// File is the path that names the package's module, which no disk holds.
func (p Package) File() string { return pkg.BuiltinFile(p.Path, p.Version) }

// Loader is the packages as the loader takes them: what each declares and implements.
func Loader(pkgs []Package) []loader.Builtin {
	var out []loader.Builtin
	for _, p := range pkgs {
		funcs := make(map[string]bool, len(p.Funcs))
		for name := range p.Funcs {
			funcs[name] = true
		}
		out = append(out, loader.Builtin{Path: p.Path, Version: p.Version, Src: p.Src, Funcs: funcs})
	}
	return out
}

// Natives is the functions of the packages as the interpreter takes them: by the path of each
// package's module, and then by name.
func Natives(pkgs []Package) map[string]map[string]interp.Native {
	if len(pkgs) == 0 {
		return nil
	}
	out := make(map[string]map[string]interp.Native, len(pkgs))
	for _, p := range pkgs {
		out[p.File()] = p.Funcs
	}
	return out
}

// Requirements lists the packages as path@version, for ant add.
func Requirements(pkgs []Package) []pkg.Requirement {
	var out []pkg.Requirement
	for _, p := range pkgs {
		out = append(out, pkg.Requirement{Path: p.Path, Version: p.Version})
	}
	return out
}

// Find is the package of a path at a version, or of the highest version when version is "",
// and the versions of the path, lowest first.
func Find(pkgs []Package, path, version string) (found *Package, versions []string) {
	for i := range pkgs {
		p := &pkgs[i]
		if p.Path != path {
			continue
		}
		at := len(versions)
		for at > 0 && pkg.Compare(versions[at-1], p.Version) > 0 {
			at--
		}
		versions = append(versions[:at], append([]string{p.Version}, versions[at:]...)...)
		if p.Version == version || version == "" && (found == nil || pkg.Compare(p.Version, found.Version) > 0) {
			found = p
		}
	}
	return found, versions
}
