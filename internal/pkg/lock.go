package pkg

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// LockName is the name of a project's lock, beside its ant.json; the lock of a script is the
// script's name and ScriptLockSuffix.
const (
	LockName         = "ant.lock"
	ScriptLockSuffix = ".lock"
)

const (
	lockHeader   = "# ant lock v"
	lockFormat   = 1
	lockRequires = "# requires "
)

// Locked is one package line of a lock: a path, a version, and the hash of its file tree, or
// BuiltinHash for a built-in package, which has none.
type Locked struct {
	Path, Version, Hash string
}

// Builtin reports whether the line is that of a built-in package.
func (l Locked) Builtin() bool { return l.Hash == BuiltinHash }

// Line is the line of the version.
func (l Locked) Line() string { return LineOf(l.Version) }

// A Lock is an ant.lock, or the lock of a script (packages.md section 3).
type Lock struct {
	// Requires holds the digest of each requires line. A lock that is written has one.
	Requires []string
	Lines    []Locked
}

// ParseLock reads a lock. It takes the package lines in any order, skips a blank line, and
// takes a line that ends in a carriage return, or a last line with no newline. A line that is
// neither one of the two # lines nor three fields makes the lock malformed.
func ParseLock(data []byte) (*Lock, error) {
	if len(data) > MaxFileSize {
		return nil, errTooLarge
	}
	l := &Lock{}
	header := false
	for n, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		malformed := func(why string) error {
			return fmt.Errorf("line %d is malformed: %s", n+1, why)
		}
		if v, ok := strings.CutPrefix(line, lockHeader); ok {
			// The number as it is written: digits, with no sign and no zero before them. Any but
			// this ant's own is a higher one, however long.
			if header || v == "" || v[0] == '0' || strings.Trim(v, "0123456789") != "" {
				return nil, malformed("the first line is \"# ant lock v1\", and no other line starts as it does")
			}
			if v != strconv.Itoa(lockFormat) {
				return nil, fmt.Errorf("it is written in format v%s, which a newer ant reads: this ant reads v%d", v, lockFormat)
			}
			header = true
			continue
		}
		if !header {
			return nil, malformed("the first line is \"# ant lock v1\"")
		}
		if strings.HasPrefix(line, lockRequires) {
			digest := line[len(lockRequires):]
			if !isHex64(digest) {
				return nil, malformed("a requires line holds 64 hexadecimal digits")
			}
			l.Requires = append(l.Requires, digest)
			continue
		}
		fields := strings.Split(line, " ")
		if len(fields) != 3 || strings.HasPrefix(line, "#") {
			return nil, malformed("a package line is a path, a version and a hash, with one space between them")
		}
		if err := CheckPackage(fields[0]); err != nil {
			return nil, malformed(err.Error())
		}
		if err := CheckVersionOf(fields[0], fields[1]); err != nil {
			return nil, malformed(err.Error())
		}
		// A built-in package has a version of one number and the word builtin, and a repository
		// a version of three and a hash (packages.md section 12).
		switch builtin := IsMajor(fields[1]); {
		case builtin && fields[2] != BuiltinHash:
			return nil, malformed(fmt.Sprintf("%s %s is a built-in package, whose line has the word %s in place of a hash", fields[0], fields[1], BuiltinHash))
		case !builtin && fields[2] == BuiltinHash:
			return nil, malformed(fmt.Sprintf("the word %s is for a built-in package, whose version is one number, and %s is not one", BuiltinHash, fields[1]))
		case !builtin:
			if _, err := HashHex(fields[2]); err != nil {
				return nil, malformed(err.Error())
			}
		}
		l.Lines = append(l.Lines, Locked{fields[0], fields[1], fields[2]})
	}
	if !header {
		return nil, fmt.Errorf("it is malformed: the first line is \"# ant lock v1\"")
	}
	return l, nil
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// Sort puts the lines in the order a lock is written in: by path in byte order, then by version.
func Sort(lines []Locked) {
	sort.Slice(lines, func(i, j int) bool {
		if lines[i].Path != lines[j].Path {
			return lines[i].Path < lines[j].Path
		}
		return Compare(lines[i].Version, lines[j].Version) < 0
	})
}

// FormatLock writes a lock for the requirements with that digest: the format line, the requires
// line, and the package lines in order.
func FormatLock(digest string, lines []Locked) []byte {
	lines = append([]Locked(nil), lines...)
	Sort(lines)
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s%d\n%s%s\n", lockHeader, lockFormat, lockRequires, digest)
	for _, l := range lines {
		fmt.Fprintf(&sb, "%s %s %s\n", l.Path, l.Version, l.Hash)
	}
	return []byte(sb.String())
}

// Digest says which requirements a lock answers: the SHA-256, in hexadecimal, of one line per
// requirement, path@version and a newline, sorted in byte order, each once.
func Digest(reqs []Requirement) string {
	lines := make([]string, 0, len(reqs))
	for _, r := range reqs {
		lines = append(lines, r.String()+"\n")
	}
	sort.Strings(lines)
	h := sha256.New()
	for i, line := range lines {
		if i == 0 || lines[i-1] != line {
			h.Write([]byte(line))
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// InDate reports why the lock is out of date for the requirements with that digest, or nil: it
// has one requires line, which is the digest, no two lines have the same path and line, and no
// two paths differ only in letter case.
func (l *Lock) InDate(digest string) error {
	if len(l.Requires) != 1 {
		return fmt.Errorf("it has %d requires lines and not one", len(l.Requires))
	}
	if l.Requires[0] != digest {
		return fmt.Errorf("the requirements changed since it was written")
	}
	seen := map[string]bool{}
	folded := map[string]string{}
	for _, line := range l.Lines {
		k := line.Path + " " + line.Line()
		if seen[k] {
			return fmt.Errorf("it has two lines for %s in line %s", line.Path, line.Line())
		}
		seen[k] = true
		if other, ok := folded[strings.ToLower(line.Path)]; ok && other != line.Path {
			return fmt.Errorf("it holds %s and %s, which differ only in letter case", other, line.Path)
		}
		folded[strings.ToLower(line.Path)] = line.Path
	}
	return nil
}

// Find is the lock's line for a path and a line of versions.
func (l *Lock) Find(path, line string) (Locked, bool) {
	for _, x := range l.Lines {
		if x.Path == path && x.Line() == line {
			return x, true
		}
	}
	return Locked{}, false
}

// Hashes maps each path and version the lock names, as path@version, to its hash, for the
// commands that write a lock: a version that a lock names keeps its hash. Two lines with one
// path and version and two hashes are an error that names both.
func (l *Lock) Hashes() (map[string]string, error) {
	out := map[string]string{}
	for _, line := range l.Lines {
		k := line.Path + "@" + line.Version
		if have, ok := out[k]; ok && have != line.Hash {
			return nil, fmt.Errorf("it has two hashes for %s %s, %s and %s", line.Path, line.Version, have, line.Hash)
		}
		out[k] = line.Hash
	}
	return out, nil
}

// Hash is the hash of a file tree, given the SHA-256 of each file by its path from the package
// root: h1: and the SHA-256, in base64, of one line per file, the file's hash in hexadecimal,
// two spaces, its path and a newline, sorted by path (packages.md section 9). It is the
// algorithm of Go's dirhash.Hash1.
func Hash(sums map[string][sha256.Size]byte) string {
	paths := make([]string, 0, len(sums))
	for p := range sums {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		sum := sums[p]
		fmt.Fprintf(h, "%x  %s\n", sum[:], p)
	}
	return "h1:" + base64.StdEncoding.EncodeToString(h.Sum(nil))
}

// HashHex is the SHA-256 a hash holds, as 64 hexadecimal digits in lower case, which names a
// directory of the store.
func HashHex(hash string) (string, error) {
	b64, ok := strings.CutPrefix(hash, "h1:")
	sum, err := base64.StdEncoding.DecodeString(b64)
	if !ok || err != nil || len(sum) != sha256.Size || base64.StdEncoding.EncodeToString(sum) != b64 {
		return "", fmt.Errorf("%q is not a hash: a hash is h1: and a SHA-256 in base64", hash)
	}
	return hex.EncodeToString(sum), nil
}

// HashOfHex is the hash that 64 hexadecimal digits name.
func HashOfHex(digits string) (string, bool) {
	sum, err := hex.DecodeString(digits)
	if err != nil || len(sum) != sha256.Size || !isHex64(digits) {
		return "", false
	}
	return "h1:" + base64.StdEncoding.EncodeToString(sum), true
}
