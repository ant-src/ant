<!-- status: reviewed -->
<!-- generated from internal/prelude/prelude.d.ant; ANT_DOCS_UPDATE=1 go test ./tests -run TestDocsReference rewrites it -->

# Http.Reply

```ant signature
type Http.Reply = { status: int, headers: Map[string, string], body: string | Bytes | File.Handle, cookies: Array[string] = [] }
```

Http.Reply is what an [`Http.serve`](../serve.md) handler returns to answer a request.

body is sent as given: a string as its UTF-8, and Bytes as they are, copied when the handler
returns. A 204 or 304 reply has no body and no Content-Length.

A body that is a File.Handle is streamed: the server sends what the handle reads, from where it
stands to its end, a chunk at a time, and then closes it. The handler does not close it, and a
handle that is closed when the handler returns panics. A regular file gives a Content-Length, and
anything else is sent without one, each chunk as it comes.

A reply that holds a handle and is never sent keeps it open, so whatever drops the reply closes the
handle, with [`File.close`](../../File/close.md) or [`Http.readBody`](../readBody.md).

The reply carries the headers given, plus Date and Content-Length from body, which replaces a
Content-Length the handler gives. A reply to a HEAD request is sent without its body, and with the
Content-Length the handler gives, when it gives one.

Each string of cookies is sent as a Set-Cookie line of its own, in order, which a map of headers
cannot say for more than one cookie.

A status outside 200 to 599 panics, and so do two header names that differ only in case.

<!-- end generated -->

## Details

- The server sends the headers in `headers`, plus `Date` and a `Content-Length` from the body, which
  replaces one the handler gives, except on a reply to `HEAD`. It fills in none, such as
  `Content-Type`, from the body.
- A 204 or 304 reply goes out with no body and no `Content-Length`.
- A `body` that is a [File.Handle](../../File/types/Handle.md) is streamed: the server reads it a
  chunk at a time, sends each chunk as it comes, and closes the handle. The handler opens the handle
  and does not close it. [Http.file](../file.md) returns such a reply for a file.
- A reply to `HEAD`, and a 204 or 304 reply, has no body to send, so the server closes a handle
  unread. A `HEAD` reply over a regular file still has the file's `Content-Length`.
- The panic ends only that request: the client gets status 500 with an empty body, and the server
  keeps serving.
- A reply with a 3xx `status` and a `Location` header is a redirect. Whether it is followed is up to
  the client; [Http.request](../request.md) does not follow it.
- Each string of `cookies` is the value of one `Set-Cookie` header, as `sid=abc; Path=/; HttpOnly`.
  A literal may leave `cookies` out, and the reply then sets none.

## Basic examples

A handler for [Http.serve](../serve.md) returns an `Http.Reply`. The client gets its status, its
headers, and its body:

```ant
func handle(req: Http.Request): Http.Reply {
  Http.Reply{ status: 200, headers: Map{ "Content-Type": "text/plain" }, body: "hello ${req.path}" }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
defer { Context.cancel(stop) }
go { _ = Http.serve(listener, handle, stop) }

let res = try Http.get("http://${Net.address(listener)}/ant")
println(res.status)
println(res.headers["Content-Type"])
println(res.text())
```

```text
200
text/plain
hello /ant
```

`Http.Reply` is a record type, so a literal builds one, and it prints as a record:

```ant
let reply = Http.Reply{ status: 404, headers: Map{}, body: "not found" }
println(reply)
println(reply.status)
```

```text
Http.Reply{ status: 404, headers: Map{}, body: "not found", cookies: [] }
404
```

## Scope

`body` is a string, `Bytes`, or a `File.Handle`. `Bytes` are sent as they are, so a reply can carry
binary data that is not UTF-8:

```ant
func handle(req: Http.Request): Http.Reply {
  let png = Bytes.fromArray([0x89, 0x50, 0x4e, 0x47])
  Http.Reply{ status: 200, headers: Map{ "Content-Type": "image/png" }, body: png }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
defer { Context.cancel(stop) }
go { _ = Http.serve(listener, handle, stop) }

let res = try Http.get("http://${Net.address(listener)}/logo.png")
println(res.bytes)
println(res.headers["Content-Length"])
```

```text
Bytes(89 50 4e 47)
4
```

A `body` that is an open file is sent from the file, without reading it into memory. The server
closes the file once the reply is sent. The `Content-Length` is the count of bytes from the handle's
position to the end of the file, which for a file just opened is its size:

<!-- test: file report.csv
day,visits
mon,120
tue,95
-->

```ant
func handle(req: Http.Request): Http.Reply {
  let file = File.open("report.csv")
  if file is Err { return Http.Reply{ status: 404, headers: Map{}, body: "no report" } }
  Http.Reply{ status: 200, headers: Map{ "Content-Type": "text/csv" }, body: file.value }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
defer { Context.cancel(stop) }
go { _ = Http.serve(listener, handle, stop) }

let res = try Http.get("http://${Net.address(listener)}/report")
println(res.headers["Content-Length"])
print(res.text())
```

```text
26
day,visits
mon,120
tue,95
```

A `body` that is the reading end of a pipe is a stream: each piece reaches the client when it is
written, and the reply ends when the writing end is closed. The length is not known ahead, so the
reply has no `Content-Length`:

```ant
func handle(req: Http.Request): Http.Reply {
  let pipe = Os.openPipe().unwrap()
  go {
    for step in ["fetching", "building", "done"] {
      if pipe.write.writeLine(step) is Err { break } // the client left
      Time.sleep(10ms)
    }
    _ = pipe.write.close()
  }
  Http.Reply{ status: 200, headers: Map{ "Content-Type": "text/plain" }, body: pipe.read }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
defer { Context.cancel(stop) }
go { _ = Http.serve(listener, handle, stop) }

let res = try Http.get("http://${Net.address(listener)}/build")
println(res.headers["Content-Length"])
print(res.text())
```

```text
null
fetching
building
done
```

`Content-Length` counts bytes, not characters: `"café ☕"` is six characters and nine bytes:

```ant
func handle(req: Http.Request): Http.Reply {
  Http.Reply{ status: 200, headers: Map{}, body: "café ☕" }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
defer { Context.cancel(stop) }
go { _ = Http.serve(listener, handle, stop) }

let res = try Http.get("http://${Net.address(listener)}/")
println(res.text())
println(res.headers["Content-Length"])
```

```text
café ☕
9
```

A status other than 200 goes out as given, with whatever body the handler chose. A redirect is a 3xx
status with a `Location` header:

```ant
func handle(req: Http.Request): Http.Reply {
  if req.path == "/old" {
    return Http.Reply{ status: 301, headers: Map{ "Location": "/new" }, body: "" }
  }
  if req.path != "/new" {
    return Http.Reply{ status: 404, headers: Map{}, body: "no page at ${req.path}" }
  }
  Http.Reply{ status: 200, headers: Map{}, body: "the new page" }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
defer { Context.cancel(stop) }
go { _ = Http.serve(listener, handle, stop) }

let base = "http://${Net.address(listener)}"
for path in ["/new", "/old", "/gone"] {
  let res = try Http.get("${base}${path}")
  println("${res.status} ${res.headers["Location"] ?? res.text()}")
}
```

```text
200 the new page
301 /new
404 no page at /gone
```

When the names match the fields, the record shorthand builds a reply from local values:

```ant
let status = 201
let headers = Map{ "Location": "/items/7" }
let body = "created"
println(Http.Reply{ status, headers, body })
```

```text
Http.Reply{ status: 201, headers: Map{ "Location": "/items/7" }, body: "created", cookies: [] }
```

`cookies` sets cookies, one string for each. A map of headers has one value for `Set-Cookie`, and
two cookies cannot share a header, so they go here:

```ant
func handle(req: Http.Request): Http.Reply {
  Http.Reply{
    status: 200,
    headers: Map{},
    body: "signed in",
    cookies: ["sid=abc123; Path=/; HttpOnly", "theme=dark; Max-Age=31536000"],
  }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
defer { Context.cancel(stop) }
go { _ = Http.serve(listener, handle, stop) }

let res = try Http.get("http://${Net.address(listener)}/")
for cookie in res.cookies { println(cookie) }
```

```text
sid=abc123; Path=/; HttpOnly
theme=dark; Max-Age=31536000
```

## Applications

Small helpers keep the handlers short. Here `text` and `json` build the two kinds of reply a JSON
API sends:

```ant
type Item = { id: int, name: string }

func text(status: int, message: string): Http.Reply {
  Http.Reply{ status, headers: Map{ "Content-Type": "text/plain; charset=utf-8" }, body: message }
}

func json[T](value: T): Http.Reply {
  let headers = Map{ "Content-Type": "application/json" }
  Http.Reply{ status: 200, headers, body: Json.stringify(value) }
}

let items = [Item{ id: 1, name: "tea" }, Item{ id: 2, name: "milk" }]

func handle(req: Http.Request): Http.Reply {
  if req.method != "GET" { return text(405, "use GET") }
  if req.path != "/items" { return text(404, "no ${req.path}") }
  json(items)
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
defer { Context.cancel(stop) }
go { _ = Http.serve(listener, handle, stop) }

let base = "http://${Net.address(listener)}"
let list = try Http.get("${base}/items")
println("${list.status} ${list.headers["Content-Type"]} ${list.text()}")
let wrong = try Http.post("${base}/items", "{}")
println("${wrong.status} ${wrong.text()}")
```

```text
200 application/json [{"id":1,"name":"tea"},{"id":2,"name":"milk"}]
405 use GET
```

Serve a file as it is on disk, reading it as `Bytes` so that any content passes unchanged. The
request path is decoded, so `/%2e%2e/secret.txt` arrives as `/../secret.txt`; cleaning it before the
join keeps the read inside `public`:

```ant
func handle(req: Http.Request): Http.Reply {
  let data = File.readBytes(Path.join(["public", Path.clean(req.path)]))
  if data is Err {
    return Http.Reply{ status: 404, headers: Map{}, body: "not found" }
  }
  Http.Reply{ status: 200, headers: Map{}, body: data.value }
}

try File.mkdir("public")
try File.write("public/hello.txt", "hi from disk\n")
try File.write("secret.txt", "not for clients\n")

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
defer { Context.cancel(stop) }
go { _ = Http.serve(listener, handle, stop) }

let base = "http://${Net.address(listener)}"
for path in ["/hello.txt", "/missing.txt", "/%2e%2e/secret.txt"] {
  let res = try Http.get("${base}${path}")
  println("${res.status} ${res.text().trim()}")
}
```

```text
200 hi from disk
404 not found
404 not found
```

A proxy passes a `Response`'s `bytes` on unchanged, since `body` takes `Bytes`. Here the front
server forwards each request to a backend that answers with binary content, and answers 502 when the
backend cannot be reached:

```ant
func backend(req: Http.Request): Http.Reply {
  let data = Bytes.fromArray([0x00, 0xff, 0x10, 0x80])
  Http.Reply{ status: 200, headers: Map{ "Content-Type": "application/x-demo" }, body: data }
}

let backendListener = try Net.listen("127.0.0.1:0")
let origin = "http://${Net.address(backendListener)}"
let stop = Context.new()
defer { Context.cancel(stop) }
go { _ = Http.serve(backendListener, backend, stop) }

func front(req: Http.Request): Http.Reply {
  let res = Http.get("${origin}${req.path}")
  if res is Err {
    return Http.Reply{ status: 502, headers: Map{}, body: "backend unreachable" }
  }
  let contentType = res.value.headers["Content-Type"] ?? "application/octet-stream"
  Http.Reply{
    status: res.value.status,
    headers: Map{ "Content-Type": contentType },
    body: res.value.bytes,
  }
}

let frontListener = try Net.listen("127.0.0.1:0")
go { _ = Http.serve(frontListener, front, stop) }

let direct = try Http.get("${origin}/blob")
let proxied = try Http.get("http://${Net.address(frontListener)}/blob")
println(proxied.bytes)
println(proxied.headers["Content-Type"])
println(proxied.bytes == direct.bytes)
```

```text
Bytes(00 ff 10 80)
application/x-demo
true
```

A handler is an ordinary function, so a test calls it with an `Http.Request` literal and checks the
reply, with no server and no network:

```ant
func greet(req: Http.Request): Http.Reply {
  let params = Url.parseQuery(req.query)
  if params is Err {
    return Http.Reply{ status: 400, headers: Map{}, body: "bad query" }
  }
  let name = params.value["name"]?.[0] ?? ""
  if name.isEmpty() {
    return Http.Reply{ status: 400, headers: Map{}, body: "name is missing" }
  }
  Http.Reply{ status: 200, headers: Map{}, body: "hello, ${name}" }
}

func get(path: string, query: string): Http.Request {
  Http.Request{
    method: "GET",
    path,
    query,
    headers: Map{},
    bytes: "".toBytes(),
    remote: "127.0.0.1:50000",
  }
}

let ok = greet(get("/greet", "name=Ann%20Lee"))
assert(ok.status == 200)
assert(ok.body == "hello, Ann Lee")
assert(greet(get("/greet", "")).status == 400)
```

A browser sends its cookies back in one `Cookie` header, as `name=value` pairs joined with `; `.
This handler greets a visitor it has seen before, and sets the cookie for one it has not:

```ant
func handle(req: Http.Request): Http.Reply {
  let seen = (req.headers["Cookie"] ?? "").split("; ").contains("seen=1")
  if seen { return Http.Reply{ status: 200, headers: Map{}, body: "welcome back" } }
  Http.Reply{ status: 200, headers: Map{}, body: "hello", cookies: ["seen=1; Path=/; Max-Age=3600"] }
}

let listener = try Net.listen("127.0.0.1:0")
let url = "http://${Net.address(listener)}/"
let stop = Context.new()
defer { Context.cancel(stop) }
go { _ = Http.serve(listener, handle, stop) }

let first = try Http.get(url)
println(first.text())
let pairs = first.cookies.map({ x.split(";")[0] })
let again = try Http.get(url, headers: Map{ "Cookie": pairs | String.join("; ") })
println(again.text())
```

```text
hello
welcome back
```

## Properties and relations

The client reads exactly the bytes of `body`, and `Content-Length` is their number:

```ant
let bodies = Map{ "/empty": "", "/plain": "plain", "/unicode": "café ☕", "/line": "line\n" }

func handle(req: Http.Request): Http.Reply {
  Http.Reply{ status: 200, headers: Map{}, body: bodies[req.path] ?? "" }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
defer { Context.cancel(stop) }
go { _ = Http.serve(listener, handle, stop) }

let base = "http://${Net.address(listener)}"
for { key, value } in bodies {
  let res = try Http.get("${base}${key}")
  assert(res.bytes == value.toBytes())
  assert(res.headers["Content-Length"] == "${value.toBytes().length()}")
}
```

A string body and its UTF-8 as `Bytes` reach the client alike:

```ant
let text = "naïve"

func handle(req: Http.Request): Http.Reply {
  let body: string | Bytes = if req.path == "/bytes" { text.toBytes() } else { text }
  Http.Reply{ status: 200, headers: Map{}, body }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
defer { Context.cancel(stop) }
go { _ = Http.serve(listener, handle, stop) }

let base = "http://${Net.address(listener)}"
let a = try Http.get("${base}/string")
let b = try Http.get("${base}/bytes")
assert(a.bytes == b.bytes)
assert(a.text() == text && b.text() == text)
```

## Possible issues

A status outside 200 to 599 panics in the handler's goroutine, so the client gets 500 instead. A 1xx
status is an interim response and cannot be the reply. The panic is reported on standard error, and
the server keeps serving:

```ant
func handle(req: Http.Request): Http.Reply {
  let status = if req.path == "/early" { 103 } else { 200 }
  Http.Reply{ status, headers: Map{}, body: "done" }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
defer { Context.cancel(stop) }
go { _ = Http.serve(listener, handle, stop) }

let base = "http://${Net.address(listener)}"
println((try Http.get("${base}/early")).status)
println((try Http.get("${base}/late")).status)
```

```text
500
200
```

Header names are not case-sensitive, so two names that differ only in case name one header twice.
That panics too, and the client gets 500:

```ant
func handle(req: Http.Request): Http.Reply {
  let headers = Map{ "Cache-Control": "no-store", "cache-control": "max-age=60" }
  Http.Reply{ status: 200, headers, body: "fresh" }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
defer { Context.cancel(stop) }
go { _ = Http.serve(listener, handle, stop) }

let res = try Http.get("http://${Net.address(listener)}/")
println("${res.status} ${res.text().isEmpty()}")
```

```text
500 true
```

The server does not guess a `Content-Type` from the body. Without one in `headers`, the client gets
none:

```ant
func handle(req: Http.Request): Http.Reply {
  Http.Reply{ status: 200, headers: Map{}, body: "<h1>Hi</h1>" }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
defer { Context.cancel(stop) }
go { _ = Http.serve(listener, handle, stop) }

let res = try Http.get("http://${Net.address(listener)}/")
println(res.headers["Content-Type"] ?? "no Content-Type")
```

```text
no Content-Type
```

`body` takes a string, `Bytes`, or a handle, not `Html`. Interpolate the markup into a string:

```ant
func page(): Html {
  <h1>Hi</h1>
}

let wrong = Http.Reply{ status: 200, headers: Map{}, body: page() }
// error: cannot use Html where string | Bytes | File.Handle is expected
let right = Http.Reply{ status: 200, headers: Map{}, body: "<!doctype html>${page()}" }
```

A handler that returns a handle does not close it. The usual `defer { f.close() }` runs when the
handler returns, before the server reads the file. The server finds the handle closed, the handler's
goroutine panics, and the client gets 500:

<!-- test: file notes.txt
some notes
-->

```ant
func handle(req: Http.Request): Http.Reply {
  let f = File.open("notes.txt").unwrap()
  defer { f.close() }
  Http.Reply{ status: 200, headers: Map{}, body: f }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
defer { Context.cancel(stop) }
go { _ = Http.serve(listener, handle, stop) }

println((try Http.get("http://${Net.address(listener)}/")).status)
```

```text
500
```

Leave the `defer` out: the server closes the handle once the reply is sent. A handle that is not
open for reading, such as one from [File.create](../../File/create.md), panics the same way.

`body` may be any of three types, so code that reads it handles all three, or calls
[Http.readBody](../readBody.md), which gives the bytes of any of them. A handle has no `is` test, so
it is what is left after `string` and `Bytes`. A reply that is not sent must have its handle closed,
which `describe` does here:

```ant
func describe(reply: Http.Reply): string {
  let body = reply.body
  if body is string { return "text of ${len(body)} bytes" }
  if body is Bytes { return "${len(body)} bytes" }
  _ = body.close()
  "a stream"
}

println(describe(Http.Reply{ status: 200, headers: Map{}, body: "hello" }))
println(describe(Http.Reply{ status: 200, headers: Map{}, body: Bytes.new(3) }))
println(describe(Http.Reply{ status: 200, headers: Map{}, body: Os.openPipe().unwrap().read }))
```

```text
text of 5 bytes
3 bytes
a stream
```

## See also

[Http.serve](../serve.md) · [Http.file](../file.md) · [Http.readBody](../readBody.md) ·
[Http.Request](Request.md) · [Http.Response](Response.md) · [Http.request](../request.md) ·
[File.open](../../File/open.md) · [Os.openPipe](../../Os/openPipe.md) ·
[Net.listen](../../Net/listen.md) · [Json.stringify](../../Json/stringify.md) ·
[Bytes](../../Bytes/index.md)
