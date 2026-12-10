package ant_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"ant-lang.org"
	"ant-lang.org/internal/pkg/project"
	"ant-lang.org/internal/pkg/store"
	"ant-lang.org/value"
)

// geoDecls is the declaration file of a built-in package that only the tests have.
const geoDecls = `//! Points of the plane, for the tests.

// Point is a point. Its y is 0 when it is not given.
type Point = { x: int, y: int = 0 }

// Circle is a circle around a point.
type Circle = { center: Point, radius: int }

// Shape is a point or a circle.
type Shape = Point | Circle

// Point.new makes a point, scaled.
func Point.new(x: int, y: int = 7, scale: int = 1): Point

// Point.sum adds the two coordinates.
func Point.sum(p: Point): int

// Point.shift moves p by another point.
func Point.shift(p: Point, by: Point = Point{ x: 1 }): Point

// Point.each calls f with each coordinate.
func Point.each(p: Point, f: func(int): void): void

// Point.fail always fails.
func Point.fail(p: Point): void

// area is the area of the square around a shape.
func area(s: Shape): int

// origin is the point at 0, 0.
func origin(): Point
`

func geoPoint(rt ant.Runtime, x, y int64) value.Value {
	tag, ok := rt.Tag("Point")
	if !ok {
		panic("no Point")
	}
	return value.NewRecord(tag, []value.Value{x, y})
}

func geoXY(v value.Value) (int64, int64) {
	r := v.(*value.Record)
	return r.Get(0).(int64), r.Get(1).(int64)
}

// geo is the package at a version. Version 2 doubles what area returns, so that a test can
// tell the two apart.
func geo(version int) ant.Package {
	return ant.Package{Path: "example.com/geo", Version: version, Signatures: geoDecls, Funcs: map[string]ant.HostFunc{
		"Point.new": func(rt ant.Runtime, args []value.Value) (value.Value, error) {
			scale := args[2].(int64)
			return geoPoint(rt, args[0].(int64)*scale, args[1].(int64)*scale), nil
		},
		"Point.sum": func(rt ant.Runtime, args []value.Value) (value.Value, error) {
			x, y := geoXY(args[0])
			return x + y, nil
		},
		"Point.shift": func(rt ant.Runtime, args []value.Value) (value.Value, error) {
			x, y := geoXY(args[0])
			dx, dy := geoXY(args[1])
			return geoPoint(rt, x+dx, y+dy), nil
		},
		"Point.each": func(rt ant.Runtime, args []value.Value) (value.Value, error) {
			x, y := geoXY(args[0])
			rt.Call(args[1], x)
			rt.Call(args[1], y)
			return nil, nil
		},
		"Point.fail": func(rt ant.Runtime, args []value.Value) (value.Value, error) {
			return nil, errors.New("geo: a point cannot fail")
		},
		"area": func(rt ant.Runtime, args []value.Value) (value.Value, error) {
			r := args[0].(*value.Record)
			side := int64(1)
			if r.Tag.Name == "Circle" {
				side = 2 * r.Get(1).(int64)
			}
			return side * side * int64(version), nil
		},
		"origin": func(rt ant.Runtime, args []value.Value) (value.Value, error) { return geoPoint(rt, 0, 0), nil },
	}}
}

// runBuiltin runs a script and returns what it printed, and its error.
func runBuiltin(t *testing.T, src string, opts ...ant.Option) (string, string, error) {
	t.Helper()
	opts = append([]ant.Option{ant.WithSource("main.ant", src)}, opts...)
	prog, err := ant.Load("main.ant", opts...)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	for _, d := range prog.Check() {
		t.Errorf("check: %s:%d:%d: %s", d.Pos.Path, d.Pos.Line, d.Pos.Col, d.Message)
	}
	var out, errOut strings.Builder
	err = prog.Run(context.Background(), ant.WithStdout(&out), ant.WithStderr(&errOut))
	return out.String(), errOut.String(), err
}

// TestBuiltinPackage runs a program that pins a built-in package, in a host that gives it no
// store of packages and no file system: nothing is fetched, and the package's module is bound
// from the host (packages.md section 12).
func TestBuiltinPackage(t *testing.T) {
	src := `import "example.com/geo@1" { Point, Circle, Shape, area, origin }
import "example.com/geo@1" Geo

let p = Point.new(1)
println(p)
println(Point.new(1, 2, scale: 10))
println(Point.new(scale: 3, x: 2))
println(p.sum())
println(p.shift())
println(p.shift(Point{ x: 10, y: 20 }))
println(Point{ x: 5 })
var seen: Array[int] = []
p.each({ seen.push(x) })
println(seen)
println(area(Circle{ center: origin(), radius: 2 }))
println(Geo.area(p))
let s: Shape = Geo.origin()
println(s is Geo.Point)
println(type(Point) == type(Geo.Point))
let f = Point.sum
println(f(p))
println([Point.new(1), Point.new(2)].map(Point.sum))
`
	out, _, err := runBuiltin(t, src, ant.WithPackage(geo(1)))
	if err != nil {
		t.Fatal(err)
	}
	want := `Point{ x: 1, y: 7 }
Point{ x: 10, y: 20 }
Point{ x: 6, y: 21 }
8
Point{ x: 2, y: 7 }
Point{ x: 11, y: 27 }
Point{ x: 5, y: 0 }
[1, 7]
16
1
true
true
8
[8, 9]
`
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

// TestBuiltinPanic reports a panic of a function of a built-in package at the call, with no
// frame of the function, as a panic of the standard library is reported.
func TestBuiltinPanic(t *testing.T) {
	src := `import "example.com/geo@1" { Point }

func run(): void {
  Point.new(1).fail()
}
run()
`
	_, errOut, err := runBuiltin(t, src, ant.WithPackage(geo(1)))
	var pe *ant.PanicError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v", err)
	}
	if pe.Message != "geo: a point cannot fail" || len(pe.Trace) != 2 || pe.Trace[0].Function != "run" || pe.Trace[0].Pos.Line != 4 {
		t.Errorf("panic %q, trace %+v\n%s", pe.Message, pe.Trace, errOut)
	}
}

// TestBuiltinVersions has two versions of a package side by side, which are two modules and
// two sets of types, and a version that the host does not have.
func TestBuiltinVersions(t *testing.T) {
	src := `import "example.com/geo@1" One
import "example.com/geo@2" Two

let p = One.Point.new(1)
println(One.area(p))
println(Two.area(Two.Point.new(1)))
let any: One.Point | Two.Point = Two.origin()
println(any is One.Point)
println(any is Two.Point)
`
	out, _, err := runBuiltin(t, src, ant.WithPackage(geo(1)), ant.WithPackage(geo(2)))
	if err != nil || out != "1\n2\nfalse\ntrue\n" {
		t.Errorf("out %q, err %v", out, err)
	}

	_, err = ant.Load("main.ant", ant.WithSource("main.ant", `import "example.com/geo@3" { Point }`), ant.WithPackage(geo(1)), ant.WithPackage(geo(2)))
	var le *ant.LoadError
	if !errors.As(err, &le) || len(le.Diagnostics) != 1 {
		t.Fatalf("err = %v", err)
	}
	d := le.Diagnostics[0]
	want := `cannot import "example.com/geo@3": the host that runs the program has no built-in package example.com/geo@3; it has example.com/geo@1 and example.com/geo@2`
	if d.Message != want || d.Code != "missing-module" {
		t.Errorf("%s: %s", d.Code, d.Message)
	}

	// A host with no package of the path at all.
	_, err = ant.Load("main.ant", ant.WithSource("main.ant", `import "ant/image@1" { Image }`))
	if !errors.As(err, &le) || !strings.Contains(le.Diagnostics[0].Message, "has no built-in package ant/image@1") {
		t.Errorf("err = %v", err)
	}
}

// TestBuiltinChecked type-checks the uses of a built-in package as those of any module.
func TestBuiltinChecked(t *testing.T) {
	src := `import "example.com/geo@1" { Point, area }

let p = Point.new("one")
let n: string = p.sum()
area(1)
Point.missing()
Point.new(1, depth: 2)
`
	prog, err := ant.Load("main.ant", ant.WithSource("main.ant", src), ant.WithPackage(geo(1)))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range prog.Check() {
		got = append(got, fmt.Sprintf("%d: %s: %s", d.Pos.Line, d.Code, d.Message))
	}
	want := []string{
		"3: type-mismatch",
		"4: type-mismatch",
		"5: type-mismatch",
		"6: no-member: Point has no member missing",
		"7: arguments: Point.new has no parameter depth",
	}
	if len(got) != len(want) {
		t.Fatalf("diagnostics:\n%s", strings.Join(got, "\n"))
	}
	for i := range want {
		if !strings.HasPrefix(got[i], want[i]) {
			t.Errorf("got %q, want %q", got[i], want[i])
		}
	}
}

// TestBuiltinInProject imports a built-in package by the name a project file gives it, on the
// disk with a store and in a host's fs.FS: the lock has its line, and nothing is fetched.
func TestBuiltinInProject(t *testing.T) {
	manifest := `{ "dependencies": { "geo": "example.com/geo@1", "geo2": "example.com/geo@2" } }` + "\n"
	main := `import "geo" { Point }
import "geo2" Two

println(Point.new(1).sum() + Two.area(Two.origin()))
`
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ant.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.ant"), []byte(main), 0o644); err != nil {
		t.Fatal(err)
	}
	storeDir := t.TempDir()
	var changed strings.Builder
	cmd := &project.Command{Packages: project.New(store.New(storeDir)), Dir: dir, Stdout: &changed}
	if err := cmd.Lock(); err != nil {
		t.Fatal(err)
	}
	if changed.String() != "+ example.com/geo 1\n+ example.com/geo 2\n" {
		t.Errorf("ant lock printed %q", changed.String())
	}
	lock, err := os.ReadFile(filepath.Join(dir, "ant.lock"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(lock), "\nexample.com/geo 1 builtin\nexample.com/geo 2 builtin\n") {
		t.Errorf("lock:\n%s", lock)
	}

	run := func(opts ...ant.Option) string {
		t.Helper()
		prog, err := ant.Load(filepath.Join(dir, "main.ant"), opts...)
		if err != nil {
			t.Fatalf("load: %v", err)
		}
		if diags := prog.Check(); len(diags) > 0 {
			t.Errorf("check: %v", diags)
		}
		var out strings.Builder
		if err := prog.Run(context.Background(), ant.WithStdout(&out)); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if out := run(ant.WithStore(storeDir), ant.WithPackage(geo(1)), ant.WithPackage(geo(2))); out != "10\n" {
		t.Errorf("out %q", out)
	}
	if entries, _ := os.ReadDir(storeDir); len(entries) > 0 {
		t.Errorf("the store holds %v: a built-in package is not in it", entries)
	}

	// The same project in a host's fs.FS, which has no store and no ant.vendor.
	fsys := fstest.MapFS{
		"app/ant.json": {Data: []byte(manifest)},
		"app/ant.lock": {Data: lock},
		"app/main.ant": {Data: []byte(main)},
	}
	prog, err := ant.Load("app/main.ant", ant.WithFS(fsys), ant.WithPackage(geo(1)), ant.WithPackage(geo(2)))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := prog.Run(context.Background(), ant.WithStdout(&out)); err != nil || out.String() != "10\n" {
		t.Errorf("fs.FS: out %q, err %v", out.String(), err)
	}

	// A script there pins it, with no project file.
	script := fstest.MapFS{"s.ant": {Data: []byte(`import "example.com/geo@1" { origin }` + "\nprintln(origin())\n")}}
	prog, err = ant.Load("s.ant", ant.WithFS(script), ant.WithPackage(geo(1)))
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := prog.Run(context.Background(), ant.WithStdout(&out)); err != nil || out.String() != "Point{ x: 0, y: 0 }\n" {
		t.Errorf("fs.FS script: out %q, err %v", out.String(), err)
	}

	// The host lacks a version that the lock has: only the import that reaches it says so.
	_, err = ant.Load(filepath.Join(dir, "main.ant"), ant.WithStore(storeDir), ant.WithPackage(geo(1)))
	var le *ant.LoadError
	if !errors.As(err, &le) || len(le.Diagnostics) != 1 || le.Diagnostics[0].Pos.Line != 2 ||
		!strings.Contains(le.Diagnostics[0].Message, `cannot import "geo2": the host that runs the program has no built-in package example.com/geo@2; it has example.com/geo@1`) {
		t.Errorf("err = %v", err)
	}
}

// TestBuiltinSession imports a built-in package in a session, which keeps it for its inputs.
func TestBuiltinSession(t *testing.T) {
	s, err := ant.NewSession(context.Background(), ant.WithPackage(geo(1)), ant.WithStdout(&strings.Builder{}))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Eval(`import "example.com/geo@1" { Point }`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Eval(`let p = Point.new(2, 3)`); err != nil {
		t.Fatal(err)
	}
	v, err := s.Eval(`p.shift().sum()`)
	if err != nil || v != int64(6) {
		t.Errorf("v = %v, err = %v", v, err)
	}
}

// TestBuiltinOpaque runs a package that declares an opaque type: its values come from the
// package, find its functions through their type, compare by identity, and print as the name.
func TestBuiltinOpaque(t *testing.T) {
	type counter struct{ n int64 }
	p := ant.Package{
		Path:    "example.com/count",
		Version: 1,
		Signatures: `// Counter counts.
type Counter

func Counter.new(): Counter
func Counter.add(c: Counter, n: int): int
`,
		Funcs: map[string]ant.HostFunc{
			"Counter.new": func(rt ant.Runtime, args []value.Value) (value.Value, error) {
				tag, ok := rt.Tag("Counter")
				if !ok {
					return nil, errors.New("no tag")
				}
				return &value.Opaque{Tag: tag, Data: &counter{}}, nil
			},
			"Counter.add": func(rt ant.Runtime, args []value.Value) (value.Value, error) {
				c := args[0].(*value.Opaque).Data.(*counter)
				c.n += args[1].(int64)
				return c.n, nil
			},
		},
	}
	src := `import "example.com/count@1" { Counter }
let a = Counter.new()
let b = Counter.new()
a.add(2)
println("${a.add(3)} ${b.add(1)} ${a == a} ${a == b} ${a}")
func take(c: Counter | int): string {
  if c is int { "int" } else { "counter" }
}
println("${take(a)} ${take(1)}")
`
	prog, err := ant.Load("main.ant", ant.WithSource("main.ant", src), ant.WithPackage(p))
	if err != nil {
		t.Fatal(err)
	}
	if diags := prog.Check(); len(diags) > 0 {
		t.Fatal(diags)
	}
	var out strings.Builder
	if err := prog.Run(context.Background(), ant.WithStdout(&out)); err != nil || out.String() != "5 1 true false Counter\ncounter int\n" {
		t.Errorf("out %q, err %v", out.String(), err)
	}

	// is cannot test it, as it cannot test a host's opaque type.
	bad := `import "example.com/count@1" { Counter }
let c: Counter | int = Counter.new()
println(c is Counter)
`
	prog, err = ant.Load("main.ant", ant.WithSource("main.ant", bad), ant.WithPackage(p))
	if err != nil {
		t.Fatal(err)
	}
	diags := prog.Check()
	if len(diags) != 1 || !strings.Contains(diags[0].Message, "is cannot test Counter") {
		t.Errorf("diags = %v", diags)
	}
}

// TestBuiltinDeclarations refuses a package whose declaration file holds what a module could
// not export, or does not fit the functions the host gave.
func TestBuiltinDeclarations(t *testing.T) {
	noop := func(rt ant.Runtime, args []value.Value) (value.Value, error) { return nil, nil }
	cases := []struct {
		decls string
		funcs map[string]ant.HostFunc
		want  string
	}{
		{"type Db.Row = { id: int }\n", nil, "type Db.Row: a built-in package declares its types unqualified"},
		{"let Db.LIMIT: int\n", nil, "a built-in package declares no constant"},
		{"func open(): void\n", nil, "the host has no function for open"},
		{"type T = { n: int }\n", map[string]ant.HostFunc{"T.gone": noop}, "the host has a function for T.gone, which the file does not declare"},
		{"func Missing.open(): void\n", map[string]ant.HostFunc{"Missing.open": noop}, "Missing is not a type declared at the top level of this module"},
		{"func open()\n", map[string]ant.HostFunc{"open": noop}, "must state its return type"},
		{"type Error = { n: int }\n", nil, "Error"},
	}
	for _, c := range cases {
		p := ant.Package{Path: "example.com/bad", Version: 1, Signatures: c.decls, Funcs: c.funcs}
		prog, err := ant.Load("main.ant", ant.WithSource("main.ant", `import "example.com/bad@1" Bad`), ant.WithPackage(p))
		var msgs []string
		var le *ant.LoadError
		if errors.As(err, &le) {
			for _, d := range le.Diagnostics {
				msgs = append(msgs, d.Pos.Path+": "+d.Message)
			}
		} else if err == nil {
			for _, d := range prog.Check() {
				msgs = append(msgs, d.Pos.Path+": "+d.Message)
			}
		}
		if len(msgs) == 0 || !strings.Contains(msgs[0], c.want) || !strings.HasPrefix(msgs[0], "ant:/example.com/bad@1.d.ant: ") {
			t.Errorf("%q: got %q, want %q", c.decls, msgs, c.want)
		}
	}

	for _, p := range []ant.Package{{Path: "geo", Version: 1}, {Path: "ant/Image", Version: 0}, {Path: "example.com/geo", Version: -1}} {
		if _, err := ant.Load("main.ant", ant.WithSource("main.ant", ""), ant.WithPackage(p)); err == nil {
			t.Errorf("%s@%d: loaded", p.Path, p.Version)
		}
	}
}
