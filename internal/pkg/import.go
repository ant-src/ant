package pkg

import (
	"fmt"
	"strings"
)

// The forms of an import path (ant-lang.md section 10, Packages).
const (
	Relative = iota // ./file.ant or ../dir/file.ant: a file, relative to the importing file
	Named           // yaml or yaml/dir/file.ant: a file of the dependency of that name
	Pinned          // github.com/ant-src/yaml@1.2.0, or with /file.ant: a package at a version
)

// An Import is an import path, read as one of its forms.
type Import struct {
	Form int
	// Name is the name of the dependency, for Named.
	Name string
	// Path and Version are the package and its version, for Pinned.
	Path, Version string
	// File is the file of the package, for Named and Pinned, or "" for its main file.
	File string
}

// Builtin reports whether the path can only name a built-in package: the name ant/ and one
// word, or a pin at a version of one number (packages.md section 12). A plain name may stand
// for one too, which its ant.json tells.
func (i Import) Builtin() bool {
	return i.Form == Named && IsBuiltinPath(i.Name) || i.Form == Pinned && IsMajor(i.Version)
}

// Pin is the requirement a pinned import writes.
func (i Import) Pin() Requirement { return Requirement{Path: i.Path, Version: i.Version} }

// A FormError says why a path is in none of the forms. Offer is the path that would name a
// file beside the importing one, when the path may have been meant as one.
type FormError struct {
	Msg, Offer string
}

func (e *FormError) Error() string { return e.Msg }

// ParseImport reads an import path as one of its forms, told apart by the first segment, the
// text before the first /. A path in none of them is a *FormError.
func ParseImport(s string) (Import, error) {
	first, rest, more := strings.Cut(s, "/")
	switch {
	case first == "." || first == "..":
		return Import{Form: Relative}, nil
	case s == "":
		return Import{}, &FormError{Msg: "an import path is empty"}
	case first == "" || s[0] == '\\' || len(s) > 1 && isLetter(s[0]) && s[1] == ':':
		return Import{}, &FormError{Msg: fmt.Sprintf(
			"cannot import %q: a file is imported by a path relative to the importing file, from ./ or ../, and not by an absolute one", s)}
	case strings.ContainsAny(s, `\:`):
		return Import{}, &FormError{Msg: fmt.Sprintf("cannot import %q: an import path has / between its segments, and no \\ or :", s)}
	case first == "ant":
		return parseBuiltin(s)
	case IsName(first):
		if more {
			if err := CheckFile(rest); err != nil {
				if why := respelled(rest); why != "" {
					return Import{}, &FormError{Msg: fmt.Sprintf("cannot import %q: %s", s, why)}
				}
				return Import{}, &FormError{Msg: fmt.Sprintf(
					"cannot import %q: after the name %s comes a file of the package, a path with no empty segment, . or ..", s, first)}
			}
		}
		return Import{Form: Named, Name: first, File: rest}, nil
	}
	path, after, pinned := strings.Cut(s, "@")
	if !pinned {
		offer := "./" + s
		if CheckFile(s) != nil {
			offer = ""
		}
		if CheckPath(s) == nil {
			return Import{}, &FormError{Offer: offer, Msg: fmt.Sprintf(
				"cannot import %q: a package is imported by its name in ant.json, or pinned at a version, as %q, and a file by a relative path, as %q",
				s, s+"@1.2.0", "./"+s)}
		}
		return Import{}, &FormError{Offer: offer, Msg: fmt.Sprintf(
			"cannot import %q: a file is imported by a path relative to the importing file, as %q", s, "./"+s)}
	}
	version, file, hasFile := strings.Cut(after, "/")
	if err := CheckPath(path); err != nil {
		return Import{}, &FormError{Msg: fmt.Sprintf("cannot import %q: %s", s, err)}
	}
	if IsMajor(version) {
		// a built-in package of the host that runs the program
		if hasFile {
			return Import{}, oneModule(s, path+"@"+version)
		}
		return Import{Form: Pinned, Path: path, Version: version}, nil
	}
	if err := CheckVersion(version); err != nil {
		return Import{}, &FormError{Msg: fmt.Sprintf("cannot import %q: %s", s, err)}
	}
	if hasFile {
		if err := CheckFile(file); err != nil {
			if why := respelled(file); why != "" {
				return Import{}, &FormError{Msg: fmt.Sprintf("cannot import %q: %s", s, why)}
			}
			return Import{}, &FormError{Msg: fmt.Sprintf(
				"cannot import %q: after the version comes a file of the package, a path with no empty segment, . or ..", s)}
		}
	}
	return Import{Form: Pinned, Path: path, Version: version, File: file}, nil
}

// parseBuiltin reads an import path whose first segment is ant, which is not the name of a
// dependency: ant/ and one word names a built-in package, and @ and a version of one number
// pin it. No file follows either.
func parseBuiltin(s string) (Import, error) {
	path, after, pinned := strings.Cut(s, "@")
	if !IsBuiltinPath(path) {
		if segs := strings.Split(path, "/"); len(segs) > 2 && IsBuiltinPath("ant/"+segs[1]) {
			return Import{}, oneModule(s, "ant/"+segs[1])
		}
		return Import{}, &FormError{Msg: fmt.Sprintf(
			"cannot import %q: ant is not the name of a dependency: a built-in package is imported as ant/ and one word in lower case, as %q", s, "ant/image")}
	}
	if !pinned {
		return Import{Form: Named, Name: path}, nil
	}
	version, _, hasFile := strings.Cut(after, "/")
	if !IsMajor(version) {
		return Import{}, &FormError{Msg: fmt.Sprintf(
			"cannot import %q: a built-in package is pinned at a version of one number, as %q", s, path+"@1")}
	}
	if hasFile {
		return Import{}, oneModule(s, path+"@"+version)
	}
	return Import{Form: Pinned, Path: path, Version: version}, nil
}

// oneModule is the error of an import that names a file of a built-in package.
func oneModule(s, pkg string) *FormError {
	return &FormError{Msg: fmt.Sprintf("cannot import %q: %s is a built-in package, which is one module: no file follows it", s, pkg)}
}
