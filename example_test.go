package ant_test

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"ant-lang.org"
	"ant-lang.org/value"
)

// Running a program from a string, with its output captured.
func Example_run() {
	src := `
for name in Os.args() { println("hello, ${name}") }
`
	prog, err := ant.Load("main.ant", ant.WithSource("main.ant", src))
	if err != nil {
		fmt.Println(err)
		return
	}
	var out strings.Builder
	err = prog.Run(context.Background(), ant.WithStdout(&out), ant.WithArgs([]string{"ada", "linus"}))
	fmt.Print(out.String())
	fmt.Println("exit status", ant.ExitStatus(err))
	// Output:
	// hello, ada
	// hello, linus
	// exit status 0
}

// Calling an Ant function from Go.
func Example_call() {
	src := `
type Point = { x: float64, y: float64 }

func scale(p: Point, k: float64): Point { Point{ x: p.x * k, y: p.y * k } }
`
	prog, err := ant.Load("geometry.ant", ant.WithSource("geometry.ant", src))
	if err != nil {
		fmt.Println(err)
		return
	}
	in, err := prog.Start(context.Background())
	if err != nil {
		fmt.Println(err)
		return
	}
	defer in.Close()
	pointTag, _ := in.Value("Point")
	scale, _ := in.Func("scale")
	p := value.NewRecord(pointTag.(*value.Tag), []value.Value{1.5, 2.0})
	result, err := scale.Call(p, 2.0)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(value.Render(result))
	// Output:
	// Point{ x: 3.0, y: 4.0 }
}

// Giving a program a host namespace, declared in Ant notation and implemented in Go.
func Example_namespace() {
	store := map[string]string{}
	kv := ant.Namespace{
		Name: "Kv",
		Signatures: `
type Kv.Pair = { key: string, v: string }

func Kv.get(key: string): string | null
func Kv.set(key: string, v: string): void
func Kv.pairs(): Array[Kv.Pair]
`,
		Funcs: map[string]ant.HostFunc{
			"get": func(rt ant.Runtime, args []value.Value) (value.Value, error) {
				if v, ok := store[args[0].(string)]; ok {
					return v, nil
				}
				return value.Null, nil
			},
			"set": func(rt ant.Runtime, args []value.Value) (value.Value, error) {
				store[args[0].(string)] = args[1].(string)
				return value.Void, nil
			},
			"pairs": func(rt ant.Runtime, args []value.Value) (value.Value, error) {
				// The program holds the tag of Kv.Pair; a record needs that one.
				pair, _ := rt.Tag("Kv.Pair")
				var pairs []value.Value
				for _, key := range slices.Sorted(maps.Keys(store)) {
					pairs = append(pairs, value.NewRecord(pair, []value.Value{key, store[key]}))
				}
				return value.NewArray(pairs), nil
			},
		},
	}
	src := `
Kv.set("greeting", "hi")
println(Kv.get("greeting") ?? "missing")
println(Kv.get("other") ?? "missing")
for p in Kv.pairs() { println("${p.key} = ${p.v}") }
`
	prog, err := ant.Load("main.ant", ant.WithSource("main.ant", src), ant.WithNamespace(kv), ant.WithoutNamespaces("File", "Http"))
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := prog.Run(context.Background(), ant.WithStdout(os.Stdout)); err != nil {
		fmt.Println(err)
	}
	// Output:
	// hi
	// missing
	// greeting = hi
}

// Building a package into a host, declared in a declaration file and implemented in Go. A
// program imports it by its path and version, with no store and no project file.
func Example_package() {
	db := ant.Package{
		Path:    "example.com/db",
		Version: 1,
		Signatures: `
type Row = { id: int, name: string }

// find returns the rows whose name starts with prefix, limit at most.
func find(prefix: string, limit: int = 100): Array[Row]
`,
		Funcs: map[string]ant.HostFunc{
			"find": func(rt ant.Runtime, args []value.Value) (value.Value, error) {
				// The names of the declaration file are the package's own: Row, not Db.Row.
				row, _ := rt.Tag("Row")
				var rows []value.Value
				for i, name := range []string{"ada", "alan", "linus"} {
					if strings.HasPrefix(name, args[0].(string)) && int64(len(rows)) < args[1].(int64) {
						rows = append(rows, value.NewRecord(row, []value.Value{int64(i + 1), name}))
					}
				}
				return value.NewArray(rows), nil
			},
		},
	}
	src := `
import "example.com/db@1" { find }

for row in find("a") { println("${row.id} ${row.name}") }
println(find("a", limit: 1).length())
`
	prog, err := ant.Load("main.ant", ant.WithSource("main.ant", src), ant.WithPackage(db))
	if err != nil {
		fmt.Println(err)
		return
	}
	if errs := ant.Errors(prog.Check()); len(errs) > 0 {
		fmt.Println(errs)
		return
	}
	if err := prog.Run(context.Background(), ant.WithStdout(os.Stdout)); err != nil {
		fmt.Println(err)
	}
	// Output:
	// 1 ada
	// 2 alan
	// 1
}
