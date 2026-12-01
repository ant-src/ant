<!-- status: draft -->
<!-- generated from internal/prelude/prelude.d.ant; ANT_DOCS_UPDATE=1 go test ./tests -run TestDocsReference rewrites it -->

# Json.Raw

```ant signature
type Json.Raw = string
```

Json.Raw is a JSON value kept as its text. [`Json.decode`](../decode.md) checks that the text it
reads into a Json.Raw is JSON and keeps it as written, for the program to decode at a type once
another part of the text has said which. [`Json.encode`](../encode.md) and
[`Json.stringify`](../stringify.md) write its tokens as spelled.

<!-- end generated -->

## Details

- A `Json.Raw` is a named primitive over `string`: `Json.Raw("[1, 2]")` makes one, and `string(raw)`
  gives the text back.
- `Json.decode` checks the kept part as it checks any JSON, and keeps it from its first character to
  its last, white space and number spellings included.
- A `Json.Raw` reads every kind of JSON value, `null` included, so it shares a union with no other
  member. A part that may be left out takes a default instead: `data: Json.Raw = Json.Raw("null")`.
- `Json.encode` and `Json.stringify` panic on a `Json.Raw` whose text is not one JSON value.

## Basic examples

```ant
type Event = { type: string, data: Json.Raw }

Json.decode(`{"type": "ping", "data": {"at": 1}}`, type(Event)) // Ok{ value: Event{ type: "ping", data: Json.Raw("{\"at\": 1}") } }
Json.stringify(Json.Raw(`[ 1, 2 ]`))                            // "[1,2]"
```

## Scope

The kept text is the value as written, so a number keeps its spelling and its digits:

```ant
Json.decode(`[9007199254740993, 1.50, "a\u0062"]`, type(Array[Json.Raw])) // Ok{ value: [Json.Raw("9007199254740993"), Json.Raw("1.50"), Json.Raw("\"a\\u0062\"")] }
```

A kept part is still read as JSON, so malformed text inside it is an `Err`:

```ant
type Event = { type: string, data: Json.Raw }

Json.decode(`{"type": "ping", "data": [1,]}`, type(Event)) // Err{ error: Error{ message: "expected a value, found ']' at line 1, column 29", kind: null } }
```

A writer follows its own indent, whatever white space the text had:

```ant
println(Json.stringify(Json.Raw(`{"a": [1, 2], "b": {}}`), indent: "  "))
```

```text
{
  "a": [
    1,
    2
  ],
  "b": {}
}
```

## Applications

Read events whose `data` has a type that depends on `type`, and decode each part at its own type:

```ant
type Event = { type: string, data: Json.Raw }
type Counter = { value: int }
type Ratio = { value: float64 }

func show(body: string): Result[void, Error] {
  for event in try Json.decode(body, type(Array[Event])) {
    let text = string(event.data)
    if event.type == "counter" {
      println(try Json.decode(text, type(Counter)))
    } else if event.type == "ratio" {
      println(try Json.decode(text, type(Ratio)))
    }
  }
  Result.ok(void)
}

show(`[{"type": "counter", "data": {"value": 9007199254740993}}, {"type": "ratio", "data": {"value": 0.5}}]`).unwrap()
```

```text
Counter{ value: 9007199254740993 }
Ratio{ value: 0.5 }
```

An `Err` from the second decode has a path that starts again at `$`. Add the outer context with
[Result.wrapErr](../../Result/wrapErr.md):

```ant
type Counter = { value: int }

let data = Json.Raw(`{"value": 0.5}`)
Json.decode(string(data), type(Counter)) | Result.wrapErr("$[0].data") // Err{ error: Error{ message: "$[0].data: $.value: want int, got 0.5 at line 1, column 11", kind: null } }
```

Pass a part through unchanged, without decoding it:

```ant
type Envelope = { id: int, payload: Json.Raw }

let incoming = Json.decode(`{"id": 7, "payload": {"deep": [true]}}`, type(Envelope)).unwrap()
Json.encode(type(Envelope), Envelope{ ...incoming, id: 8 }) // "{\"id\":8,\"payload\":{\"deep\":[true]}}"
```

## Properties and relations

Decoding and writing again gives the text without its white space:

```ant
let raw = Json.decode(`{ "a" : [ 1 ] }`, type(Json.Raw)).unwrap()
Json.stringify(raw) // "{\"a\":[1]}"
```

## Possible issues

`Json.Raw | null` has no JSON form, since a kept `null` and the member `null` are the same text:

```ant
type Event = { data: Json.Raw | null }

Json.decode(`{"data": null}`, type(Event)) // panic: Json.decode: Event.data: Json.Raw reads every kind of JSON value, null included
```

Text that is not one JSON value panics when it is written:

```ant
Json.stringify(Json.Raw("[1,")) // panic: Json.stringify: Json.Raw is not JSON: unexpected end of JSON input
```

## See also

[Json.decode](../decode.md) · [Json.encode](../encode.md) · [Json.Value](Value.md) ·
[Json.stringify](../stringify.md)
