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
