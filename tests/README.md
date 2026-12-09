# The test corpus

Every program here is derived from a sentence of the specification, and says which one. The Go tests
in this directory run the programs and keep the corpus traceable;
`go test ./tests -v -run TestSpecCoverage` prints the matrix of headings against the number of
programs naming each.

## Kinds of program

| Directory      | What the harness proves                                                                                                        |
| -------------- | ------------------------------------------------------------------------------------------------------------------------------ |
| `run/`         | the program's output, exit status and standard error match its trailer, and `ant check` reports nothing                        |
| `unchecked/`   | the program runs as its trailer says, and `ant check` rejects it: these are the kind panics the checker rules out              |
| `check/`       | `ant check` reports exactly the errors the inline markers name, and nothing else                                               |
| `stdlib/`      | each line's library call returns the value or raises the panic its `// =>` comment names; see `stdlib/README.md`               |
| `test/`        | each test file's `ant test` report and exit status match its trailer (`cmd/ant/test_test.go`), and `ant check` reports nothing |
| `packages/`    | each program that imports a package runs as its trailer says, against a store filled in advance; see Packages below            |
| `../examples/` | real programs with no trailer; `examples_test.go` runs each as a user would, and talks to the servers                          |

Files under a directory named `lib` are modules the programs import, not tests. An example program,
and a module under `lib`, says what it does in `//!` lines, its module doc (section 2 of the
specification), so `ant doc` prints it.

## Tags

A program starts with a tag line naming the headings of the specification it proves:

```
// spec: 4 Unions; 4 Tagged unions
// spec: 10
// spec: stdlib Json
```

A tag is a chapter number followed by a subsection heading copied from the spec (backticks removed),
a chapter number alone for the chapter's own text, `stdlib` and a namespace of `stdlib.md`, `fmt`
and a subsection of `fmt.md`, such as `fmt 4.4 Lists`, which the formatter's golden files in
`internal/format/testdata` carry, or `packages` and one of the sections 1 to 5 and 12 of
`packages.md`, such as `packages 4 Scripts`. Several tags are separated by `;`. A program that
triggers a runtime panic also carries a `// panics:` line naming a row of the chapter 12 table by
its key (see `panicRows` in `spec_test.go`) or a function of chapter 11 whose comment says it panics
on a value:

```
// panics: index-range
// panics: Array.slice; library-value
```

`TestSpecCoverage`, `TestLibraryCoverage` and `TestPanicCoverage` fail when a tag names nothing in
the spec, when a heading, library name or panic has no program, or when a pending list in
`spec_test.go` still names something that is now covered.

## Trailers

A program under `run/` or `unchecked/` ends with a trailer that starts with a line reading
`// expect`:

```
// expect
// out: one expected line of standard output, in order; "// out:" alone is an empty line
// exit: 1          the exit status as the ant command reports it; default 0
// err: text        standard error must contain this text; may repeat
// args: a b c      command-line arguments; $TMP becomes a fresh temporary directory and $HTTP
//                  the URL of a test server (see echoServer in conformance_test.go)
// stdin: line      one line of standard input, in order, for Os.stdin(); may repeat
// os: linux        runs only where runtime.GOOS is this, skipped elsewhere; CI runs Linux
```

A program under `check/` marks each expected error on its line:

```
var n: int = "x"      // ERR: string is not int
f(1, 2)               // ERR: first text ;; second text
```

The marker text must be contained in the message. A text that starts with `@<column> `, as in
`// ERR: @3 cannot use`, also names the column the error is reported at, and one that ends in `$`
must end the message. A line `// error: <line>: <text>` at the top names an error on another line,
for errors the checker reports on a declaration rather than a use.

## Packages

`packages/lib` is the content of a store of packages: each directory there named `path@version`
holds the files of that version. Every other directory under `packages/` is a project, with an
`ant.json`, or a directory of scripts, with none. `cmd/ant/packages_corpus_test.go` enters the
versions into a store in a temporary directory, copies the other directories beside it, and runs
each program there with no `git` on the `PATH`: a test file with `ant test`, any other with
`ant run`.

- A project with dependencies and no `ant.lock` gets its lock from `ant lock`, which the store alone
  is enough for. A lock that is committed is used as it is, as the one that is out of date in
  `packages/stale`.
- A trailer has `// out:`, `// exit:` and `// err:` lines, as under `run/`, and may have
  `// check: text` lines.
- A program passes `ant check` unless its trailer has a `check` line, whose text the report must
  contain. A program that does not load, with exit status 2, fails `ant check` with the texts of its
  `err` lines.
- A file without a trailer is a module of its directory, and lies under a `lib` directory.
- The programs under `packages/builtin`, and those among the scripts whose names begin with
  `builtin`, import `ant/image`, the built-in package that the `ant` command has (`packages.md`
  section 12). What the package itself does is tested in Go, in `builtin/image`.

The lock, the four commands, fetching and the store are tested in Go, in `internal/pkg` and
`cmd/ant`, against git repositories the tests make.

The examples of the documentation run against a store with the same content (`docs/README.md`,
Packages). The packages under `packages/lib/example.com` are the ones its pages import, and the
programs here use those under `packages/lib/example.org`.

## Where to add a test

- A rule the checker enforces: `check/`, in the file for its chapter.
- What an import of a package does: `packages/`, in the project or among the scripts.
- A library function's result for given arguments, or its panic: a line in `stdlib/`.
- A behavior with observable output: `run/`.
- A kind panic the checker rejects: `unchecked/`, one program per panic.
- A panic that a checked program can reach: `run/`, with `// exit: 1` and an `// err:` line.
- An example: the program under `../examples/`, written to be run by hand, with its tests in
  `examples_test.go`.
- A result shown in a doc comment of the prelude: the example itself; `prelude_examples_test.go`
  runs every example that has a `// value` as a library table and type-checks the rest, as the
  header of `internal/prelude/prelude.d.ant` says.
- A bug found by an example or a fuzzer: the smallest program under `run/` or `check/` that shows
  it, added before the fix.
