<!-- status: reviewed -->
<!-- generated from internal/prelude/prelude.d.ant; ANT_DOCS_UPDATE=1 go test ./tests -run TestDocsReference rewrites it -->

# Http.readBody

```ant signature
func Http.readBody(reply: Http.Reply, ctx: Context | null = null): Result[Bytes, Error]
```

Http.readBody returns the body of reply as Bytes, whatever its form: the UTF-8 of a string, a copy
of Bytes, or what a File.Handle reads from where it stands to its end.

It closes a handle, whether the read is Ok or Err, so a reply whose handle it has read cannot be
sent. ctx bounds a read that waits.

It is how a test compares the body of a handler's reply without knowing how the handler made it.

<!-- end generated -->

## Details

- The result is new `Bytes` whatever the body is, so a test reads the reply of any handler the same
  way.
- A handle is read from where it stands to its end and then closed, whether the read is `Ok` or
  `Err`. A reply whose handle has been read cannot be sent, and a second `Http.readBody` of it is
  `Err`.
- A string or `Bytes` body is left as it is, and reading it again gives equal bytes.
- [Http.serve](serve.md) does not call `Http.readBody`. It sends a handle a chunk at a time.

## Basic examples

`Http.readBody(reply)` gives the body of a reply as `Bytes`:

```ant
let reply = Http.Reply{ status: 200, headers: Map{}, body: "hello" }
println(Http.readBody(reply))
```

```text
Ok{ value: Bytes(68 65 6c 6c 6f) }
```

The body of a reply from [Http.file](file.md) is a handle on the file. `Http.readBody` reads it to
the end:

<!-- test: file public/hello.txt
Hello from a file.
-->

```ant
let req = Http.Request{ method: "GET", path: "/hello.txt", query: "", headers: Map{}, bytes: Bytes.new(), remote: "" }
let reply = Http.file(req, "public")
let body = try Http.readBody(reply)
print(String.fromBytesLossy(body))
```

```text
Hello from a file.
```

## Scope

A string gives its UTF-8:

```ant
let reply = Http.Reply{ status: 200, headers: Map{}, body: "café" }
println(try reply.readBody())
```

```text
Bytes(63 61 66 c3 a9)
```

`Bytes` give a copy, so writing into the result does not change the reply:

```ant
let reply = Http.Reply{ status: 200, headers: Map{}, body: "abc".toBytes() }
let copy = try Http.readBody(reply)
copy[0] = byte(0)
println(copy)
println(reply.body)
```

```text
Bytes(00 62 63)
Bytes(61 62 63)
```

A handle is read from where it stands, not from the start of the file:

<!-- test: file lines.txt
skip this line
keep this line
-->

```ant
let f = try File.open("lines.txt")
_ = try f.readLine()
let reply = Http.Reply{ status: 200, headers: Map{}, body: f }
print(String.fromBytesLossy(try Http.readBody(reply)))
```

```text
keep this line
```

The handle may be a pipe. `Http.readBody` waits until the writing end is closed:

```ant
let pipe = try Os.openPipe()
go {
  for word in ["one ", "two ", "three"] {
    _ = pipe.write.writeText(word)
  }
  _ = pipe.write.close()
}

let reply = Http.Reply{ status: 200, headers: Map{}, body: pipe.read }
println(String.fromBytesLossy(try Http.readBody(reply)))
```

```text
one two three
```

An empty body gives empty `Bytes`:

```ant
println(Http.readBody(Http.Reply{ status: 204, headers: Map{}, body: "" }))
```

```text
Ok{ value: Bytes() }
```

## Named arguments

`ctx` bounds a read that waits, as on a pipe that nothing closes. The read ends with the context's
reason, and the handle is closed. A read of a regular file never waits, so there `ctx` is looked at
only before the read begins:

```ant
let pipe = try Os.openPipe()
try pipe.write.writeText("begun")

let reply = Http.Reply{ status: 200, headers: Map{}, body: pipe.read }
println(Http.readBody(reply, ctx: Context.new(timeout: 50ms)))
println(pipe.read.readLine())
```

```text
Err{ error: Error{ message: "timeout", kind: null } }
Err{ error: Error{ message: "the file is closed", kind: null } }
```

## Applications

Test a handler without knowing whether it answers with text, bytes, or a file:

<!-- test: file public/logo.svg
<svg/>
-->

<!-- test: cmd ant test handler_test.ant -->

```ant [handler_test.ant]
func handle(req: Http.Request): Http.Reply {
  if req.path == "/health" { return Http.Reply{ status: 200, headers: Map{}, body: "ok" } }
  Http.file(req, "public")
}

func body(path: string): string {
  let req = Http.Request{ method: "GET", path, query: "", headers: Map{}, bytes: Bytes.new(), remote: "" }
  String.fromBytesLossy(Http.readBody(handle(req)).unwrap())
}

test "health" {
  assert(body("/health") == "ok")
}

test "a file" {
  assert(body("/logo.svg") == "<svg/>\n")
}
```

```text
ok    2 passed (0.00s)
```

Wrap a handler to change the body it returns. The wrapper reads the body, whatever its form, and
answers with a new reply:

```ant
func shout(handler: func(Http.Request): Http.Reply): func(Http.Request): Http.Reply {
  func(req: Http.Request): Http.Reply {
    let reply = handler(req)
    let body = Http.readBody(reply)
    if body is Err { return Http.Reply{ status: 500, headers: Map{}, body: "" } }
    let text = String.fromBytesLossy(body.value).toUpper()
    Http.Reply{ status: reply.status, headers: reply.headers, body: text, cookies: reply.cookies }
  }
}

let loud = shout({ Http.Reply{ status: 200, headers: Map{}, body: "hello ${x.path}" } })
let req = Http.Request{ method: "GET", path: "/ann", query: "", headers: Map{}, bytes: Bytes.new(), remote: "" }
println(loud(req).body)
```

```text
HELLO /ANN
```

A reply that holds a file and will not be sent must have the file closed. `Http.readBody` does that
in one call. It reads the file first, so for a large file narrow the body to the handle and call
[File.close](../File/close.md) instead, as the last example of [Http.Reply](types/Reply.md) does:

<!-- test: file public/site.css
body {}
-->

```ant
func cached(req: Http.Request, seen: Set[string]): Http.Reply {
  let reply = Http.file(req, "public")
  if !seen.has(req.path) { return reply }
  _ = Http.readBody(reply) // not sent: close the file
  Http.Reply{ status: 304, headers: Map{}, body: "" }
}

let req = Http.Request{ method: "GET", path: "/site.css", query: "", headers: Map{}, bytes: Bytes.new(), remote: "" }
println(cached(req, Set.of(["/site.css"])).status)
```

```text
304
```

## Properties and relations

For a string body the result is its bytes, and for `Bytes` an equal copy:

```ant
let text = Http.Reply{ status: 200, headers: Map{}, body: "naïve" }
assert(try Http.readBody(text) == "naïve".toBytes())

let bytes = Http.Reply{ status: 200, headers: Map{}, body: Bytes.new(4) }
assert(try Http.readBody(bytes) == bytes.body)
```

A string or `Bytes` body can be read any number of times:

```ant
let reply = Http.Reply{ status: 200, headers: Map{}, body: "again" }
assert(try Http.readBody(reply) == try Http.readBody(reply))
```

Reading a file's reply gives what [File.readBytes](../File/readBytes.md) gives:

<!-- test: file public/site.css
body {}
-->

```ant
let req = Http.Request{ method: "GET", path: "/site.css", query: "", headers: Map{}, bytes: Bytes.new(), remote: "" }
assert(try Http.readBody(Http.file(req, "public")) == try File.readBytes("public/site.css"))
```

## Possible issues

A handle is read once. After `Http.readBody` it is closed, so a second read is `Err`:

<!-- test: file once.txt
only once
-->

```ant
let reply = Http.Reply{ status: 200, headers: Map{}, body: try File.open("once.txt") }
println(Http.readBody(reply) is Ok)
println(Http.readBody(reply))
```

```text
true
Err{ error: Error{ message: "the file is closed", kind: null } }
```

For the same reason a handler does not return a reply whose handle it has read. The server finds the
handle closed, the handler's goroutine panics, and the client gets status 500:

<!-- test: file notes.txt
some notes
-->

```ant
func handle(req: Http.Request): Http.Reply {
  let reply = Http.Reply{ status: 200, headers: Map{}, body: File.open("notes.txt").unwrap() }
  println("sending ${len(Http.readBody(reply).unwrap())} bytes")
  reply
}

let listener = try Net.listen("127.0.0.1:0")
go { _ = Http.serve(listener, handle) }
println((try Http.get("http://${listener.address()}/")).status)
```

```text
sending 11 bytes
500
```

`Http.readBody` holds the whole body in memory. Do not call it on a stream that has no end, or on a
file too large to hold.

The result is `Bytes`, not text. Decode it with [String.fromBytes](../String/fromBytes.md), or with
[String.fromBytesLossy](../String/fromBytesLossy.md) when the bytes may not be valid UTF-8.

## See also

[Http.Reply](types/Reply.md) · [Http.file](file.md) · [Http.serve](serve.md) · [Http.text](text.md)
· [File.readAll](../File/readAll.md) · [File.readBytes](../File/readBytes.md) ·
[File.close](../File/close.md)
