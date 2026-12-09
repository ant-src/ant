package pkg

import (
	"fmt"
	"sort"
	"strings"
)

// A Source gives selection the requirements of a package at a version: the dependencies of
// that version's ant.json.
type Source interface {
	Requirements(path, version string) ([]Requirement, error)
}

// Selected is the version selection chose for a path and a line of it.
type Selected struct {
	Path, Version string
	// By is the package that asked for this version, as "path version", or "" when a root did.
	By string
}

// Line is the line of the version.
func (s Selected) Line() string { return LineOf(s.Version) }

// Select walks the requirements from roots: each requirement reached brings in those of that
// package at that version, read once, also those of a version that a higher one of its line
// replaces, and for each path and line the highest version reached is selected (packages.md
// section 2). A built-in package is not read: it requires nothing. The result is in the order of a lock, by path and then version. Two paths that
// differ only in letter case are an error that names both.
func Select(roots []Requirement, src Source) ([]Selected, error) {
	type key struct {
		path, line string
		builtin    bool
	}
	best := map[key]Selected{}
	reached := map[Requirement]bool{}
	type item struct {
		req Requirement
		by  string
	}
	var queue []item
	for _, r := range sorted(roots) {
		queue = append(queue, item{req: r})
	}
	for len(queue) > 0 {
		it := queue[0]
		queue = queue[1:]
		k := key{it.req.Path, it.req.Line(), it.req.Builtin()}
		if have, ok := best[k]; !ok || Compare(it.req.Version, have.Version) > 0 {
			best[k] = Selected{Path: it.req.Path, Version: it.req.Version, By: it.by}
		}
		if reached[it.req] {
			continue
		}
		reached[it.req] = true
		if it.req.Builtin() {
			continue // a built-in package requires nothing (packages.md section 12)
		}
		reqs, err := src.Requirements(it.req.Path, it.req.Version)
		if err != nil {
			return nil, err
		}
		for _, r := range sorted(reqs) {
			queue = append(queue, item{req: r, by: it.req.Path + " " + it.req.Version})
		}
	}
	out := make([]Selected, 0, len(best))
	for _, s := range best {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return Compare(out[i].Version, out[j].Version) < 0
	})
	// A path is that of a built-in package or of a repository, and not of both.
	for i := 1; i < len(out); i++ {
		if a, b := out[i-1], out[i]; a.Path == b.Path && IsMajor(a.Version) != IsMajor(b.Version) {
			return nil, fmt.Errorf("the program holds %s as a built-in package, at %s, and as a repository, at %s: a path is one or the other", a.Path, a.Version, b.Version)
		}
	}
	folded := map[string]string{}
	for _, s := range out {
		if other, ok := folded[strings.ToLower(s.Path)]; ok && other != s.Path {
			return nil, fmt.Errorf("the program holds %s and %s, which differ only in letter case: one repository would enter it twice", other, s.Path)
		}
		folded[strings.ToLower(s.Path)] = s.Path
	}
	return out, nil
}

// sorted is the requirements in byte order of path@version, so that a walk is the same each time.
func sorted(reqs []Requirement) []Requirement {
	out := append([]Requirement(nil), reqs...)
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}
