<!-- status: reviewed -->
<!-- generated from internal/prelude/prelude.d.ant; ANT_DOCS_UPDATE=1 go test ./tests -run TestDocsReference rewrites it -->

# Json

Json converts between JSON text and values. [`Json.decode`](decode.md) reads text into a type the
program names and [`Json.encode`](encode.md) writes a value so that Json.decode reads it back;
[`Json.parse`](parse.md) reads any JSON into a [`Json.Value`](types/Value.md) tree, and
[`Json.stringify`](stringify.md) writes a value with no type named.

<!-- end generated -->

## Details

- [Json.decode](decode.md) reads text into a type you name: records with their defaults, arrays,
  maps, sets, named primitives, time values, and unions. Text that does not fit is an `Err` with the
  path, the line, and the column.
- [Json.encode](encode.md) writes a value as its type describes it, so that `Json.decode` reads it
  back. A record in a union of two or more records is written under its name.
- [Json.parse](parse.md) reads any JSON into a [Json.Value](types/Value.md), a union of `null`,
  `bool`, `float64`, `string`, arrays, and maps, for a document whose shape you do not name. Every
  number is a `float64` there.
- [Json.stringify](stringify.md) writes any value with no type named: a record becomes an object
  without its tag, a set an array, a time value its string, and a named primitive its payload.
- Malformed text is an `Err`, not a panic. A value with no JSON form panics: `NaN`, an infinity,
  `Bytes`, `Html`, a function, a reference such as a `Mutex`, a value that contains itself. So does
  a type with no JSON form, given to `Json.decode` or `Json.encode`.

## Basic examples

Read JSON text into a record with `Json.decode`, and write it back with `Json.encode`:

```ant
type User = { name: string, age: int, admin: bool = false }

let ann = Json.decode(`{"name": "Ann", "age": 31}`, type(User)).unwrap()
ann                          // User{ name: "Ann", age: 31, admin: false }
Json.encode(type(User), ann) // "{\"name\":\"Ann\",\"age\":31,\"admin\":false}"
```

Parse JSON text of any shape with `Json.parse`:

```ant
Json.parse(`{"name": "Ann", "tags": ["admin"]}`) // Ok{ value: Map{ "name": "Ann", "tags": ["admin"] } }
Json.parse("[1, 2,]")                            // Err{ error: Error{ message: "expected a value, found ']' at line 1, column 7", kind: null } }
```

Write any value as JSON text with `Json.stringify`:

```ant
type User = { name: string, age: int }
Json.stringify(User{ name: "Ann", age: 31 }) // "{\"name\":\"Ann\",\"age\":31}"
Json.stringify(Map{ "ids": [1, 2] })         // "{\"ids\":[1,2]}"
```

Pass `indent` to spread the text over lines:

```ant
type User = { name: string, tags: Array[string] }
println(Json.stringify(User{ name: "Ann", tags: ["admin"] }, indent: "  "))
```

```text
{
  "name": "Ann",
  "tags": [
    "admin"
  ]
}
```

## Scope

Each kind of JSON text parses to its own member of `Json.Value`:

```ant
Json.parse(`[null, true, 2, "s", [], {}]`) // Ok{ value: [null, true, 2.0, "s", [], Map{}] }
```

Typed values write as the JSON they hold. `Json.parse` reads them back as plain `Json.Value`, and
`Json.decode` at the type reads them back as they were:

```ant
type Sku = string
type Item = { sku: Sku, tags: Set[string], qty: int, note: string | null }
let item = Item{ sku: Sku("a-1"), tags: Set.of(["new"]), qty: 2, note: null }
let text = Json.stringify(item)
text                                   // "{\"sku\":\"a-1\",\"tags\":[\"new\"],\"qty\":2,\"note\":null}"
Json.parse(text).unwrap()              // Map{ "sku": "a-1", "tags": ["new"], "qty": 2.0, "note": null }
Json.decode(text, type(Item)).unwrap() // Item{ sku: Sku("a-1"), tags: Set.of(["new"]), qty: 2, note: null }
```

A `Result` is a tagged union of records, so it writes as the fields of its member:

```ant
let done: Result[int, Error] = Result.ok(3)
let failed: Result[int, Error] = Result.fail("bad")
Json.stringify(done)   // "{\"value\":3}"
Json.stringify(failed) // "{\"error\":{\"message\":\"bad\",\"kind\":null}}"
```

## Functions by job

### Reading

- [Json.decode](decode.md): one JSON text as a value of the type you name, or an `Err` that says
  where it does not fit
- [Json.parse](parse.md): one JSON text as a `Json.Value`, or an `Err` that says what went wrong and
  where

### Writing

- [Json.encode](encode.md): the JSON text of a value as its type describes it, which `Json.decode`
  reads back
- [Json.stringify](stringify.md): the JSON text of any value, compact or indented with `indent:`

### Types

- [Json.Value](types/Value.md): a JSON value of unknown shape, narrowed with `is`
- [Json.Raw](types/Raw.md): a JSON value kept as its text, to decode once its type is known

## Applications

### Load a config file into a record

Read the file and decode it at the record's type, with [Result.wrapErr](../Result/wrapErr.md) to
name the file. `rejectUnknown: true` catches a misspelled key:

<!-- test: file config.json
{"name": "api", "port": 8080, "debug": true}
-->

```ant
type Config = { name: string, port: int, debug: bool = false }

func loadConfig(path: string): Result[Config, Error] {
  let text = try File.read(path)
  Json.decode(text, type(Config), rejectUnknown: true) | Result.wrapErr(path)
}

println(loadConfig("config.json"))
```

```text
Ok{ value: Config{ name: "api", port: 8080, debug: true } }
```

### Read JSON Lines

Decode each line on its own at a record type, and name the line of the first bad one:

```ant
type Timing = { ms: float64 = 0.0 }

func total(text: string): Result[float64, Error] {
  var sum = 0.0
  for { index, value } in text.lines().entries() {
    let timing = try (Json.decode(value, type(Timing)) | Result.wrapErr("line ${index + 1}"))
    sum += timing.ms
  }
  Result.ok(sum)
}

println(total("{\"ms\": 12}\n{\"ms\": 30.5}"))
println(total("{\"ms\": 12}\n{\"ms\": }"))
```

```text
Ok{ value: 42.5 }
Err{ error: Error{ message: "line 2: expected a value, found '}' at line 1, column 8", kind: null } }
```

### Decode nested records with a path in the error

`Json.decode` names the place of a value that does not fit:

```ant
type Server = { port: int }
type Fleet = { servers: Array[Server] }

println(Json.decode(`{"servers": [{"port": 80}, {"port": "x"}]}`, type(Fleet)))
```

```text
Err{ error: Error{ message: "$.servers[1].port: want int, got \"x\" at line 1, column 37", kind: null } }
```

### Decode a union named the way another program names it

`Json.decode` reads a union of records written as `{"Circle": {...}}`. A document from elsewhere
often names the member in a field of its own instead. Decode the document's own form into a record,
then build the member:

```ant
type Circle = { radius: float64 }
type Square = { side: float64 }
type Shape = Circle | Square
type ShapeDoc = { kind: string, size: float64 }

func toShape(d: ShapeDoc): Result[Shape, Error] {
  if d.kind == "circle" {
    Result.ok(Circle{ radius: d.size })
  } else if d.kind == "square" {
    Result.ok(Square{ side: d.size })
  } else {
    Result.fail("kind: want \"circle\" or \"square\", got ${Json.stringify(d.kind)}")
  }
}

let text = `[{"kind": "circle", "size": 1}, {"kind": "square", "size": 2}, {"kind": "star", "size": 3}]`
for d in Json.decode(text, type(Array[ShapeDoc])).unwrap() {
  println(toShape(d))
}
```

```text
Ok{ value: Circle{ radius: 1.0 } }
Ok{ value: Square{ side: 2.0 } }
Err{ error: Error{ message: "kind: want \"circle\" or \"square\", got \"star\"", kind: null } }
```

### Change one field of a document

Edit the map in place and write it back. The other keys keep their order:

```ant
let doc = Json.parse(`{"version": 1, "name": "ant", "private": true}`).unwrap()
if doc is Map {
  doc["version"] = 2.0
  doc.remove("private")
}
println(Json.stringify(doc, indent: "  "))
```

```text
{
  "version": 2.0,
  "name": "ant"
}
```

## Properties and relations

A `Json.Value` without `NaN` or an infinity survives a round trip, with or without `indent`:

```ant
let v: Json.Value = Map{ "a": [1.0, null, "é"], "b": Map{ "c": true } }
assert(Json.parse(Json.stringify(v)).unwrap() == v)
assert(Json.parse(Json.stringify(v, indent: "\t")).unwrap() == v)
```

`Json.decode` reads back what `Json.encode` writes, at the same type:

```ant
type Sku = string
type Item = { sku: Sku, tags: Set[string], qty: int, note: string | null }
let item = Item{ sku: Sku("a-1"), tags: Set.of(["new"]), qty: 2, note: null }
assert(Json.decode(Json.encode(type(Item), item), type(Item)).unwrap() == item)
```

A record writes the same text as a map from its field names to its values:

```ant
type Point = { x: float64, y: float64 }
assert(Json.stringify(Point{ x: 1.0, y: 2.0 }) == Json.stringify(Map{ "x": 1.0, "y": 2.0 }))
```

## Possible issues

### `Json.parse` does not build records

It returns a `Json.Value`, which is not your record type. Use `Json.decode` with the type:

```ant
type Config = { name: string, port: int }
let c: Config = Json.parse(`{"name": "a", "port": 1}`).unwrap()
// error: cannot use Result[Json.Value, Error] where Result[Config, E] is expected
```

```ant
type Config = { name: string, port: int }
let c = Json.decode(`{"name": "a", "port": 1}`, type(Config)).unwrap()
c // Config{ name: "a", port: 1 }
```

### A `Json.Value` must be narrowed

```ant
let doc = Json.parse(`{"a": 1}`).unwrap()
let a = doc["a"] // error: Json.Value cannot be indexed
```

### Integers come back as floats

`Json.parse` reads every number as a `float64`; decoding at a type with `int` in it keeps the
integer:

```ant
let text = Json.stringify(Map{ "n": 1 })
text                                               // "{\"n\":1}"
Json.parse(text).unwrap()                          // Map{ "n": 1.0 }
Json.decode(text, type(Map[string, int])).unwrap() // Map{ "n": 1 }
```

### The tag is lost

`Json.stringify` writes a record without its tag, so the members of an enumeration all write as
`{}`. `Json.encode` writes each under its name:

```ant
type Low = {}
type High = {}
type Level = Low | High
let levels: Array[Level] = [Low{}, High{}]
Json.stringify(levels)                  // "[{},{}]"
Json.encode(type(Array[Level]), levels) // "[\"Low\",\"High\"]"
```

### Values with no JSON form panic

```ant
Json.stringify(Map{ 1: "gold" }) // panic: Json.stringify: a map key must be a string, got int
Json.stringify([0.0 / 0.0])      // panic: Json.stringify: NaN has no JSON form
Json.stringify("hi".toBytes())   // panic: Json.stringify: Bytes has no JSON form; write Encoding.toBase64 of it
```

So does a type with no JSON form, before anything is read:

```ant
type UserId = string
Json.decode(`"u"`, type(UserId | string)) // panic: Json.decode: UserId | string: UserId and string are both read from a JSON string
```

### `unwrap` on text from outside

Malformed text makes `Result.unwrap` panic. Use `try` where the text comes from a file, a request,
or a user:

```ant
Json.parse("{").unwrap() // panic: Result.unwrap on an Err: Error{ message: "unexpected end of JSON input", kind: null }
```

## See also

[Json.decode](decode.md) · [Json.encode](encode.md) · [Json.parse](parse.md) ·
[Json.stringify](stringify.md) · [Json.Value](types/Value.md) · [Json.Raw](types/Raw.md) ·
[Math.toInt](../Math/toInt.md) · [Reflect](../Reflect/index.md) · [Csv](../Csv/index.md) ·
[Encoding.toBase64](../Encoding/toBase64.md) · [Result.wrapErr](../Result/wrapErr.md) ·
[Errors guide](../../guide/errors.md)
