// Package pkg holds the plain parts of packages (spec/packages.md): the forms of a path, a
// version, a name and an import, ant.json, ant.lock and its digest, the hash of a file tree, and
// selection. It runs no git and reaches no network.
package pkg

import (
	"fmt"
	"strings"

	"golang.org/x/mod/semver"
)

// BuiltinHash stands in a lock for the hash of a built-in package, which has no file tree
// (packages.md section 12).
const BuiltinHash = "builtin"

// IsMajor reports whether s is the version of a built-in package: one number, in digits, with
// no sign and no zero before another digit.
func IsMajor(s string) bool {
	return s != "" && (s == "0" || s[0] != '0') && strings.Trim(s, "0123456789") == ""
}

// IsBuiltinPath reports whether s is the path of a built-in package of ant: ant/ and one word, a
// lower-case letter and then lower-case letters and digits, as ant/image. It is also the name
// such a package takes in an ant.json and in an import.
func IsBuiltinPath(s string) bool {
	word, ok := strings.CutPrefix(s, "ant/")
	if !ok || word == "" || word[0] < 'a' || word[0] > 'z' {
		return false
	}
	for i := 1; i < len(word); i++ {
		if c := word[i]; !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// CheckPackage reports why s is not the path of a package: that of a repository (CheckPath), or
// ant/ and one word, the path of a built-in package.
func CheckPackage(s string) error {
	if IsBuiltinPath(s) {
		return nil
	}
	if first, _, _ := strings.Cut(s, "/"); first == "ant" {
		return fmt.Errorf("%q is not a package path: a built-in package is ant/ and one word, a lower-case letter and then lower-case letters and digits, as ant/image", s)
	}
	return CheckPath(s)
}

// CheckVersionOf reports why version is not a version of the package at path: one number for a
// built-in package, which a path under ant/ always is, or three and an optional prerelease for
// a repository.
func CheckVersionOf(path, version string) error {
	if IsMajor(version) {
		return nil
	}
	if IsBuiltinPath(path) {
		return fmt.Errorf("%q is not a version of %s: a built-in package has a version of one number, as %s@0", version, path, path)
	}
	return CheckVersion(version)
}

// CheckPath reports why s is not the path of a repository: a host and one or more segments, as
// github.com/ant-src/yaml (packages.md section 1).
func CheckPath(s string) error {
	host, rest, ok := strings.Cut(s, "/")
	if !strings.Contains(host, ".") {
		return fmt.Errorf("%q is not a package path: a package path starts with a host, as github.com/ant-src/yaml", s)
	}
	if !ok || rest == "" {
		return fmt.Errorf("%q is not a package path: it names a host and no repository", s)
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.') {
			return fmt.Errorf("%q is not a package path: the host %q holds lower-case letters, digits, - and . only", s, host)
		}
	}
	if host[0] == '-' {
		return fmt.Errorf("%q is not a package path: the host %q starts with -", s, host)
	}
	if err := checkElem(host); err != nil {
		return fmt.Errorf("%q is not a package path: the host %q %s", s, host, err)
	}
	segs := strings.Split(rest, "/")
	for _, seg := range segs {
		if seg == "" {
			return fmt.Errorf("%q is not a package path: it has an empty segment", s)
		}
		for i := 0; i < len(seg); i++ {
			c := seg[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~') {
				return fmt.Errorf("%q is not a package path: the segment %q holds letters, digits, -, _, . and ~ only", s, seg)
			}
		}
		if err := checkElem(seg); err != nil {
			return fmt.Errorf("%q is not a package path: the segment %q %s", s, seg, err)
		}
	}
	if last := segs[len(segs)-1]; len(last) >= 4 && strings.EqualFold(last[len(last)-4:], ".git") {
		return fmt.Errorf("%q is not a package path: .git belongs to the address, so the path is %s", s, s[:len(s)-4])
	}
	return nil
}

// devices are the names Windows keeps for devices, which no file or directory can take.
var devices = []string{"con", "prn", "aux", "nul", "com1", "com2", "com3", "com4", "com5", "com6", "com7", "com8", "com9",
	"lpt1", "lpt2", "lpt3", "lpt4", "lpt5", "lpt6", "lpt7", "lpt8", "lpt9"}

// checkElem reports why the host or a segment of a path cannot be a directory on every system.
func checkElem(elem string) error {
	if elem[0] == '.' || elem[len(elem)-1] == '.' || strings.Contains(elem, "..") {
		return fmt.Errorf("starts or ends with a dot, or has two in a row")
	}
	short, _, _ := strings.Cut(elem, ".")
	for _, d := range devices {
		if strings.EqualFold(short, d) {
			return fmt.Errorf("is a device name of Windows")
		}
	}
	if isShortName(elem) {
		return fmt.Errorf("ends in ~ and digits, as a short name of Windows does")
	}
	return nil
}

// isShortName reports whether elem, or its part before the first dot, ends in ~ and digits, as
// a short name of Windows does: PROGRA~1, INTERN~1.ANT.
func isShortName(elem string) bool {
	short, _, _ := strings.Cut(elem, ".")
	for _, part := range []string{short, elem} {
		if i := strings.LastIndexByte(part, '~'); i >= 0 && i < len(part)-1 && strings.Trim(part[i+1:], "0123456789") == "" {
			return true
		}
	}
	return false
}

// CheckName reports why s is not a name of a dependency or a command: a letter, then letters,
// digits, _ and - (packages.md section 1).
func CheckName(s string) error {
	if !IsName(s) {
		return fmt.Errorf("%q is not a name: a name starts with a letter and holds letters, digits, _ and -", s)
	}
	return nil
}

// CheckDependencyName reports why s is not the name of a dependency: a name, but not ant, or
// ant/ and one word, the name of a built-in package of that path (packages.md section 12).
func CheckDependencyName(s string) error {
	switch {
	case IsBuiltinPath(s):
		return nil
	case s == "ant":
		return fmt.Errorf("%q is not the name of a dependency: ant/ and one word, as ant/image, names a built-in package", s)
	case strings.HasPrefix(s, "ant/"):
		return fmt.Errorf("%q is not a name: the name of a built-in package is ant/ and one word, a lower-case letter and then lower-case letters and digits, as ant/image", s)
	}
	return CheckName(s)
}

// IsName reports whether s has the form of a name.
func IsName(s string) bool {
	if s == "" || !isLetter(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if c := s[i]; !(isLetter(c) || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// CheckFile reports why s is not a file of a package: a path from the package root whose
// segments are joined by / and are none of them empty, . or .., with no \ or : in it, which
// Windows reads as parts of a path. No segment ends in a dot or a space, or in ~ and digits,
// alone or before its first dot, since Windows reads those as another spelling of a name, which
// would let an import through to an internal file (packages.md section 1).
func CheckFile(s string) error {
	for _, seg := range strings.Split(s, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.ContainsAny(seg, `\:`) {
			return fmt.Errorf("%q is not a file of a package: a path from the package root has no empty segment, ., .., \\ or :", s)
		}
	}
	if why := respelled(s); why != "" {
		return fmt.Errorf("%q is not a file of a package: %s", s, why)
	}
	return nil
}

// respelled says why a file, a path from the package root, names its file by another spelling
// on Windows: a segment ends in a dot or a space, which Windows drops, or in ~ and digits, as a
// short name does. It is "" for a file with no such segment.
func respelled(file string) string {
	for _, seg := range strings.Split(file, "/") {
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		if last := seg[len(seg)-1]; last == '.' || last == ' ' {
			return fmt.Sprintf("the segment %q ends in a dot or a space, which Windows drops", seg)
		}
		if isShortName(seg) {
			return fmt.Sprintf("the segment %q ends in ~ and digits, as a short name of Windows does", seg)
		}
	}
	return ""
}

// Internal reports whether file, a path from the package root joined by /, is an internal file:
// a directory on it is named internal, in any letter case, since a file system that ignores case
// would open the file under any spelling (ant-lang.md section 10, Packages).
func Internal(file string) bool {
	dirs := strings.Split(file, "/")
	for _, d := range dirs[:len(dirs)-1] {
		if strings.EqualFold(d, "internal") {
			return true
		}
	}
	return false
}

// CheckVersion reports why s is not a version: three numbers and an optional prerelease, as
// 1.2.0 or 1.2.0-rc.1, with no v and no build part (packages.md section 1).
func CheckVersion(s string) error {
	if v := "v" + s; !semver.IsValid(v) || semver.Canonical(v) != v {
		return fmt.Errorf("%q is not a version: a version is three numbers and an optional prerelease, as 1.2.0 or 1.2.0-rc.1", s)
	}
	return nil
}

// Compare orders two versions as Semantic Versioning does: below zero when a is the lower. Two
// versions of a built-in package, each one number, are ordered as numbers, and such a version
// comes before any of three numbers.
func Compare(a, b string) int {
	ma, mb := IsMajor(a), IsMajor(b)
	switch {
	case ma && mb && len(a) != len(b):
		return len(a) - len(b)
	case ma && mb:
		return strings.Compare(a, b)
	case ma:
		return -1
	case mb:
		return 1
	}
	return semver.Compare("v"+a, "v"+b)
}

// IsRelease reports whether a version has no prerelease.
func IsRelease(v string) bool { return semver.Prerelease("v"+v) == "" }

// LineOf is the line of a version: its major number, or 0. and its minor number below 1.0
// (packages.md section 2). The line of a version of a built-in package is the version.
func LineOf(v string) string {
	if IsMajor(v) {
		return v
	}
	if major := semver.Major("v" + v); major != "v0" {
		return major[1:]
	}
	return semver.MajorMinor("v" + v)[1:]
}

// FromTag is the version a git tag names: v1.2.0 names 1.2.0, and any other tag names none.
func FromTag(tag string) (string, bool) {
	if !strings.HasPrefix(tag, "v") || CheckVersion(tag[1:]) != nil {
		return "", false
	}
	return tag[1:], true
}

// Highest is the highest release among versions, or the highest prerelease when there is no
// release, of the line given, or of every line when it is "". It is false when there is none.
func Highest(versions []string, line string) (string, bool) {
	best, found := "", false
	for _, release := range []bool{true, false} {
		for _, v := range versions {
			if line != "" && LineOf(v) != line || IsRelease(v) != release {
				continue
			}
			if !found || Compare(v, best) > 0 {
				best, found = v, true
			}
		}
		if found {
			break
		}
	}
	return best, found
}

// A Requirement asks for at least Version of the package at Path, in the line of the version.
type Requirement struct {
	Path, Version string
}

func (r Requirement) String() string { return r.Path + "@" + r.Version }

// Line is the line the requirement asks in.
func (r Requirement) Line() string { return LineOf(r.Version) }

// Builtin reports whether the requirement is for a built-in package: its version is one number
// (packages.md section 12).
func (r Requirement) Builtin() bool { return IsMajor(r.Version) }

// ParseRequirement reads path@version, as ant.json writes a dependency.
func ParseRequirement(s string) (Requirement, error) {
	path, version, ok := strings.Cut(s, "@")
	if !ok {
		if err := CheckPackage(s); err != nil {
			return Requirement{}, err
		}
		example := "1.2.0"
		if IsBuiltinPath(s) {
			example = "0"
		}
		return Requirement{}, fmt.Errorf("%q names no version: a dependency is written path@version, as %s@%s", s, s, example)
	}
	if err := CheckPackage(path); err != nil {
		return Requirement{}, err
	}
	if err := CheckVersionOf(path, version); err != nil {
		return Requirement{}, err
	}
	return Requirement{Path: path, Version: version}, nil
}

// Escape writes each upper-case letter of a path or a version as ! and the lower-case letter,
// as a directory of the store names it, so that two spellings stay apart on a disk that does
// not tell case apart (packages.md section 8).
func Escape(s string) string {
	if strings.ToLower(s) == s {
		return s
	}
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			sb.WriteByte('!')
			sb.WriteByte(c + 'a' - 'A')
		} else {
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

// Unescape reads what Escape wrote. It is false for text Escape does not write.
func Unescape(s string) (string, bool) {
	if !strings.Contains(s, "!") {
		return s, strings.ToLower(s) == s
	}
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '!':
			i++
			if i == len(s) || s[i] < 'a' || s[i] > 'z' {
				return "", false
			}
			sb.WriteByte(s[i] - 'a' + 'A')
		case c >= 'A' && c <= 'Z':
			return "", false
		default:
			sb.WriteByte(c)
		}
	}
	return sb.String(), true
}

// A Package is a package at a version, as a tree of the store holds it, or a built-in package,
// which has no tree.
type Package struct {
	Path, Version string
	// Hash is the hash of the tree, or BuiltinHash.
	Hash string
	// Dir is the tree's directory in the store, with the links of its path resolved. For a
	// built-in package it is no directory, and only tells the package from every other.
	Dir string
}

// NewBuiltin is the built-in package of a path at a version.
func NewBuiltin(path, version string) *Package {
	return &Package{Path: path, Version: version, Hash: BuiltinHash, Dir: "ant:/" + path + "@" + version}
}

// Builtin reports whether the package is a built-in one.
func (p *Package) Builtin() bool { return p.Hash == BuiltinHash }

// BuiltinFile is the path that names the declaration file of a built-in package, which no disk
// holds: ant:/ant/image@0.d.ant. The language server serves the file under it, as it serves the
// prelude.
func BuiltinFile(path, version string) string { return "ant:/" + path + "@" + version + ".d.ant" }

// BuiltinOfFile is the package that a path of BuiltinFile names, and false for any other path.
func BuiltinOfFile(file string) (path, version string, ok bool) {
	rest, ok := strings.CutPrefix(file, "ant:/")
	if !ok {
		return "", "", false
	}
	rest, ok = strings.CutSuffix(rest, ".d.ant")
	i := strings.LastIndexByte(rest, '@')
	if !ok || i < 0 || !IsMajor(rest[i+1:]) || CheckPackage(rest[:i]) != nil {
		return "", "", false
	}
	return rest[:i], rest[i+1:], true
}

// String names the package as a message does.
func (p *Package) String() string { return p.Path + " " + p.Version }

// Line is the line of the package's version.
func (p *Package) Line() string { return LineOf(p.Version) }

// Name is how a trace names a file of the package: the package's path, @, its version, and the
// file's path from the package root (ant-lang.md section 8).
func (p *Package) Name(file string) string { return p.Path + "@" + p.Version + "/" + file }
