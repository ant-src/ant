<!-- status: reviewed -->

# Keep data in SQLite

Keep what a script must remember between runs, such as a task list, in a SQLite database file. The
built-in package [`ant/sqlite`](../../pkg/sqlite/index.md) opens the file, runs SQL, and reads rows
as records of your own types.

This script is a small task list. `add` stores a task, `done` marks tasks as done, and every run
prints the list:

<!-- test: cmd ant run todo.ant add Water the plants -->

```ant [todo.ant]
import "ant/sqlite@1" { Db }

type Task = { id: int, title: string, done: bool }

func markDone(db: Db, ids: Array[int]): Result[void, Error] {
  db.transaction({
    for id in ids {
      let changed = try db.exec("update tasks set done = 1 where id = ?", [id])
      if changed.rows == 0 {
        return Result.fail("no task ${id}")
      }
    }
    Result.ok(void)
  })
}

let db = try Db.open("tasks.db")
defer { db.close() }

try db.exec("
  create table if not exists tasks (
    id integer primary key,
    title text not null,
    done integer not null default 0
  )
")

let args = Os.args()
let command = if args.isEmpty() { "list" } else { args.removeAt(0) }
if command == "add" {
  try db.exec("insert into tasks (title) values (?)", [String.join(args, " ")])
} else if command == "done" {
  let ids: Array[int] = []
  for arg in args {
    ids.push(arg.toInt() ?? return Result.fail("not a task number: ${arg}"))
  }
  try markDone(db, ids)
} else if command != "list" {
  return Result.fail("usage: todo [list | add <title> | done <id>...]")
}

for task in try db.query(type(Task), "select * from tasks order by id") {
  let mark = if task.done { "x" } else { " " }
  println("[${mark}] ${task.id} ${task.title}")
}
```

```text
[ ] 1 Water the plants
```

The tasks stay in `tasks.db` from one run to the next. `done 1 3` finds no task 3, so it marks
nothing, not even task 1:

```sh
$ ant run todo.ant add Pay the rent
[ ] 1 Water the plants
[ ] 2 Pay the rent
$ ant run todo.ant done 1 3
no task 3
$ ant run todo.ant done 1
[x] 1 Water the plants
[ ] 2 Pay the rent
```

1. Import `Db` from `ant/sqlite@1`. A script pins the version in the import. A project adds the
   package with `ant add ant/sqlite` and imports `"ant/sqlite"`, as
   [Built-in packages](../../guide/packages.md#built-in-packages) shows.
2. Open the file with `Db.open`. It creates the file when there is none. Close the connection in a
   [defer](../../language/keywords/defer.md) right after opening it.
3. Create the table with `create table if not exists`, so the first run creates it and later runs
   leave it as it is.
4. Insert with a parameter: a `?` in the SQL, and its value in the array after it. Here the title is
   the arguments from [Os.args](../../lib/Os/args.md), after
   [Array.removeAt](../../lib/Array/removeAt.md) takes the command, joined with
   [String.join](../../lib/String/join.md).
5. Read the rows with `db.query(type(Task), ...)`. Each row becomes a `Task`, each field read from
   the column of its name. The column `done` holds 0 or 1, and a `bool` field reads it.
6. Change several rows in `db.transaction`. A function that returns `Err` rolls back every change it
   made, so `markDone` marks all the tasks or none. [Result.fail](../../lib/Result/fail.md) makes
   that `Err`, and [String.toInt](../../lib/String/toInt.md) reads each number.

## Pass values as parameters

The examples below use the `db` and the `tasks` table of the program above, after the runs shown.

<!-- test: before
import "ant/sqlite@1" { Db }
let db = try Db.open(":memory:")
defer { db.close() }
try db.exec("create table tasks (id integer primary key, title text not null, done integer not null default 0)")
try db.exec("insert into tasks (title, done) values ('Water the plants', 1), ('Pay the rent', 0)")
-->

```ant
let title = "Return Mom's book"
let wrong = db.exec("insert into tasks (title) values ('${title}')")
if wrong is Err {
  println(wrong.error.message)
}

try db.exec("insert into tasks (title) values (?)", [title])

type NewTask = { title: string, done: bool }
let task = NewTask{ title: "Renew the passport", done: true }
try db.exec("insert into tasks (title, done) values (:title, :done)", task)

println(try db.query(type(string), "select title from tasks order by id"))
```

```text
SQL logic error: near "s": syntax error
["Water the plants", "Pay the rent", "Return Mom's book", "Renew the passport"]
```

A value written into the SQL with `${}` becomes SQL. The quote in the title ends the string early,
and a title written for it could run SQL of its own.

Pass every value as a parameter instead. A `?` takes the next value of an array, and `:title` takes
the field `title` of a record or the key `title` of a map. An array or a map holds `int`s,
`float64`s, strings, `Bytes`, `bool`s, `null`, and time values. Convert another number type where
you pass it, as `[int(n)]`. A record's fields may hold any integer type. Pass an instant as itself,
as `[since]`. Its string, `"${since}"`, is not the form SQLite stores, and compares wrongly with
stored times. The reference lists the rules under
[Parameters](../../pkg/sqlite/index.md#parameters).

The name of a table cannot be a parameter. When the program chooses a table, write its name with
`${}`, and take it from names the program holds, never from input.

An array the program holds, such as `args`, is not an array of parameters:
`cannot use Array[string] where Params is expected`. Convert it where you pass it, as
`args.map({ x })`. To match a list with `in`, pass it as one JSON parameter:
`where id in (select value from json_each(?))` with `[Json.stringify(ids)]`.
[Lists the program builds](../../pkg/sqlite/index.md#lists-the-program-builds) in the reference
shows both.

## Read rows at your type

<!-- test: before
import "ant/sqlite@1" { Db }
let db = try Db.open(":memory:")
defer { db.close() }
try db.exec("create table tasks (id integer primary key, title text not null, done integer not null default 0)")
try db.exec("insert into tasks (title, done) values ('Water the plants', 1), ('Pay the rent', 0)")
-->

```ant
type Counts = { total: int, openTasks: int }

let counts = try db.get(type(Counts), "
  select count(*) as total, count(*) filter (where done = 0) as open_tasks from tasks
")
println(counts)
println(try db.get(type(string), "select title from tasks where id = ?", [2]))
println(try db.get(type(string), "select title from tasks where id = ?", [99]))
```

```text
Counts{ total: 2, openTasks: 1 }
Pay the rent
null
```

- `db.get` reads the first row, and gives `null` when there is none.
- A field such as `openTasks` reads the column of its name, or else the column `open_tasks`. Name a
  computed column with `as`.
- Every field needs its column, even a field with a default such as `done: bool = false`. A column
  that may hold NULL needs `null` in the field's type, as `note: string | null`.
- A type that is not a record, a map, or an array, such as `string`, reads a row of one column.

[Rows at a type](../../pkg/sqlite/index.md#rows-at-a-type) in the reference has the rest.

## Change several rows together

<!-- test: before
import "ant/sqlite@1" { Db }
let db = try Db.open(":memory:")
defer { db.close() }
try db.exec("create table tasks (id integer primary key, title text not null, done integer not null default 0)")
try db.exec("insert into tasks (title, done) values ('Water the plants', 1), ('Pay the rent', 0)")
-->

```ant
func addAll(db: Db, titles: Array[string]): Result[Array[int], Error] {
  let ids: Array[int] = []
  try db.transaction({
    for title in titles {
      if title.trim().isEmpty() {
        return Result.fail("a task needs a title")
      }
      let added = try db.exec("insert into tasks (title) values (?)", [title])
      ids.push(added.lastId)
    }
    Result.ok(void)
  })
  Result.ok(ids)
}

println(try addAll(db, ["Buy milk", "Fix the bike"]))
println(addAll(db, ["Book a table", " "]))
println(try db.get(type(int), "select count(*) from tasks"))
```

```text
[3, 4]
Err{ error: Error{ message: "a task needs a title", kind: null } }
4
```

`db.transaction` commits when its function returns `Ok`. When the function returns `Err` or panics,
it rolls back, so the second call adds no task, not even `Book a table`.

- Run every statement inside the function on the same `db`.
- The function returns `Result[void, Error]`, so a value leaves it through a variable, here `ids`.
- `db.exec` returns what it changed: `rows`, the number of rows, and `lastId`, the id of the last
  row it inserted.

## Remember which files you processed

A script that handles new files in a directory keeps the paths it has handled in a table, and skips
them on the next run. Here a second call of `processNew` stands in for that next run:

<!-- test: file inbox/a.txt
one
-->
<!-- test: file inbox/b.txt
two
-->

```ant
import "ant/sqlite@1" { Db }

func process(path: string): Result[void, Error] {
  let text = try File.read(path)
  println("${path}: ${text.trim()}")
  Result.ok(void)
}

func processNew(db: Db): Result[void, Error] {
  for path in try File.glob("inbox/*.txt") {
    try db.transaction({
      let seen = try db.exec("insert or ignore into seen (path) values (?)", [path])
      if seen.rows == 0 {
        return Result.ok(void)
      }
      process(path)
    })
  }
  Result.ok(void)
}

let db = try Db.open("seen.db")
defer { db.close() }
try db.exec("create table if not exists seen (path text primary key)")

try processNew(db)
try File.write("inbox/c.txt", "three\n")
try processNew(db)
```

```text
inbox/a.txt: one
inbox/b.txt: two
inbox/c.txt: three
```

1. Make the path the primary key, so the table holds each path once.
2. Insert the path with `insert or ignore`. When the path is already there, nothing is inserted, and
   `rows` is 0: skip the file.
3. Process the file in the same transaction. When processing returns `Err`, the insert is rolled
   back, and the next run tries the file again.

[File.glob](../../lib/File/glob.md) lists the files, and [File.read](../../lib/File/read.md) reads
each one.

## Things to know

- A duplicate key, an insert or update that repeats a primary key or a `unique` value, is an `Err`
  with the kind [Error.Exist](../../lib/Error/types/Exist.md). Every other error of SQLite has the
  kind `null`. Test the kind, not the message: the messages are SQLite's and change with it.
- A program that ends without closing its `Db` leaves the file safe, as a crash does.
- When another connection holds a lock on the file, in this program or another, a call waits up to
  five seconds, the default of `busyTimeout`. Then it returns an `Err` with `database is locked`.
  Wait longer with `Db.open("tasks.db", busyTimeout: 30s)`.
- Goroutines can share one `Db`. A call waits while another goroutine's call, transaction, or `rows`
  loop holds it, so the statements of a transaction never mix with others.
- For long reads side by side, give each reader a connection of its own,
  `Db.open("tasks.db", readOnly: true)`, and switch the file to WAL mode once with
  `pragma journal_mode = wal`. The file keeps the mode.
- To test code without a file, open `":memory:"`: a new database that is gone when its connection
  closes.
- The WebAssembly build of `ant`, which runs the playground on this site, does not have the package.

## See also

[ant/sqlite](../../pkg/sqlite/index.md) ·
[Built-in packages](../../guide/packages.md#built-in-packages) · [Os.args](../../lib/Os/args.md) ·
[Array.removeAt](../../lib/Array/removeAt.md) · [String.join](../../lib/String/join.md) ·
[String.toInt](../../lib/String/toInt.md) · [Result.fail](../../lib/Result/fail.md) ·
[File.glob](../../lib/File/glob.md) · [File.read](../../lib/File/read.md) ·
[Replace a file without a partial write](../files/replace-safely.md)
