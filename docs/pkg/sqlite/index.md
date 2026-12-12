<!-- status: reviewed -->

# ant/sqlite

`ant/sqlite` opens a SQLite database, in a file or in memory, runs SQL, and reads rows as records.
It is a [built-in package](../../guide/packages.md#built-in-packages), part of the `ant` command, so
a program imports it and nothing is fetched.

```ant
import "ant/sqlite@1" { Db }

type Task = { id: int, title: string, done: bool }

let db = try Db.open(":memory:")
defer { db.close() }

try db.exec("
  create table tasks (
    id integer primary key,
    title text not null,
    done integer not null default 0
  )
")
try db.exec("insert into tasks (title) values (?)", ["Write the docs"])
try db.exec("insert into tasks (title, done) values (?, ?)", ["Ship it", true])

for task in try db.query(type(Task), "select * from tasks where done = ?", [false]) {
  println("${task.id} ${task.title}")
}
```

```text
1 Write the docs
```

## Importing the package

A script with no project file pins the version in the `import`, as above: `ant/sqlite@1`.

A project adds the package to its `ant.json` with [`ant add`](../../tools/add.md), and every file of
the project imports it by its name, which is its path:

```sh
ant add ant/sqlite
```

```json [notes/ant.json]
{
  "dependencies": {
    "ant/sqlite": "ant/sqlite@1"
  }
}
```

<!-- test: cmd ant run notes/main.ant -->

```ant [notes/main.ant]
import "ant/sqlite" { Db }

let db = try Db.open(":memory:")
println(try db.get(type(int), "select 40 + 2"))
```

```text
42
```

The version is one number. A release of Ant only adds to version 1: a change that would break a
program is the next version, `ant/sqlite@2`.

The package is SQLite, translated to Go and compiled into `ant`. The wasm build, which runs the
playground and the online editor, does not have it.

## Types

| Type      | Is                                                                               |
| --------- | -------------------------------------------------------------------------------- |
| `Db`      | An open connection to one database                                               |
| `Value`   | What a column holds: `null \| int \| float64 \| string \| Bytes`                 |
| `Param`   | A value a parameter takes: a `Value`, a `bool`, or a time value                  |
| `Params`  | The parameters of a statement: `Array[Param]`, `Map[string, Param]`, or a record |
| `Changes` | What `exec` changed: `{ rows: int, lastId: int }`                                |

## Functions

| Function                         | Does                                                        |
| -------------------------------- | ----------------------------------------------------------- |
| `Db.open(path)`                  | Opens the database in a file, or a new one for `":memory:"` |
| `db.close()`                     | Closes the connection                                       |
| `db.exec(sql, params)`           | Runs statements and returns what they changed               |
| `db.query(type(T), sql, params)` | Runs one statement and returns every row, read at `T`       |
| `db.get(type(T), sql, params)`   | Returns the first row, or `null` when there is none         |
| `db.rows(type(T), sql, params)`  | Returns the rows one at a time, as a loop reads them        |
| `db.transaction(f)`              | Calls `f` in a transaction, committed when `f` returns `Ok` |

[`ant doc ant/sqlite`](../../tools/doc.md) prints every declaration, and
`ant doc ant/sqlite Db.query` one of them with its comment.

## Details

- Every function is declared on `Db`, so an import of `{ Db }` brings all seven.
- A `Db` comes only from `Db.open`. It prints as `Db`, two of them are equal only when they are the
  same connection, and it has no JSON form.
- The message of an `Err` from SQLite is SQLite's own. Its kind is `Error.Exist` for a duplicate key
  and `null` otherwise.
- `query`, `get`, and `rows` take one statement. `exec` takes several, but only one when it has
  parameters.
- A string in `"..."` interpolates, so `${}` writes a value into the SQL. Values go in through
  parameters.
- A connection enforces foreign keys. In its SQL, a double-quoted string is an identifier, never a
  string literal.
- A transaction begins only through `Db.transaction`. A call that leaves one open, such as
  `db.exec("begin")`, rolls it back and returns an `Err`.

## Basic examples

Open a database in memory, make a table, and add a row:

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open(":memory:")
try Db.exec(db, "create table users (id integer primary key, name text not null)")

let added = try Db.exec(db, "insert into users (name) values (?)", ["Ada"])
println(added)
```

```text
Changes{ rows: 1, lastId: 1 }
```

Read the rows as records, and one value with `get`:

```ant
import "ant/sqlite@1" { Db }

type User = { id: int, name: string }

let db = try Db.open(":memory:")
try db.exec("
  create table users (id integer primary key, name text not null);
  insert into users (name) values ('Ada'), ('Linus'), ('Grace')
")

println(try Db.query(db, type(User), "select * from users order by name"))
println(try Db.get(db, type(int), "select count(*) from users"))
println(try Db.get(db, type(User), "select * from users where name = ?", ["Alan"]))
```

```text
[User{ id: 1, name: "Ada" }, User{ id: 3, name: "Grace" }, User{ id: 2, name: "Linus" }]
3
null
```

## Scope

### Opening and closing

`":memory:"` opens a new, empty database that belongs to its connection. It is gone when the
connection closes.

Any other path names a file, relative to the working directory. `Db.open` creates the file when it
is not there:

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open("notes.db")
try db.exec("create table notes (body text not null)")
try db.exec("insert into notes values (?)", ["first"])
try db.close()

println(File.exists("notes.db"))
println(db.close())
println(db.exec("select 1"))
```

```text
true
Ok{ value: void }
Err{ error: Error{ message: "database is closed", kind: null } }
```

Closing a closed `Db` is `Ok`. Every other call on it is an `Err`.

A `Db` that is never closed stays open until the program can no longer reach it or ends. The file is
safe then, as it is after a crash.

### Statements and changes

`exec` runs every statement of its SQL, in order, and stops at the first that fails. What ran before
the failure stays unless a transaction rolls it back: several statements are not a transaction.

The `Changes` it returns count the rows its statements inserted, updated, or deleted. `lastId` is
the rowid of the last row the call inserted, and 0 when it inserted none:

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open(":memory:")
println(try db.exec("
  create table items (id integer primary key, name text not null);
  insert into items (name) values ('a'), ('b'), ('c')
"))
println(try db.exec("update items set name = upper(name) where id > 1"))
println(try db.exec("delete from items where name = 'a'"))
```

```text
Changes{ rows: 3, lastId: 3 }
Changes{ rows: 2, lastId: 0 }
Changes{ rows: 1, lastId: 0 }
```

`exec` discards the rows a statement returns. A statement with `returning` gives them through
`query` or `get`:

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open(":memory:")
try db.exec("create table users (id integer primary key, name text not null)")
let id = try db.get(type(int), "insert into users (name) values (?) returning id", ["Ada"])
println(id)
```

```text
1
```

`get` reads only the first row, but a statement that changes data with `returning` has made every
change by then: `get` on `update users set name = upper(name) returning name` updates every row:

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open(":memory:")
try db.exec("
  create table users (id integer primary key, name text not null);
  insert into users (name) values ('Ada'), ('Linus')
")
println(try db.get(type(string), "update users set name = upper(name) returning name"))
println(try db.query(type(string), "select name from users"))
```

```text
ADA
["ADA", "LINUS"]
```

### Parameters

An array gives the values of `?` in order. `?2` takes the second value:

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open(":memory:")
println(try db.get(type(string), "select ? || ' ' || ?", ["Ada", "Lovelace"]))
println(try db.get(type(string), "select ?2 || ', ' || ?1", ["Ada", "Lovelace"]))
```

```text
Ada Lovelace
Lovelace, Ada
```

A map gives values by name, for `:name`, `@name`, and `$name`. A record does the same with its
fields. Keys and fields the statement does not name are ignored, as `email` is here:

```ant
import "ant/sqlite@1" { Db }

type User = { id: int, name: string, email: string | null }

let db = try Db.open(":memory:")
try db.exec("create table users (id integer primary key, name text not null, email text)")

try db.exec("insert into users (name) values (:name)", Map{ name: "Linus" })
let grace = User{ id: 7, name: "Grace", email: null }
try db.exec("insert into users (id, name) values (:id, :name)", grace)
println(try db.query(type(string), "select name from users where id > @min", Map{ min: 1 }))
```

```text
["Grace"]
```

The array has exactly as many values as the statement has parameters, and a map or a record has a
value for each name. Anything else is an `Err`, and the statement does not run.

A `bool` is written as 0 or 1:

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open(":memory:")
println(try db.get(type(int), "select ? + ?", [true, true]))
```

```text
2
```

A field of a record is written by the value it holds, so it may be another integer type, such as
`int32`. An element of an array is a `Param`, so such a value is converted first, `int(count)`:

```ant
import "ant/sqlite@1" { Db }

type Stock = { sku: string, count: int32 }

let db = try Db.open(":memory:")
try db.exec("create table stock (sku text primary key, count integer not null)")

try db.exec("insert into stock values (:sku, :count)", Stock{ sku: "pen", count: int32(12) })
let count: int32 = 3
try db.exec("insert into stock values (?, ?)", ["ink", int(count)])
println(try db.query(type(Stock), "select * from stock order by sku"))
```

```text
[Stock{ sku: "ink", count: 3 }, Stock{ sku: "pen", count: 12 }]
```

### Lists the program builds

The elements of an array of parameters have the type `Param`. An array literal takes that type where
it is passed, but an `Array[int]` in a variable is not an `Array[Param]`: arrays are invariant. It
is converted where it is passed, with `ids.map({ x })`:

```ant
import "ant/sqlite@1" { Db }

func pair(db: Db, ids: Array[int]): Result[Array[string], Error] {
  db.query(type(string), "select name from users where id in (?, ?)", ids)
  // error: cannot use Array[int] where Params is expected
}
```

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open(":memory:")
try db.exec("
  create table users (id integer primary key, name text not null);
  insert into users (name) values ('Ada'), ('Linus'), ('Grace')
")

let ids = [1, 3]
println(try db.query(type(string), "select name from users where id in (?, ?)", ids.map({ x })))
```

```text
["Ada", "Grace"]
```

A list of any length goes in as one parameter, through JSON:

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open(":memory:")
try db.exec("
  create table users (id integer primary key, name text not null);
  insert into users (name) values ('Ada'), ('Linus'), ('Grace')
")

let ids = [2, 3]
let sql = "select name from users where id in (select value from json_each(?)) order by id"
println(try db.query(type(string), sql, [Json.stringify(ids)]))
```

```text
["Linus", "Grace"]
```

### Rows at a type

The type that `query`, `get`, and `rows` take says how to read a row:

| The type            | A row is read as                                    |
| ------------------- | --------------------------------------------------- |
| a named record type | a record, each field from the column of its name    |
| `Map[string, V]`    | a map of every column by its name, each read at `V` |
| `Array[V]`          | an array of every column in order, each read at `V` |
| any other type      | its one column                                      |

[`Value`](#types) reads any column, so a map or an array of `Value` reads any row:

```ant
import "ant/sqlite@1" { Db, Value }

let db = try Db.open(":memory:")
try db.exec("
  create table users (id integer primary key, name text not null);
  insert into users (name) values ('Ada'), ('Linus')
")

println(try db.query(type(Map[string, Value]), "select id, name from users"))
println(try db.query(type(Array[Value]), "select id, name from users"))
println(try db.query(type(string), "select name from users"))
```

```text
[Map{ "id": 1, "name": "Ada" }, Map{ "id": 2, "name": "Linus" }]
[[1, "Ada"], [2, "Linus"]]
["Ada", "Linus"]
```

A record's field reads the column of its name. When there is none, it reads a column in snake_case:
an underscore before a lower-case letter stands for that letter in upper case, so `created_at` is
read by `createdAt`:

```ant
import "ant/sqlite@1" { Db }

type Post = { id: int, title: string, authorId: int, createdAt: string }

let db = try Db.open(":memory:")
try db.exec("
  create table posts (id integer primary key, title text, author_id integer, created_at text);
  insert into posts (title, author_id, created_at) values ('Hello', 7, '2026-12-01')
")

println(try db.get(type(Post), "select * from posts"))
```

```text
Post{ id: 1, title: "Hello", authorId: 7, createdAt: "2026-12-01" }
```

The rule goes one way, from the column's name to the field's: `user_id` is read by `userId`, never
by `userID`.

A column that no field reads is skipped. Every field needs its column, a field with a default too,
and a NULL does not take the default. `as` gives a column the name its field reads.

### One row at a time

`rows` runs the statement as the loop turns, so the rows are never all in memory. Each element is a
`Result`: a failure is the last element of the sequence.

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open(":memory:")
try db.exec("
  create table words (word text not null);
  insert into words values ('ant'), ('bee'), ('cicada'), ('dragonfly')
")

var letters = 0
for row in db.rows(type(string), "select word from words") {
  let word = try row
  if word.length() > 5 {
    break
  }
  letters += word.length()
}
println(letters)

for row in db.rows(type(string), "select wrod from words") {
  println(row)
}
```

```text
6
Err{ error: Error{ message: "SQL logic error: no such column: wrod", kind: null } }
```

Nothing runs before the loop starts. A loop that ends early, by `break`, `return`, or a panic, ends
the statement. A second loop over the same sequence runs the statement again.

### Forms

Each type reads and writes the SQLite storage classes in its own way:

| Type                          | Reads                                          | Is written as              |
| ----------------------------- | ---------------------------------------------- | -------------------------- |
| `null`                        | NULL                                           | NULL                       |
| `bool`                        | INTEGER 0 and 1                                | INTEGER 0 or 1             |
| `int` and other integer types | an INTEGER in the type's range                 | INTEGER                    |
| `float64`, `float32`          | REAL, and INTEGER                              | REAL                       |
| `string`                      | TEXT                                           | TEXT                       |
| `Bytes`                       | BLOB                                           | BLOB                       |
| a named primitive type        | what its base reads                            | as its base                |
| `Time.Instant`                | TEXT in its own form or SQLite's               | TEXT in SQLite's form, UTC |
| another time type             | TEXT in the type's string form                 | TEXT, that string          |
| a union                       | by the storage class, the member that reads it | as the value it holds      |

Nothing is converted between classes. TEXT `'42'` is not an `int`, and 2 is not a `bool`:

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open(":memory:")
println(db.get(type(int), "select '42' as n"))
println(db.get(type(bool), "select 2 as flag"))
println(try db.get(type(float64), "select 2"))
```

```text
Err{ error: Error{ message: "row 1, column n: want int, got TEXT \"42\"", kind: null } }
Err{ error: Error{ message: "row 1, column flag: want bool, got INTEGER 2", kind: null } }
2.0
```

A float type reads an INTEGER, since SQLite stores `1.0` as 1 in an integer column, and `count` and
`sum` return integers.

A column that may be NULL needs `null` in its type:

```ant
import "ant/sqlite@1" { Db }

type Contact = { name: string, email: string | null }

let db = try Db.open(":memory:")
try db.exec("
  create table contacts (name text not null, email text);
  insert into contacts values ('Ada', 'ada@example.com'), ('Linus', null)
")

println(try db.query(type(Contact), "select * from contacts"))
println(db.query(type(string), "select email from contacts"))
```

```text
[Contact{ name: "Ada", email: "ada@example.com" }, Contact{ name: "Linus", email: null }]
Err{ error: Error{ message: "row 2, column email: want string, got NULL", kind: null } }
```

A union reads a column by its storage class, so `float64 | int` reads an INTEGER as an `int` and a
REAL as a `float64`. `Value` has one member for each class:

```ant
import "ant/sqlite@1" { Db, Value }

let db = try Db.open(":memory:")
let sql = "select 1 union all select 2.5 union all select 'a' union all select null union all select x'00ff'"
println(try db.query(type(Value), sql))
```

```text
[1, 2.5, "a", null, Bytes(00 ff)]
```

### Time values

A [`Time.Instant`](../../lib/Time/types/Instant.md) is written as SQLite writes a time: UTC, with no
offset, and with a second's fraction only as far as its last digit that is not 0. A whole second has
no fraction, as `datetime()` and `current_timestamp` write it, so the two are equal. Text order is
then time order, and SQLite's date functions read it.

Other time values are written as their strings, such as `2026-12-09` for a
[`Time.PlainDate`](../../lib/Time/types/PlainDate.md):

```ant
import "ant/sqlite@1" { Db }

type Event = { at: Time.Instant, note: string }
type Day = { day: Time.PlainDate, events: int }

let db = try Db.open(":memory:")
try db.exec("create table events (at text not null, note text not null)")

let at = try Time.parseInstant("2026-12-09T10:00:00.5Z")
try db.exec("insert into events values (:at, :note)", Map{ at: at, note: "deployed" })
try db.exec("insert into events values (?, ?)", ["2026-12-08 09:30:00", "tagged"])

println(try db.query(type(string), "select at from events"))
println(try db.query(type(Event), "select * from events order by at"))

let days = "select date(at) as day, count(*) as events from events group by day order by day"
println(try db.query(type(Day), days))

let day = Time.plainDate(2026, 12, 8)
println(try db.query(type(string), "select note from events where date(at) = ?", [day]))
```

```text
["2026-12-09 10:00:00.5", "2026-12-08 09:30:00"]
[Event{ at: 2026-12-08T09:30:00Z, note: "tagged" }, Event{ at: 2026-12-09T10:00:00.5Z, note: "deployed" }]
[Day{ day: 2026-12-08, events: 1 }, Day{ day: 2026-12-09, events: 1 }]
["tagged"]
```

An instant reads SQLite's form, with a fraction or without, and its own, `2026-12-09T10:00:00.5Z`.

An instant goes in as itself, in an array, a map, or a record, and is written in SQLite's form. Its
string is not that form.

### Transactions

`transaction` calls a function inside a transaction and returns what the function returned. It
commits when that is an `Ok`, and rolls back when it is an `Err`:

```ant
import "ant/sqlite@1" { Db }

func transfer(db: Db, from: int, to: int, amount: int): Result[void, Error] {
  db.transaction({
    try db.exec("update accounts set balance = balance - ? where id = ?", [amount, from])
    try db.exec("update accounts set balance = balance + ? where id = ?", [amount, to])
    let left = try db.get(type(int), "select balance from accounts where id = ?", [from])
    if left == null || left < 0 {
      return Result.fail("insufficient funds")
    }
    Result.ok(void)
  })
}

let db = try Db.open(":memory:")
try db.exec("
  create table accounts (id integer primary key, balance integer not null);
  insert into accounts (balance) values (100), (50)
")

println(transfer(db, 1, 2, 30))
println(transfer(db, 1, 2, 500))
println(try db.query(type(int), "select balance from accounts order by id"))
```

```text
Ok{ value: void }
Err{ error: Error{ message: "insufficient funds", kind: null } }
[70, 80]
```

The function uses the same `db`. Its statements run inside the transaction.

A transaction takes the write lock of the database as it begins, waiting for it up to `busyTimeout`.
So a transaction that reads and then writes does not fail at the write with `database is locked`. On
a connection opened with `readOnly: true`, it begins without the write lock.

When the function panics, `transaction` rolls back and the panic goes on:

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open(":memory:")
try db.exec("create table hits (n integer not null); insert into hits values (1)")

let caught = Panic.catch({
  let r: Result[void, Error] = db.transaction({
    try db.exec("update hits set n = 0")
    panic("out of order")
  })
  r
})
println(caught.isOk())
println(try db.get(type(int), "select n from hits"))
```

```text
false
1
```

A value leaves the transaction in the function's `Ok`:

```ant
import "ant/sqlite@1" { Db }

func add(db: Db, owner: string): Result[int, Error] {
  db.transaction({
    let done = try db.exec("insert into accounts (owner) values (?)", [owner])
    try db.exec("insert into log (line) values (?)", ["opened ${done.lastId}"])
    Result.ok(done.lastId)
  })
}

let db = try Db.open(":memory:")
try db.exec("
  create table accounts (id integer primary key, owner text not null);
  create table log (line text not null)
")
println(try add(db, "Ada"))
println(try add(db, "Linus"))
```

```text
1
2
```

### Nested transactions

A transaction inside the function of another, on the same `Db`, is a savepoint. Its `Err` undoes
only what it did, and the outer transaction decides the rest:

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open(":memory:")
try db.exec("create table names (name text not null)")

let outer = db.transaction({
  try db.exec("insert into names values ('Grace')")
  let inner: Result[void, Error] = db.transaction({
    try db.exec("insert into names values ('Alan')")
    Result.fail("not Alan")
  })
  println(inner)
  Result.ok(void)
})
println(outer)
println(try db.query(type(string), "select name from names"))
```

```text
Err{ error: Error{ message: "not Alan", kind: null } }
Ok{ value: void }
["Grace"]
```

### Goroutines

One goroutine uses a `Db` at a time. A call from another goroutine waits until the call, the
transaction, or the `rows` loop that holds it ends.

So a transaction is whole: no statement of another goroutine runs between its statements. Each of
these hundred goroutines reads and then writes, and none of the increments is lost:

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open(":memory:")
try db.exec("create table hits (n integer not null); insert into hits values (0)")

let done = Parallel.map(Array.range(0, 100), func(i: int, ctx: Context): Result[void, Error] {
  db.transaction({
    let n = try db.get(type(int), "select n from hits") ?? 0
    try db.exec("update hits set n = ?", [n + 1])
    Result.ok(void)
  })
}, limit: 8) ?? []
for result in done {
  try result
}

println(try db.get(type(int), "select n from hits"))
```

```text
100
```

One shared `Db` suits short statements from many goroutines. For long reads side by side, give each
reader a connection of its own, on a database in WAL mode:

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open("hits.db")
defer { db.close() }
try db.exec("pragma journal_mode = wal")
try db.exec("
  create table hits (path text primary key, n integer not null);
  insert into hits values ('/', 120), ('/docs', 45), ('/news', 7)
")

let paths = ["/", "/docs", "/news", "/missing"]
let counts = Parallel.map(paths, func(path: string, ctx: Context): Result[int | null, Error] {
  let own = try Db.open("hits.db", readOnly: true)
  defer { own.close() }
  own.get(type(int), "select n from hits where path = ?", [path], ctx: ctx)
}, limit: 2)
println(counts)
```

```text
[Ok{ value: 120 }, Ok{ value: 45 }, Ok{ value: 7 }, Ok{ value: null }]
```

A file keeps its journal mode, so `pragma journal_mode = wal` runs once for the file.

## Named arguments

`readOnly` opens a file for reading only. `create: false` opens a file only when it is there. Either
way, a missing file is an `Err` with the kind `Error.NotExist`, as with `File`:

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open("books.db")
try db.exec("create table books (title text not null); insert into books values ('Dune')")
try db.close()

let reader = try Db.open("books.db", readOnly: true)
defer { reader.close() }
println(try reader.query(type(string), "select title from books"))
println(reader.exec("insert into books values ('Emma')"))

println(Db.open("missing.db", create: false))
```

```text
["Dune"]
Err{ error: Error{ message: "attempt to write a readonly database", kind: null } }
Err{ error: Error{ message: "open missing.db: no such file or directory", kind: Error.NotExist{} } }
```

`busyTimeout` is how long a call waits for a lock that another connection holds, in this program or
another, 5 seconds by default. Then the call is an `Err`:

```ant
import "ant/sqlite@1" { Db }

let a = try Db.open("shared.db")
defer { a.close() }
try a.exec("create table log (line text not null)")
let b = try Db.open("shared.db", busyTimeout: 100ms)
defer { b.close() }

try a.transaction({
  try a.exec("insert into log values ('from a')")
  println(b.exec("insert into log values ('from b')"))
  Result.ok(void)
})
println(try b.exec("insert into log values ('from b')"))
```

```text
Err{ error: Error{ message: "database is locked", kind: null } }
Changes{ rows: 1, lastId: 2 }
```

`ctx` ends a call when the [context](../../lib/Context/index.md) is done, whether the call is
waiting or running. The `Err` holds the context's reason:

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open(":memory:")
let forever = "
  with recursive n(i) as (select 1 union all select i + 1 from n)
  select count(*) from n
"
println(db.get(type(int), forever, ctx: Context.new(timeout: 50ms)))
```

```text
Err{ error: Error{ message: "timeout", kind: null } }
```

Without `ctx`, the run's context holds, so an interrupt ends a long query.

The `ctx` of `transaction` covers the wait to begin, every call inside the function, and the commit.
A call inside with a `ctx` of its own ends when either context ends:

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open(":memory:")
let result = db.transaction({
  let n = try db.get(type(int), "
    with recursive n(i) as (select 1 union all select i + 1 from n)
    select count(*) from n
  ")
  println(n)
  Result.ok(void)
}, ctx: Context.new(timeout: 50ms))
println(result)
```

```text
Err{ error: Error{ message: "timeout", kind: null } }
```

## Applications

### Migrating a schema

Number the steps of a schema, and keep the number of the last step a database ran in its
`user_version`. A value cannot be a parameter of a `pragma`, so `${}` writes it, and it is an `int`
the program computes:

```ant
import "ant/sqlite@1" { Db }

let steps = [
  "create table notes (id integer primary key, body text not null)",
  "alter table notes add column pinned integer not null default 0",
]

func migrate(db: Db): Result[int, Error] {
  let version = try db.get(type(int), "pragma user_version") ?? 0
  for i in Array.range(version, steps.length()) {
    try db.transaction({
      try db.exec(steps[i])
      try db.exec("pragma user_version = ${i + 1}")
      Result.ok(void)
    })
  }
  Result.ok(steps.length() - version)
}

let db = try Db.open("app.db")
defer { db.close() }
println(try migrate(db))
println(try migrate(db))
println(try db.query(type(string), "select name from pragma_table_info('notes')"))
```

```text
2
0
["id", "body", "pinned"]
```

Each step runs in a transaction, so a step that fails leaves the database at the step before it.

### Saving a record

A record whose fields match the columns is its own parameters:

```ant
import "ant/sqlite@1" { Db }

type Note = { id: int, body: string, pinned: bool }

func save(db: Db, note: Note): Result[void, Error] {
  try db.exec("
    insert into notes (id, body, pinned) values (:id, :body, :pinned)
    on conflict (id) do update set body = excluded.body, pinned = excluded.pinned
  ", note)
  Result.ok(void)
}

let db = try Db.open(":memory:")
try db.exec("create table notes (id integer primary key, body text not null, pinned integer not null)")

try save(db, Note{ id: 1, body: "milk", pinned: false })
try save(db, Note{ id: 1, body: "milk and eggs", pinned: true })
println(try db.query(type(Note), "select * from notes"))
```

```text
[Note{ id: 1, body: "milk and eggs", pinned: true }]
```

## Possible issues

### A value written into the SQL

`"..."` interpolates, so `${}` makes a value part of the SQL. A quote in it breaks the statement,
and a value from a user can change what the statement does. Pass values as parameters:

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open(":memory:")
try db.exec("create table people (name text not null)")

let name = "O'Brien"
println(db.exec("insert into people values ('${name}')"))
println(db.exec("insert into people values (?)", [name]))
```

```text
Err{ error: Error{ message: "SQL logic error: near \"Brien\": syntax error", kind: null } }
Ok{ value: Changes{ rows: 1, lastId: 1 } }
```

Names of tables and values of a `pragma` cannot be parameters, so they go in with `${}`.

### A missing column or value

Every field of a record needs its column, and every parameter its value. A misspelled name is an
`Err`:

```ant
import "ant/sqlite@1" { Db }

type User = { id: int, name: string }

let db = try Db.open(":memory:")
try db.exec("create table users (id integer primary key, name text not null)")

println(db.query(type(User), "select id from users"))
println(db.exec("insert into users (name) values (:name)", Map{ nmae: "Ada" }))
println(db.exec("insert into users (name) values (?)"))
println(db.get(type(int), "select * from users"))
```

```text
Err{ error: Error{ message: "no column for the field name of User", kind: null } }
Err{ error: Error{ message: "no value for the parameter :name", kind: null } }
Err{ error: Error{ message: "the statement has 1 parameter, and the array has 0", kind: null } }
Err{ error: Error{ message: "want one column for int, got 2", kind: null } }
```

A type other than a record, a map, or an array reads exactly one column, so `select *` at `int` is
an `Err` when the table has more.

### No row or a NULL

`get` returns `null` when there is no row. At a type that has `null`, a NULL in the first row is
`null` too, and the two cannot be told apart:

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open(":memory:")
try db.exec("
  create table users (id integer primary key, name text not null, email text);
  insert into users (name) values ('Ada'), ('Linus')
")

println(try db.get(type(string | null), "select email from users where id = ?", [1]))
println(try db.get(type(string | null), "select email from users where id = ?", [9]))
println(try db.query(type(string | null), "select email from users where id = ?", [9]))
```

```text
null
null
[]
```

When the two cases differ, use `query` and check the length of the array.

### Columns of one name

A join with `select *` can give two columns of one name. A record that reads one of them, and a map,
get an `Err`. Name the columns to read, with `as` where two clash:

```ant
import "ant/sqlite@1" { Db }

type User = { id: int, name: string }

let db = try Db.open(":memory:")
try db.exec("
  create table users (id integer primary key, name text not null);
  create table posts (id integer primary key, user_id integer not null);
  insert into users (name) values ('Ada');
  insert into posts (user_id) values (1)
")

println(db.query(type(User), "select * from users u join posts p on p.user_id = u.id"))
println(db.query(type(User), "select u.id, u.name from users u join posts p on p.user_id = u.id"))
```

```text
Err{ error: Error{ message: "two columns are named id", kind: null } }
Ok{ value: [User{ id: 1, name: "Ada" }] }
```

### A type with no SQLite form

A type has a SQLite form or none. An array, a map, or a record inside a row has none, and a call
with such a type panics:

```ant
import "ant/sqlite@1" { Db }

type Post = { id: int, tags: Array[string] }

let db = try Db.open(":memory:")
let posts = db.query(type(Post), "select 1 as id, '[]' as tags")
// panic: Db.query: Post.tags: Array[string] has no SQLite form
println(posts)
```

A union with a record member has no SQLite form either, since a record reads a whole row.
`type(User | null)` panics, and `get` already returns `User | null`.

### An instant's string as a parameter

An instant's string is not the form it is stored in. A space sorts before `T`, so a comparison with
`"${since}"` is wrong:

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open(":memory:")
try db.exec("create table events (at text not null)")
try db.exec("insert into events values ('2026-12-09 10:00:00')")

let since = try Time.parseInstant("2026-12-09T00:00:00Z")
println(try db.query(type(string), "select at from events where at >= ?", ["${since}"]))
println(try db.query(type(string), "select at from events where at >= ?", [since]))
```

```text
[]
["2026-12-09 10:00:00"]
```

Pass the instant itself, `[since]`, which writes it as stored.

### A function that only fails

A function that returns an `Ok` on no path fixes no value type, so the call is a compile error:

```ant
import "ant/sqlite@1" { Db }

func refuse(db: Db) {
  let r = db.transaction({ Result.fail("not now") })
  // error: cannot infer the type parameter T of Db.transaction; annotate the result
}
```

Annotate the result, as `inner` is in [Nested transactions](#nested-transactions).

### A transaction begun by hand

A call that leaves a transaction open would let another goroutine's statements run inside it. The
call rolls it back and is an `Err`, and so is a function that ends its own transaction:

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open(":memory:")
println(db.exec("begin"))
println(db.transaction({
  try db.exec("commit")
  Result.ok(void)
}))
```

```text
Err{ error: Error{ message: "a transaction begun by hand is rolled back: begin one with Db.transaction", kind: null } }
Err{ error: Error{ message: "the transaction ended inside its function", kind: null } }
```

### Waiting while holding a `Db`

A goroutine that holds a `Db`, inside a transaction or a `rows` loop, and waits for another
goroutine that needs the same `Db`, waits until a context ends one of them. Nothing detects it, as
with a [`Mutex`](../../lib/Mutex/index.md). `Parallel.map` on the same `Db` inside a `rows` loop or
a transaction hangs.

### Errors from SQLite

An error of SQLite is an `Err` with SQLite's message, such as
`constraint failed: UNIQUE constraint failed: users.id`. The messages are SQLite's, and change with
it, so a program tests the kind instead. A duplicate key, a broken `UNIQUE` or `PRIMARY KEY`
constraint, is [`Error.Exist`](../../lib/Error/types/Exist.md), as a file that is there already is.
Every other error of SQLite, a broken `NOT NULL`, `CHECK`, or foreign key constraint among them, has
the kind `null`.

```ant
import "ant/sqlite@1" { Db }

let db = try Db.open(":memory:")
try db.exec("create table users (id integer primary key)")
try db.exec("insert into users values (1)")
println(db.exec("insert into users values (1)"))
println(db.exec("select * from user"))
```

```text
Err{ error: Error{ message: "constraint failed: UNIQUE constraint failed: users.id", kind: Error.Exist{} } }
Err{ error: Error{ message: "SQL logic error: no such table: user", kind: null } }
```

Answer a taken email in the program's own words, and pass every other failure on:

```ant
import "ant/sqlite@1" { Db }

func signUp(db: Db, email: string): Result[int, Error] {
  let added = db.exec("insert into users (email) values (?)", [email])
  if added is Err && added.error.kind is Error.Exist {
    return Result.fail("${email} is taken")
  }
  Result.ok((try added).lastId)
}

let db = try Db.open(":memory:")
try db.exec("create table users (id integer primary key, email text not null unique)")
println(signUp(db, "ada@example.com"))
println(signUp(db, "ada@example.com"))
```

```text
Ok{ value: 1 }
Err{ error: Error{ message: "ada@example.com is taken", kind: null } }
```

## See also

[Packages](../../guide/packages.md), [Concurrency](../../guide/concurrency.md),
[`Result`](../../lib/Result/index.md), [`Context`](../../lib/Context/index.md),
[`Parallel.map`](../../lib/Parallel/map.md), [`Time.Instant`](../../lib/Time/types/Instant.md),
[`Json.decode`](../../lib/Json/decode.md), [`ant add`](../../tools/add.md),
[`ant doc`](../../tools/doc.md), [Keep data in SQLite](../../howto/data/sqlite.md)
