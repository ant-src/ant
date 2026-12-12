package sqlite_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ant-lang.org"
	"ant-lang.org/builtin/sqlite"
)

// header starts every script: the package, a database in memory, and a table of each class.
const header = `import "ant/sqlite@1" { Db, Value, Params, Changes }
let db = try Db.open(":memory:")
try db.exec("create table v (i integer, r real, t text, b blob, n integer)")
try db.exec("insert into v values (42, 1.5, 'Ada', x'00ff', null)")
`

// run runs a script after the header in dir, and returns what it printed, or the panic.
func run(t *testing.T, dir, src string) string {
	t.Helper()
	path := filepath.Join(dir, "main.ant")
	prog, err := ant.Load(path, ant.WithSource(path, header+src), ant.WithPackage(sqlite.Package))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	for _, d := range prog.Check() {
		if d.Severity != "error" {
			continue
		}
		t.Fatalf("check: %d:%d: %s", d.Pos.Line-4, d.Pos.Col, d.Message)
	}
	var out strings.Builder
	err = prog.Run(context.Background(), ant.WithStdout(&out), ant.WithStderr(io.Discard))
	if err != nil {
		return out.String() + firstLine(err.Error())
	}
	return out.String()
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}

type script struct {
	name, src, want string
}

func runAll(t *testing.T, cases []script) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := run(t, t.TempDir(), c.src)
			if strings.TrimSpace(got) != strings.TrimSpace(c.want) {
				t.Errorf("got\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

// TestRead reads each column at each type of the table of forms.
func TestRead(t *testing.T) {
	read := func(typ, col string) string {
		return `println(db.get(type(` + typ + `), "select ` + col + ` from v"))`
	}
	runAll(t, []script{
		{"int", read("int", "i"), "Ok{ value: 42 }"},
		{"int8 in range", read("int8", "i"), "Ok{ value: 42 }"},
		{"int8 out of range", read("int8", "300"), `Err{ error: Error{ message: "row 1, column 300: want int8, got INTEGER 300", kind: null } }`},
		{"byte negative", read("byte", "-1"), `Err{ error: Error{ message: "row 1, column -1: want byte, got INTEGER -1", kind: null } }`},
		{"uint64", read("uint64", "9223372036854775807"), "Ok{ value: 9223372036854775807 }"},
		{"int at REAL", read("int", "r"), `Err{ error: Error{ message: "row 1, column r: want int, got REAL 1.5", kind: null } }`},
		{"int at TEXT", read("int", "'42'"), `Err{ error: Error{ message: "row 1, column '42': want int, got TEXT \"42\"", kind: null } }`},
		{"int at NULL", read("int", "n"), `Err{ error: Error{ message: "row 1, column n: want int, got NULL", kind: null } }`},
		{"float64 at REAL", read("float64", "r"), "Ok{ value: 1.5 }"},
		{"float64 at INTEGER", read("float64", "i"), "Ok{ value: 42.0 }"},
		{"float32", read("float32", "r"), "Ok{ value: 1.5 }"},
		{"bool", `println(db.query(type(bool), "select 0 union all select 1"))`, "Ok{ value: [false, true] }"},
		{"bool at 2", read("bool", "2"), `Err{ error: Error{ message: "row 1, column 2: want bool, got INTEGER 2", kind: null } }`},
		{"string", read("string", "t"), `Ok{ value: "Ada" }`},
		{"string at BLOB", read("string", "b"), `Err{ error: Error{ message: "row 1, column b: want string, got BLOB of 2 bytes", kind: null } }`},
		{"Bytes", `println(Encoding.toHex((try db.get(type(Bytes), "select b from v")) ?? Bytes.new()))`, `00ff`},
		{"null", read("null", "n"), "Ok{ value: null }"},
		{"nullable", read("string | null", "n"), "Ok{ value: null }"},
		{"Value", `println(db.query(type(Array[Value]), "select * from v"))`, `Ok{ value: [[42, 1.5, "Ada", Bytes(00 ff), null]] }`},
		{"float64 | int", `println(db.query(type(float64 | int), "select 1 union all select 2.5"))`, "Ok{ value: [1, 2.5] }"},
		{"named primitive", "type Id = int\n" + `let id = try db.get(type(Id), "select i from v")` + "\nprintln(id is Id)", "true"},
		{"named primitive misfit", "type Id = int\n" + read("Id", "t"), `Err{ error: Error{ message: "row 1, column t: want Id, got TEXT \"Ada\"", kind: null } }`},
		{"Instant", read("Time.Instant", "'2026-12-09T10:00:00Z'"), "Ok{ value: 2026-12-09T10:00:00Z }"},
		{"PlainDate", read("Time.PlainDate", "date('2026-12-09T10:00:00Z')"), "Ok{ value: 2026-12-09 }"},
		{"PlainDateTime", read("Time.PlainDateTime", "datetime('2026-12-09T10:00:00Z')"), "Ok{ value: 2026-12-09T10:00:00 }"},
		{"Instant from datetime", read("Time.Instant", "datetime('2026-12-09T10:00:00Z')"), "Ok{ value: 2026-12-09T10:00:00Z }"},
		{"Instant with a fraction", read("Time.Instant", "strftime('%Y-%m-%d %H:%M:%f', '2026-12-09T10:00:00.25Z')"), "Ok{ value: 2026-12-09T10:00:00.25Z }"},
		{"Instant from a date", read("Time.Instant", "'2026-12-09'"), `Err{ error: Error{ message: "row 1, column '2026-12-09': want Time.Instant, got TEXT \"2026-12-09\"", kind: null } }`},
		{"float32 out of range", read("float32", "1e300"), `Err{ error: Error{ message: "row 1, column 1e300: want float32, got REAL 1e+300", kind: null } }`},
		{"Duration", read("Time.Duration", "'PT1H'"), "Ok{ value: PT1H }"},
		{"bad UTF-8", `println((try db.get(type(string), "select cast(x'41ff42' as text)")) == "A\u{FFFD}B")`, "true"},
	})
}

// TestNoForm panics on a type with no SQLite form, as Json does.
func TestNoForm(t *testing.T) {
	runAll(t, []script{
		{"array field", "type U = { tags: Array[string] }\n" + `db.query(type(U), "select 1 as tags")`, "panic: Db.query: U.tags: Array[string] has no SQLite form"},
		{"int | bool", `db.query(type(int | bool), "select 1")`, "panic: Db.query: int | bool: int and bool are both read from INTEGER"},
		{"record in a union", "type U = { a: int }\n" + `db.query(type(U | null), "select 1 as a")`, "panic: Db.query: U | null: U is a record, which reads a whole row and is no member of a union"},
		{"anonymous record", `db.query(type({ a: int }), "select 1 as a")`, "panic: Db.query: { a: int } has no SQLite form"},
		{"map of int", `db.query(type(Map[int, Value]), "select 1")`, "panic: Db.query: Map[int, Value] has no SQLite form: a column's name is a string, and int is not"},
		{"nested array", `db.query(type(Array[Array[int]]), "select 1")`, "panic: Db.query: Array[int] has no SQLite form"},
		{"record param", "type U = { id: int, tags: Array[string] }\n" + `db.exec("select :id, :tags", U{ id: 1, tags: [] })`, "panic: Db.exec: the field tags of U is array, which has no SQLite form"},
	})
}

// TestRows reads rows at records, maps, arrays, and one column.
func TestRows(t *testing.T) {
	runAll(t, []script{
		{"record", "type R = { i: int, t: string }\n" + `println(db.query(type(R), "select * from v"))`, `Ok{ value: [R{ i: 42, t: "Ada" }] }`},
		{"default", "type R = { i: int, label: string = \"none\" }\n" + `println(db.query(type(R), "select i from v"))`, `Err{ error: Error{ message: "no column for the field label of R", kind: null } }`},
		{"snake_case", "type R = { userId: int, createdAt: string, at2: int }\n" + `println(db.get(type(R), "select 1 as user_id, 'x' as created_at, 2 as at2"))`, `Ok{ value: R{ userId: 1, createdAt: "x", at2: 2 } }`},
		{"exact name first", "type R = { userId: int }\n" + `println(db.get(type(R), "select 1 as user_id, 2 as userId"))`, `Ok{ value: R{ userId: 2 } }`},
		{"two snake_case columns", "type R = { userId: int }\n" + `println(db.get(type(R), "select 1 as user_id, 2 as user_id"))`, `Err{ error: Error{ message: "two columns are read by the field userId of R: user_id and user_id", kind: null } }`},
		{"no fallback the other way", "type R = { user_id: int }\n" + `println(db.get(type(R), "select 1 as userId"))`, `Err{ error: Error{ message: "no column for the field user_id of R", kind: null } }`},
		{"default with a column", "type R = { i: int, t: string = \"none\" }\n" + `println(db.query(type(R), "select i, t from v"))`, `Ok{ value: [R{ i: 42, t: "Ada" }] }`},
		{"missing column", "type R = { i: int, x: int }\n" + `println(db.query(type(R), "select i from v"))`, `Err{ error: Error{ message: "no column for the field x of R", kind: null } }`},
		{"two columns", "type R = { i: int }\n" + `println(db.query(type(R), "select i, i from v"))`, `Err{ error: Error{ message: "two columns are named i", kind: null } }`},
		{"two columns no field", "type R = { t: string }\n" + `println(db.query(type(R), "select i, i, t from v"))`, `Ok{ value: [R{ t: "Ada" }] }`},
		{"map", `println(db.query(type(Map[string, Value]), "select i, t from v"))`, `Ok{ value: [Map{ "i": 42, "t": "Ada" }] }`},
		{"map two columns", `println(db.query(type(Map[string, Value]), "select i, i from v"))`, `Err{ error: Error{ message: "two columns are named i", kind: null } }`},
		{"one column", `println(db.query(type(int), "select i, i from v"))`, `Err{ error: Error{ message: "want one column for int, got 2", kind: null } }`},
		{"generic record", "type Pair[T] = { a: T, b: T }\n" + `println(db.get(type(Pair[int]), "select 1 as a, 2 as b"))`, `Ok{ value: Pair{ a: 1, b: 2 } }`},
		{"later row misfits", `println(db.query(type(int), "select 1 union all select 'x'"))`, `Err{ error: Error{ message: "row 2, column 1: want int, got TEXT \"x\"", kind: null } }`},
		{"get no row", `println(db.get(type(int), "select i from v where 0"))`, "Ok{ value: null }"},
		{"schema changed", "type R = { a: string, b: string }\n" + `try db.exec("create table t (id integer primary key, a text, b text)")
try db.exec("insert into t (a, b) values ('A', 'B')")
println(db.get(type(R), "select * from t"))
try db.exec("alter table t drop column a")
try db.exec("alter table t add column a text default 'new'")
println(db.get(type(R), "select * from t"))
try db.exec("alter table t drop column b")
println(db.get(type(R), "select * from t"))
println(db.get(type(Map[string, Value]), "select * from t"))`, `Ok{ value: R{ a: "A", b: "B" } }
Ok{ value: R{ a: "new", b: "B" } }
Err{ error: Error{ message: "no column for the field b of R", kind: null } }
Ok{ value: Map{ "id": 1, "a": "new" } }`},
		{"returning", `try db.exec("create table k (id integer primary key, s text)")
println(db.get(type(int), "insert into k (s) values ('a') returning id"))
println(db.query(type(int), "insert into k (s) values ('b'), ('c') returning id"))`, "Ok{ value: 1 }\nOk{ value: [2, 3] }"},
	})
}

// TestParams gives values by number and by name, and writes each type by the table of forms.
func TestParams(t *testing.T) {
	runAll(t, []script{
		{"array", `println(db.get(type(Array[Value]), "select ?, ?3, ?2", [1, "a", 2.5]))`, `Ok{ value: [1, 2.5, "a"] }`},
		{"numbering", `println(db.get(type(int), "select ?, ?3, ?", [1, 2, 3]))`, `Err{ error: Error{ message: "the statement has 4 parameters, and the array has 3", kind: null } }`},
		{"too few", `println(db.get(type(int), "select ? + ?", [1]))`, `Err{ error: Error{ message: "the statement has 2 parameters, and the array has 1", kind: null } }`},
		{"too many", `println(db.get(type(int), "select ?", [1, 2]))`, `Err{ error: Error{ message: "the statement has 1 parameter, and the array has 2", kind: null } }`},
		{"none given", `println(db.get(type(int), "select ?"))`, `Err{ error: Error{ message: "the statement has 1 parameter, and the array has 0", kind: null } }`},
		{"map", `println(db.get(type(Array[Value]), "select :a, @b, $c, :a", Map{ a: 1, b: "x", c: null, d: 9 }))`, `Ok{ value: [1, "x", null, 1] }`},
		{"map missing", `println(db.get(type(int), "select :a", Map{ b: 1 }))`, `Err{ error: Error{ message: "no value for the parameter :a", kind: null } }`},
		{"map unnamed", `println(db.get(type(int), "select ?", Map{ a: 1 }))`, `Err{ error: Error{ message: "the parameter ?1 has no name, and a map gives values by name", kind: null } }`},
		{"map numbered", `println(db.get(type(int), "select ?1", Map{ a: 1 }))`, `Err{ error: Error{ message: "the parameter ?1 has no name, and a map gives values by name", kind: null } }`},
		{"Instant written", "type P = { early: Time.Instant, at: Time.Instant }\n" + `let p = P{ early: try Time.parseInstant("2026-12-09T10:00:00Z"), at: try Time.parseInstant("2026-12-09T10:00:00.5Z") }
println(db.get(type(string), "select :at", p))
println(db.get(type(Time.Instant), "select :at", p))
println(db.get(type(bool), "select :early < :at", p))
println(db.get(type(bool), "select :early > datetime('2026-12-09T09:59:59Z')", p))`, `Ok{ value: "2026-12-09 10:00:00.5" }
Ok{ value: 2026-12-09T10:00:00.5Z }
Ok{ value: true }
Ok{ value: true }`},
		{"record", "type P = { a: int, b: string, unused: bool }\n" + `println(db.get(type(Array[Value]), "select :a, :b", P{ a: 1, b: "x", unused: true }))`, `Ok{ value: [1, "x"] }`},
		{"record field types", "type Id = int\ntype P = { id: Id, small: int8, at: Time.PlainDate, big: uint64 }\n" + `println(db.get(type(Array[Value]), "select :id, :small, :at, :big", P{ id: Id(3), small: int8(4), at: Time.plainDate(2026, 12, 9), big: uint64(5) }))`, `Ok{ value: [3, 4, "2026-12-09", 5] }`},
		{"time values in an array and a map", `let at = try Time.parseInstant("2026-12-09T10:00:00.5Z")
println(db.get(type(Array[Value]), "select ?, ?, ?, ?", [at, Time.plainDate(2026, 12, 9), 1h, try Time.zone("UTC")]))
println(db.get(type(bool), "select :at > datetime('2026-12-09T09:59:59Z')", Map{ at: at }))`, `Ok{ value: ["2026-12-09 10:00:00.5", "2026-12-09", "PT1H", "UTC"] }
Ok{ value: true }`},
		{"uint64 too big", "type P = { big: uint64 }\n" + `println(db.get(type(int), "select :big", P{ big: uint64(9223372036854775807) + uint64(1) }))`, `Err{ error: Error{ message: "the field big of P is 9223372036854775808, above the largest INTEGER, 2^63 − 1", kind: null } }`},
		{"bool", `println(db.get(type(Array[Value]), "select ?, ?", [true, false]))`, `Ok{ value: [1, 0] }`},
		{"NaN", `println(db.get(type(Value), "select ?", [Math.NaN]))`, `Ok{ value: null }`},
		{"Bytes", `println(db.get(type(string), "select typeof(?)", [Bytes.fromArray([255])]))`, `Ok{ value: "blob" }`},
		{"exec with params and two statements", `println(db.exec("select ?; select 2", [1]))`, `Err{ error: Error{ message: "Db.exec with parameters takes one statement, and the SQL has more", kind: null } }`},
		{"query with two statements", `println(db.query(type(int), "select 1; select 2"))`, `Err{ error: Error{ message: "Db.query takes one statement, and the SQL has more", kind: null } }`},
		{"query with a comment after", `println(db.query(type(int), "select 1; -- done"))`, `Ok{ value: [1] }`},
		{"interpolation is SQL", `let name = "x' or '1' = '1"
println(db.query(type(string), "select t from v where t = '${name}'"))
println(db.query(type(string), "select t from v where t = ?", [name]))`, "Ok{ value: [\"Ada\"] }\nOk{ value: [] }"},
	})
}

// TestExec counts the changes of each statement and the last rowid.
func TestExec(t *testing.T) {
	runAll(t, []script{
		{"several", `println(db.exec("
  create table k (id integer primary key, s text);
  insert into k (s) values ('a'), ('b');
  update k set s = 'c';
  create index ks on k (s);
"))`, "Ok{ value: Changes{ rows: 4, lastId: 2 } }"},
		{"no insert", `try db.exec("insert into v (i) values (1)")
println(db.exec("update v set i = 2"))`, "Ok{ value: Changes{ rows: 2, lastId: 0 } }"},
		{"nothing", `println(db.exec(" -- nothing "))`, "Ok{ value: Changes{ rows: 0, lastId: 0 } }"},
		{"stops at a failure", `println(db.exec("create table k (x); insert into nope values (1); create table k2 (x)"))
println(db.query(type(string), "select name from sqlite_schema where type = 'table' order by name"))`,
			"Err{ error: Error{ message: \"SQL logic error: no such table: nope\", kind: null } }\nOk{ value: [\"k\", \"v\"] }"},
		{"last_insert_rowid kept", `try db.exec("insert into v (i) values (1)")
try db.exec("update v set i = 3")
println(db.get(type(int), "select last_insert_rowid()"))`, "Ok{ value: 2 }"},
		{"syntax error", `println(db.exec("selec 1"))`, `Err{ error: Error{ message: "SQL logic error: near \"selec\": syntax error", kind: null } }`},
		{"foreign keys on", `try db.exec("create table a (id integer primary key); create table b (a integer references a(id))")
println(db.exec("insert into b values (1)"))`, `Err{ error: Error{ message: "constraint failed: FOREIGN KEY constraint failed", kind: null } }`},
		{"double-quoted string", `println(db.exec("select \"nope\""))`, `Err{ error: Error{ message: "SQL logic error: no such column: \"nope\" - should this be a string literal in single-quotes?", kind: null } }`},
	})
}

// TestStale reads a cached select * again after a change of the schema gave it other columns.
func TestStale(t *testing.T) {
	runAll(t, []script{
		{"a column added", `type B = { i: int, extra: string | null }
println(db.query(type(B), "select * from v").isOk())
try db.exec("alter table v add column extra text")
println(db.query(type(B), "select * from v"))`, "false\nOk{ value: [B{ i: 42, extra: null }] }"},
		{"a column dropped", `println(db.get(type(int), "select * from v").isOk())
try db.exec("alter table v drop column r; alter table v drop column t; alter table v drop column b; alter table v drop column n")
println(db.get(type(int), "select * from v"))`, "false\nOk{ value: 42 }"},
	})
}

// TestWholeSecond writes an instant at a whole second as datetime() does, so the two are equal.
func TestWholeSecond(t *testing.T) {
	runAll(t, []script{
		{"equal to datetime", `let at = try Time.parseInstant("2026-12-09T10:00:00Z")
try db.exec("create table e (at text)")
try db.exec("insert into e values (?), (?)", [at, try Time.parseInstant("2026-12-09T10:00:00.25Z")])
println(db.query(type(string), "select at from e order by at"))
println(db.get(type(int), "select count(*) from e where at = datetime('2026-12-09T10:00:00')"))
println(db.get(type(int), "select count(*) from e where at <= '2026-12-09 10:00:00'"))`,
			"Ok{ value: [\"2026-12-09 10:00:00\", \"2026-12-09 10:00:00.25\"] }\nOk{ value: 1 }\nOk{ value: 1 }"},
	})
}

// TestExist gives a duplicate key the kind Error.Exist, and every other broken constraint none.
func TestExist(t *testing.T) {
	const table = `try db.exec("create table u (id integer primary key, email text unique not null, age int check (age > 0))")
try db.exec("insert into u (id, email, age) values (1, 'a', 1)")
`
	runAll(t, []script{
		{"unique", table + `println(db.exec("insert into u (email) values ('a')"))`,
			`Err{ error: Error{ message: "constraint failed: UNIQUE constraint failed: u.email", kind: Error.Exist{} } }`},
		{"integer primary key", table + `println(db.exec("insert into u (id, email) values (1, 'b')"))`,
			`Err{ error: Error{ message: "constraint failed: UNIQUE constraint failed: u.id", kind: Error.Exist{} } }`},
		{"primary key", `try db.exec("create table p (k text primary key)")
try db.exec("insert into p values ('a')")
println(db.exec("insert into p values ('a')"))`,
			`Err{ error: Error{ message: "constraint failed: UNIQUE constraint failed: p.k", kind: Error.Exist{} } }`},
		{"unique index", `try db.exec("create table w (a, b); create unique index wab on w (a, b)")
try db.exec("insert into w values (1, 2)")
println(db.exec("insert into w values (1, 2)"))`,
			`Err{ error: Error{ message: "constraint failed: UNIQUE constraint failed: w.a, w.b", kind: Error.Exist{} } }`},
		{"not null", table + `println(db.exec("insert into u (email) values (null)"))`,
			`Err{ error: Error{ message: "constraint failed: NOT NULL constraint failed: u.email", kind: null } }`},
		{"check", table + `println(db.exec("insert into u (email, age) values ('b', 0)"))`,
			`Err{ error: Error{ message: "constraint failed: CHECK constraint failed: age > 0", kind: null } }`},
		{"in a transaction, wrapped", table + `let r = db.transaction({
  try db.exec("insert into u (email) values ('a')")
  Result.ok(void)
}) | Result.wrapErr("sign up")
println(r is Err && r.error.kind is Error.Exist)
println(r)`,
			`true
Err{ error: Error{ message: "sign up: constraint failed: UNIQUE constraint failed: u.email", kind: Error.Exist{} } }`},
		{"query", table + `println(db.query(type(int), "insert into u (email) values ('a') returning id"))`,
			`Err{ error: Error{ message: "constraint failed: UNIQUE constraint failed: u.email", kind: Error.Exist{} } }`},
	})
}

// TestSeq runs a statement as the loop turns.
func TestSeq(t *testing.T) {
	runAll(t, []script{
		{"all", `for r in db.rows(type(int), "select value from generate_series(1, 3)") { println(try r) }`, "1\n2\n3"},
		{"lazy", `try db.exec("create table k (x)")
let s = db.rows(type(int), "insert into k values (1) returning x")
println(db.get(type(int), "select count(*) from k"))
for r in s { println(r) }
for r in s { println(r) }
println(db.get(type(int), "select count(*) from k"))`, "Ok{ value: 0 }\nOk{ value: 1 }\nOk{ value: 1 }\nOk{ value: 2 }"},
		{"break ends the statement", `for r in db.rows(type(int), "select value from generate_series(1, 3)") { break }
println(db.exec("drop table v"))`, "Ok{ value: Changes{ rows: 0, lastId: 0 } }"},
		{"failure is last", `for r in db.rows(type(int), "select 1 union all select 'x' union all select 3") { println(r) }`,
			"Ok{ value: 1 }\nErr{ error: Error{ message: \"row 2, column 1: want int, got TEXT \\\"x\\\"\", kind: null } }"},
		{"SQL failure", `for r in db.rows(type(int), "select nope") { println(r) }`, `Err{ error: Error{ message: "SQL logic error: no such column: nope", kind: null } }`},
		{"same SQL inside", `for r in db.rows(type(int), "select value from generate_series(1, 2)") {
  for q in db.rows(type(int), "select value from generate_series(1, 2)") { println("${try r} ${try q}") }
}`, "1 1\n1 2\n2 1\n2 2"},
		{"close inside", `for r in db.rows(type(int), "select 1") { println(db.close()) }`, `Err{ error: Error{ message: "Db.close inside a transaction or a Db.rows loop of the same Db", kind: null } }`},
		{"Iter", `println(db.rows(type(int), "select value from generate_series(1, 5)") | Iter.take(2) | Iter.toArray())`, "[Ok{ value: 1 }, Ok{ value: 2 }]"},
	})
}

// TestTransaction commits on Ok, rolls back on Err and on a panic, and nests as savepoints.
func TestTransaction(t *testing.T) {
	runAll(t, []script{
		{"commit", `println(db.transaction({
  try db.exec("update v set i = 1")
  Result.ok(void)
}))
println(db.get(type(int), "select i from v"))`, "Ok{ value: void }\nOk{ value: 1 }"},
		{"rollback", `let r: Result[void, Error] = db.transaction({
  try db.exec("update v set i = 1")
  Result.err(Error{ message: "no" })
})
println(r)
println(db.get(type(int), "select i from v"))`, "Err{ error: Error{ message: \"no\", kind: null } }\nOk{ value: 42 }"},
		{"value", `let n = try db.transaction({
  try db.exec("update v set i = i + 1")
  let i = try db.get(type(int), "select i from v")
  if i == null { return Result.fail("no row") }
  Result.ok(i * 2)
})
println(n)
println(db.get(type(int), "select i from v"))`, "86\nOk{ value: 43 }"},
		{"failed statement", `println(db.transaction({
  try db.exec("update v set i = 1")
  try db.exec("insert into nope values (1)")
  Result.ok(void)
}))
println(db.get(type(int), "select i from v"))`, "Err{ error: Error{ message: \"SQL logic error: no such table: nope\", kind: null } }\nOk{ value: 42 }"},
		{"panic", `let caught = Panic.catch({
  let r: Result[void, Error] = db.transaction({
    try db.exec("update v set i = 1")
    panic("boom")
  })
  r
})
println(caught is Err)
println(db.get(type(int), "select i from v"))
println(db.transaction({ Result.ok(void) }))`, "true\nOk{ value: 42 }\nOk{ value: void }"},
		{"savepoint", `println(db.transaction({
  try db.exec("update v set i = 1")
  let inner: Result[void, Error] = db.transaction({
    try db.exec("update v set t = 'x'")
    Result.err(Error{ message: "inner" })
  })
  println(inner)
  println(db.transaction({
    try db.exec("update v set r = 9")
    Result.ok(void)
  }))
  Result.ok(void)
}))
println(db.get(type(Array[Value]), "select i, r, t from v"))`, "Err{ error: Error{ message: \"inner\", kind: null } }\nOk{ value: void }\nOk{ value: void }\nOk{ value: [1, 9.0, \"Ada\"] }"},
		{"ended inside", `println(db.transaction({
  try db.exec("update v set i = 1; commit")
  Result.ok(void)
}))
println(db.get(type(int), "select i from v"))
println(db.transaction({ Result.ok(void) }))`, "Err{ error: Error{ message: \"the transaction ended inside its function\", kind: null } }\nOk{ value: 1 }\nOk{ value: void }"},
		{"by hand", `println(db.exec("begin"))
println(db.exec("insert into v (i) values (1); savepoint s"))
println(db.get(type(int), "select count(*) from v"))
println(db.transaction({ Result.ok(void) }))`, `Err{ error: Error{ message: "a transaction begun by hand is rolled back: begin one with Db.transaction", kind: null } }
Err{ error: Error{ message: "a transaction begun by hand is rolled back: begin one with Db.transaction", kind: null } }
Ok{ value: 2 }
Ok{ value: void }`},
		{"context inside", `let slow = "with recursive c(x) as (select 1 union all select x + 1 from c) select count(*) from c"
println(db.transaction({
  try db.get(type(int), slow)
  Result.ok(void)
}, ctx: Context.new(timeout: 50ms)))
println(db.transaction({
  try db.transaction({
    let r = db.get(type(int), slow, ctx: Context.new(timeout: 10s))
    println(r)
    Result.ok(void)
  })
  Result.ok(void)
}, ctx: Context.new(timeout: 50ms)))
println(db.get(type(int), "select 1"))`, `Err{ error: Error{ message: "timeout", kind: null } }
Err{ error: Error{ message: "timeout", kind: null } }
Err{ error: Error{ message: "timeout", kind: null } }
Ok{ value: 1 }`},
		{"close inside", `println(db.transaction({ db.close() }))`, `Err{ error: Error{ message: "Db.close inside a transaction or a Db.rows loop of the same Db", kind: null } }`},
	})
}

// TestClose closes once, and every later call is an Err.
func TestClose(t *testing.T) {
	runAll(t, []script{
		{"twice", `println(db.close())
println(db.close())
println(db.exec("select 1"))
println(db.query(type(int), "select 1"))
for r in db.rows(type(int), "select 1") { println(r) }
println(db.transaction({ Result.ok(void) }))`, `Ok{ value: void }
Ok{ value: void }
Err{ error: Error{ message: "database is closed", kind: null } }
Err{ error: Error{ message: "database is closed", kind: null } }
Err{ error: Error{ message: "database is closed", kind: null } }
Err{ error: Error{ message: "database is closed", kind: null } }`},
		{"identity", `let other = try Db.open(":memory:")
println("${db == db} ${db == other} ${db}")`, "true false Db"},
	})
}

// TestOpen opens files: created, read-only, missing, and not a database.
func TestOpen(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "text.db"), []byte("not a database, but long enough to look like a header of one, or not"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := `let f = try Db.open("` + filepath.ToSlash(filepath.Join(dir, "a.db")) + `")
try f.exec("create table t (x); insert into t values (1)")
try f.close()
let ro = try Db.open("` + filepath.ToSlash(filepath.Join(dir, "a.db")) + `", readOnly: true)
println(ro.get(type(int), "select x from t"))
println(ro.exec("insert into t values (2)"))
println(ro.transaction({ Result.ok(void) }))
let missing = Db.open("` + filepath.ToSlash(filepath.Join(dir, "missing.db")) + `", create: false)
println(missing is Err && missing.error.kind is Error.NotExist)
println(Db.open(""))
let text = try Db.open("` + filepath.ToSlash(filepath.Join(dir, "text.db")) + `")
println(text.exec("select 1 from sqlite_schema"))
`
	got := run(t, dir, src)
	want := `Ok{ value: 1 }
Err{ error: Error{ message: "attempt to write a readonly database", kind: null } }
Ok{ value: void }
true
Err{ error: Error{ message: "open : no such file or directory", kind: Error.NotExist{} } }
Err{ error: Error{ message: "file is not a database", kind: null } }
`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// TestOpenRefused reports a file the system refuses as File.open does.
func TestOpenRefused(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("no file modes, or root reads every file")
	}
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked.db")
	if err := os.WriteFile(locked, nil, 0); err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(wd)
	os.Mkdir("adir", 0o755)
	got := run(t, dir, `println(Db.open("locked.db"))
println(Db.open("adir"))
`)
	want := `Err{ error: Error{ message: "open locked.db: permission denied", kind: Error.Permission{} } }
Err{ error: Error{ message: "open adir: is a directory", kind: null } }
`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// TestFileURI opens a path that starts with file: as a file of that name.
func TestFileURI(t *testing.T) {
	dir := t.TempDir()
	wd, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(wd)
	run(t, dir, `try (try Db.open("file:x.db?mode=ro")).exec("create table t (x)")`)
	if _, err := os.Stat(filepath.Join(dir, "file:x.db?mode=ro")); err != nil {
		t.Error(err)
	}
}

// TestGoroutines runs transactions from many goroutines on one Db: each sees the one before.
func TestGoroutines(t *testing.T) {
	got := run(t, t.TempDir(), `try db.exec("create table c (n integer)")
let wg = WaitGroup.new()
for g in Iter.range(0, 8) {
  wg.add(1)
  go {
    defer { wg.done() }
    for i in Iter.range(0, 50) {
      let r = db.transaction({
        let n = try db.get(type(int), "select count(*) from c")
        try db.exec("insert into c values (?)", [n ?? 0])
        Result.ok(void)
      })
      if r is Err { println(r) }
      for x in db.rows(type(int), "select n from c limit 2") { if x is Err { println(x) } }
    }
  }
}
wg.wait()
println(db.get(type(Array[int]), "select count(*), count(distinct n) from c"))
`)
	if got != "Ok{ value: [400, 400] }\n" {
		t.Errorf("got %s", got)
	}
}

// TestContext ends a slow query, a wait for the connection, and a wait for a lock of another
// connection.
func TestContext(t *testing.T) {
	dir := t.TempDir()
	file := filepath.ToSlash(filepath.Join(dir, "l.db"))
	start := time.Now()
	got := run(t, dir, `let slow = "with recursive c(x) as (select 1 union all select x + 1 from c) select count(*) from c"
println(db.get(type(int), slow, ctx: Context.new(timeout: 50ms)))
println(db.get(type(int), "select 1"))

// another goroutine holds the connection in a transaction
let held: Channel[bool] = Channel.new()
let done: Channel[bool] = Channel.new()
go {
  db.transaction({
    held.send(true)
    done.receive()
    Result.ok(void)
  })
}
held.receive()
println(db.get(type(int), "select 1", ctx: Context.new(timeout: 50ms)))
done.send(true)

// another connection holds the write lock
let a = try Db.open("`+file+`")
let b = try Db.open("`+file+`", busyTimeout: 50ms)
try a.exec("create table t (x)")
println(a.transaction({
  try b.exec("insert into t values (1)")
  Result.ok(void)
}))
`)
	want := `Err{ error: Error{ message: "timeout", kind: null } }
Ok{ value: 1 }
Err{ error: Error{ message: "timeout", kind: null } }
Err{ error: Error{ message: "database is locked", kind: null } }
`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
}

// TestDeep refuses SQL nested deeper than the library's stack allows, as an error of the
// statement, and keeps the connection.
func TestDeep(t *testing.T) {
	got := run(t, t.TempDir(), `for n in [249, 400, 999, 1000] {
  var sql = "1"
  for i in Iter.range(0, n) { sql = "(${sql} + 1)" }
  println(db.get(type(int), "select ${sql}"))
}
println(db.get(type(int), "select 1"))
`)
	want := `Ok{ value: 250 }
Err{ error: Error{ message: "SQL logic error: Expression tree is too large (maximum depth 250)", kind: null } }
Err{ error: Error{ message: "SQL logic error: Expression tree is too large (maximum depth 250)", kind: null } }
Err{ error: Error{ message: "SQL logic error: Expression tree is too large (maximum depth 250)", kind: null } }
Ok{ value: 1 }
`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// TestBroken closes a connection whose library panicked, here out of memory.
func TestBroken(t *testing.T) {
	got := run(t, t.TempDir(), `let r = db.get(type(Bytes), "select zeroblob(300000000)")
println(r)
println(db.get(type(int), "select 1"))
println(db.close())
`)
	want := "Err{ error: Error{ message: \"the connection failed and is closed: sqlite3: out of memory\", kind: null } }\nErr{ error: Error{ message: \"database is closed\", kind: null } }\nOk{ value: void }\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
