package pkg

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// ManifestName is the name of the file at the root of a package and of a project.
const ManifestName = "ant.json"

// VendorName is the directory beside a project file that holds a copy of the project's packages,
// in the store's layout, which ant vendor writes (packages.md section 10).
const VendorName = "ant.vendor"

// SkipsVendor reports whether a walk of a directory tree passes over dir: an ant.vendor beside a
// project file, whose files are the project's packages and not its own (packages.md section
// 10). A walk still enters one that it was given to walk.
func SkipsVendor(dir string) bool {
	if filepath.Base(dir) != VendorName {
		return false
	}
	info, err := os.Stat(filepath.Join(filepath.Dir(dir), ManifestName))
	return err == nil && info.Mode().IsRegular()
}

// A Manifest is an ant.json (packages.md section 1).
type Manifest struct {
	// Main is the library file that an import of the package's name reads, or "".
	Main string
	// Bin maps command names to script files.
	Bin map[string]string
	// Dependencies and DevDependencies map names to requirements. Those of a dependency's
	// ant.json are not read, and DevDependencies is then nil.
	Dependencies, DevDependencies map[string]Requirement
}

// The ways an ant.json is read.
const (
	// OfProject reads the ant.json of the project at hand: every field, and an unknown one is
	// an error.
	OfProject = iota
	// OfDependency reads that of a dependency: main, bin and dependencies. An unknown field is
	// ignored, so a later field does not break an older ant, and devDependencies are not read.
	OfDependency
	// OfRoot reads that of a package whose file is a program's root, as when an editor opens a
	// dependency: as a dependency's, and devDependencies too.
	OfRoot
)

// ParseManifest reads an ant.json in one of the three ways.
func ParseManifest(data []byte, mode int) (*Manifest, error) {
	if len(data) > MaxFileSize {
		return nil, errTooLarge
	}
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("it is not UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, fmt.Errorf("it is not a JSON object")
	}
	m := &Manifest{}
	seen := map[string]bool{}
	for dec.More() {
		field, err := key(dec)
		if err != nil {
			return nil, err
		}
		if seen[field] {
			return nil, fmt.Errorf("the field %q is written twice", field)
		}
		seen[field] = true
		switch {
		case field == "main":
			if m.Main, err = str(dec); err != nil {
				return nil, fmt.Errorf("main is not a string")
			}
			if err := CheckFile(m.Main); err != nil {
				return nil, fmt.Errorf("main: %s", err)
			}
			if Internal(m.Main) {
				return nil, fmt.Errorf("main: %q is an internal file, which only the package's own files import, and an import of the package's name reads main from outside it", m.Main)
			}
		case field == "bin":
			if m.Bin, err = object(dec, field); err != nil {
				return nil, err
			}
			for name, file := range m.Bin {
				if err := CheckName(name); err != nil {
					return nil, fmt.Errorf("bin: %s", err)
				}
				if err := CheckFile(file); err != nil {
					return nil, fmt.Errorf("bin: %s: %s", name, err)
				}
			}
		case field == "dependencies" || field == "devDependencies" && mode != OfDependency:
			entries, err := object(dec, field)
			if err != nil {
				return nil, err
			}
			reqs := map[string]Requirement{}
			for name, value := range entries {
				if err := CheckDependencyName(name); err != nil {
					return nil, fmt.Errorf("%s: %s", field, err)
				}
				if reqs[name], err = ParseRequirement(value); err != nil {
					return nil, fmt.Errorf("%s: %s: %s", field, name, err)
				}
				if IsBuiltinPath(name) && reqs[name].Path != name {
					return nil, fmt.Errorf("%s: the name %s stands only for the built-in package of that path, and not for %s", field, name, reqs[name].Path)
				}
			}
			if field == "dependencies" {
				m.Dependencies = reqs
			} else {
				m.DevDependencies = reqs
			}
		case mode == OfProject:
			return nil, fmt.Errorf("the field %q is not one of main, bin, dependencies and devDependencies", field)
		default:
			// A later field does not break an older ant, and devDependencies are not read.
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return nil, fmt.Errorf("it is not JSON: %s", jsonError(err))
			}
		}
	}
	if _, err := dec.Token(); err != nil {
		return nil, fmt.Errorf("it is not JSON: %s", jsonError(err))
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("it holds more than one JSON object")
	}
	// A name appears once across the two sections, and so does a path with a line.
	names := m.Names()
	lines := map[string]string{}
	for i, name := range names {
		if i > 0 && names[i-1] == name {
			return nil, fmt.Errorf("the name %q is in dependencies and in devDependencies", name)
		}
		req, _ := m.Lookup(name)
		line := req.Path + " " + req.Line()
		if other, ok := lines[line]; ok {
			return nil, fmt.Errorf("%s and %s both name %s in line %s: a package has one name for each line", other, name, req.Path, req.Line())
		}
		lines[line] = name
	}
	return m, nil
}

// jsonError is a decoding error without the prefix of the package that reports it.
func jsonError(err error) string {
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return "it ends early"
	}
	return strings.TrimPrefix(strings.TrimPrefix(err.Error(), "json: "), "jsontext: ")
}

func key(dec *json.Decoder) (string, error) {
	t, err := dec.Token()
	if err != nil {
		return "", fmt.Errorf("it is not JSON: %s", jsonError(err))
	}
	s, ok := t.(string)
	if !ok {
		return "", fmt.Errorf("it is not JSON: a field has no name")
	}
	return s, nil
}

func str(dec *json.Decoder) (string, error) {
	t, err := dec.Token()
	if err != nil {
		return "", err
	}
	s, ok := t.(string)
	if !ok {
		return "", fmt.Errorf("not a string")
	}
	return s, nil
}

// object reads the value of a field as an object whose values are strings, in which no name is
// written twice.
func object(dec *json.Decoder, field string) (map[string]string, error) {
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, fmt.Errorf("%s is not an object", field)
	}
	out := map[string]string{}
	for dec.More() {
		name, err := key(dec)
		if err != nil {
			return nil, err
		}
		if _, dup := out[name]; dup {
			return nil, fmt.Errorf("%s: the name %q is written twice", field, name)
		}
		if out[name], err = str(dec); err != nil {
			return nil, fmt.Errorf("%s: the value of %q is not a string", field, name)
		}
	}
	if _, err := dec.Token(); err != nil {
		return nil, fmt.Errorf("it is not JSON: %s", jsonError(err))
	}
	return out, nil
}

// Names lists the names of both sections in byte order.
func (m *Manifest) Names() []string {
	names := make([]string, 0, len(m.Dependencies)+len(m.DevDependencies))
	for name := range m.Dependencies {
		names = append(names, name)
	}
	for name := range m.DevDependencies {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Lookup finds the requirement of a name, and whether it is a dev dependency.
func (m *Manifest) Lookup(name string) (req Requirement, dev bool) {
	if req, ok := m.Dependencies[name]; ok {
		return req, false
	}
	req, dev = m.DevDependencies[name]
	return req, dev
}

// Has reports whether the manifest names a dependency so.
func (m *Manifest) Has(name string) bool {
	_, ok := m.Dependencies[name]
	_, dev := m.DevDependencies[name]
	return ok || dev
}

// Requirements lists the requirements of both sections, in the order of their names.
func (m *Manifest) Requirements() []Requirement {
	var out []Requirement
	for _, name := range m.Names() {
		req, _ := m.Lookup(name)
		out = append(out, req)
	}
	return out
}

// Format writes the manifest in its one form: two spaces of indentation, the fields in the
// order main, bin, dependencies, devDependencies, a field with nothing in it left out, the names
// of each object in byte order, and a newline at the end.
func (m *Manifest) Format() []byte {
	var fields []string
	if m.Main != "" {
		fields = append(fields, `  "main": `+quote(m.Main))
	}
	section := func(field string, entries map[string]string) {
		if len(entries) == 0 {
			return
		}
		names := make([]string, 0, len(entries))
		for name := range entries {
			names = append(names, name)
		}
		sort.Strings(names)
		var sb strings.Builder
		sb.WriteString("  " + quote(field) + ": {\n")
		for i, name := range names {
			sb.WriteString("    " + quote(name) + ": " + quote(entries[name]))
			if i < len(names)-1 {
				sb.WriteByte(',')
			}
			sb.WriteByte('\n')
		}
		sb.WriteString("  }")
		fields = append(fields, sb.String())
	}
	requirements := func(reqs map[string]Requirement) map[string]string {
		out := map[string]string{}
		for name, req := range reqs {
			out[name] = req.String()
		}
		return out
	}
	section("bin", m.Bin)
	section("dependencies", requirements(m.Dependencies))
	section("devDependencies", requirements(m.DevDependencies))
	if len(fields) == 0 {
		return []byte("{}\n")
	}
	return []byte("{\n" + strings.Join(fields, ",\n") + "\n}\n")
}

// quote writes a string as JSON does, with < > and & as they are.
func quote(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.Encode(s)
	return strings.TrimSuffix(buf.String(), "\n")
}
