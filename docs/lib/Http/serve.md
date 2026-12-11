<!-- status: reviewed -->
<!-- generated from internal/prelude/prelude.d.ant; ANT_DOCS_UPDATE=1 go test ./tests -run TestDocsReference rewrites it -->

# Http.serve

```ant signature
func Http.serve(l: Net.Listener, handler: func(Http.Request): Http.Reply, ctx: Context | null = null, maxBody: int = 1048576, readTimeout: Time.Duration | null = 1m, writeTimeout: Time.Duration | null = 1m, idleTimeout: Time.Duration | null = 2m): Result[void, Error]
```

Http.serve answers every request that arrives on l by calling handler on a goroutine of its own. It
speaks plain HTTP.

It returns Ok once ctx is done and the requests in flight have finished, waiting at most five
seconds for them. When ctx is null it serves until the run is cancelled. It closes l on return, and
is Err when l is closed under it.

A panic in handler sends status 500. A reply status outside 200 to 599, or reply header names that
differ only in case, panic in the handler's goroutine.

maxBody is the most bytes of a request body the server reads. A longer body gets status 413, and
handler is not called.

readTimeout bounds a whole request, from its first byte to the end of its body, and a body that is
late gets status 408. writeTimeout bounds the sending of a reply, from the return of handler.
idleTimeout is how long a connection kept alive may wait for its next request. None of them counts
the time handler runs, and null sets no bound.

For a reply whose body is a File.Handle, writeTimeout bounds each write and not the whole reply, so
a stream may stay open and a client that stops reading is still cut off.

A timeout that is not positive, or that has years, months, or weeks, is an Err, and so is a negative
maxBody.

<!-- end generated -->

## Details

- `Http.serve` blocks until `ctx` is done, or with no `ctx` until the run is cancelled. Run it on a
  goroutine to talk to the server from the same program. The program exits when the script ends,
  server or not.
- Each request runs `handler` on a goroutine of its own, so handlers run at the same time. Guard
  state they share with a [Mutex](../Mutex/index.md).
- A panic in `handler` ends that handler's goroutine only: the server keeps serving.
- `Http.serve` closes the listener when it returns, so a listener serves once.
- `query` is raw; parse it with [Url.parseQuery](../Url/parseQuery.md).
- A request body is read whole before `handler` runs, up to `maxBody`, which is 1 MiB unless given.
  A longer body gets status 413, and `handler` is not called.
- A reply whose body is a [File.Handle](../File/types/Handle.md) is streamed: the server sends what
  the handle reads, a chunk at a time, and closes it. A file is sent without being read into memory,
  and a pipe is sent as it is written. The handler opens the handle and does not close it, as
  [Http.Reply](types/Reply.md) shows. [Http.file](file.md) builds such a reply for a file under a
  directory.
- The three timeouts bound what the client paces: `readTimeout` the sending of a request,
  `writeTimeout` the taking of a reply, and `idleTimeout` the wait between two requests on one
  connection. None counts the time `handler` runs. The defaults are one minute, one minute, and two
  minutes, and `null` sets no bound.

## Basic examples

`Http.serve(l, handler, ctx)` answers requests on a listener until `ctx` is done. Listen on port 0
for any free port, serve on a goroutine, and send a request with [Http.get](get.md):

```ant
func hello(req: Http.Request): Http.Reply {
  Http.Reply{ status: 200, headers: Map{}, body: "hello from ${req.path}" }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
let served: Channel[Result[void, Error]] = Channel.new(1)
go { served.send(Http.serve(listener, hello, stop)) }
let reply = try Http.get("http://${Net.address(listener)}/docs")
println("${reply.status} ${reply.text()}")
stop.cancel()
println(served.receive())
```

```text
200 hello from /docs
Ok{ value: void }
```

A handler can be a lambda, with the request as `x`:

```ant
let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
go {
  _ = Http.serve(listener, { Http.Reply{ status: 200, headers: Map{}, body: x.method } }, stop)
}
println((try Http.get("http://${Net.address(listener)}/")).text())
stop.cancel()
```

```text
GET
```

A server that runs until Ctrl-C passes [Os.interrupt](../Os/interrupt.md) as `ctx`. The handler
routes on the request's path:

<!-- test: before
go {
  Time.sleep(200ms)
  println(Http.get("http://127.0.0.1:48213/health").unwrap().text())
  println(Http.get("http://127.0.0.1:48213/missing").unwrap().text())
  Cmd.read(Cmd.new("kill", ["-INT", "${Os.pid()}"])).unwrap()
}
-->

```ant
func handle(req: Http.Request): Http.Reply {
  if req.path == "/health" {
    Http.Reply{ status: 200, headers: Map{}, body: "ok" }
  } else {
    Http.Reply{ status: 404, headers: Map{}, body: "no ${req.path}" }
  }
}

let listener = try Net.listen("127.0.0.1:48213")
println("listening on ${Net.address(listener)}")
let stop = Os.interrupt()
try Http.serve(listener, handle, stop)
println("stopped: ${stop.reason()}")
```

```text
listening on 127.0.0.1:48213
ok
no /missing
stopped: interrupt
```

## Scope

The request carries the method, the decoded path, the raw query, the headers, and the body:

```ant
func echo(req: Http.Request): Http.Reply {
  let lines = [
    "method: ${req.method}",
    "path: ${req.path}",
    "query: ${req.query}",
    "tag: ${req.headers["X-Tag"]}",
    "body: ${req.text()}",
  ]
  Http.Reply{ status: 200, headers: Map{}, body: lines | String.join("\n") }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
go { _ = Http.serve(listener, echo, stop) }
let url = "http://${Net.address(listener)}/caf%C3%A9/menu?q=a%20b&n=2"
let reply = try Http.post(url, "two teas", headers: Map{ "X-Tag": "order" })
println(reply.text())
stop.cancel()
```

```text
method: POST
path: /café/menu
query: q=a%20b&n=2
tag: order
body: two teas
```

`remote` is the client's address, `ip:port`, and the headers include `Host`:

```ant
func whoami(req: Http.Request): Http.Reply {
  let local = req.remote.startsWith("127.0.0.1:")
  Http.Reply{ status: 200, headers: Map{}, body: "${local} ${req.headers["Host"]}" }
}

let listener = try Net.listen("127.0.0.1:0")
let address = Net.address(listener)
let stop = Context.new()
go { _ = Http.serve(listener, whoami, stop) }
let reply = try Http.get("http://${address}/")
println(reply.text() == "true ${address}")
stop.cancel()
```

```text
true
```

A reply body may be `Bytes`, sent as they are. Headers go out as given, plus `Date` and
`Content-Length`:

```ant
func logo(req: Http.Request): Http.Reply {
  let png = Bytes.fromArray([137, 80, 78, 71])
  Http.Reply{ status: 200, headers: Map{ "Content-Type": "image/png" }, body: png }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
go { _ = Http.serve(listener, logo, stop) }
let reply = try Http.get("http://${Net.address(listener)}/logo.png")
println(reply.headers["Content-Type"])
println(reply.bytes)
stop.cancel()
```

```text
image/png
Bytes(89 50 4e 47)
```

A redirect is a reply like any other, with a 3xx status and a `Location` header:

```ant
func moved(req: Http.Request): Http.Reply {
  Http.Reply{ status: 301, headers: Map{ "Location": "/new${req.path}" }, body: "" }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
go { _ = Http.serve(listener, moved, stop) }
let reply = try Http.get("http://${Net.address(listener)}/page")
println("${reply.status} ${reply.headers["Location"]}")
stop.cancel()
```

```text
301 /new/page
```

Handlers run at the same time. Here a request to `/wait` blocks its handler until a request to `/go`
arrives, which only works because each has a goroutine of its own:

```ant
let gate: Channel[string] = Channel.new()

func handle(req: Http.Request): Http.Reply {
  if req.path == "/go" {
    gate.send("released")
    return Http.Reply{ status: 200, headers: Map{}, body: "sent" }
  }
  Http.Reply{ status: 200, headers: Map{}, body: gate.receive() ?? "closed" }
}

let listener = try Net.listen("127.0.0.1:0")
let base = "http://${Net.address(listener)}"
let stop = Context.new()
go { _ = Http.serve(listener, handle, stop) }
let waited: Channel[string] = Channel.new(1)
go { waited.send(Http.get("${base}/wait").unwrap().text()) }
println((try Http.get("${base}/go")).text())
println(waited.receive())
stop.cancel()
```

```text
sent
released
```

## Named arguments

### ctx

`ctx` decides when `Http.serve` returns. A context with a timeout serves for that long:

```ant
let listener = try Net.listen("127.0.0.1:0")
let ctx = Context.new(timeout: 100ms)
let result = Http.serve(listener, { Http.Reply{ status: 204, headers: Map{}, body: "" } }, ctx: ctx)
println(result)
```

```text
Ok{ value: void }
```

A request in flight when `ctx` is done still gets its reply, and `Http.serve` waits for it before
returning. A new request after that finds no server:

```ant
func slow(req: Http.Request): Http.Reply {
  Time.sleep(200ms)
  Http.Reply{ status: 200, headers: Map{}, body: "finished" }
}

let listener = try Net.listen("127.0.0.1:0")
let url = "http://${Net.address(listener)}/"
let stop = Context.new()
let served: Channel[Result[void, Error]] = Channel.new(1)
go { served.send(Http.serve(listener, slow, stop)) }
go {
  Time.sleep(50ms)
  stop.cancel()
}
let reply = try Http.get(url)
println(reply.text())
println(served.receive())
println(Http.get(url).isOk())
```

```text
finished
Ok{ value: void }
false
```

### maxBody

`maxBody` is the most bytes of a request body the server reads, 1048576 (1 MiB) by default. A longer
body gets status 413 with an empty body, and the handler is not called:

```ant
func size(req: Http.Request): Http.Reply {
  Http.Reply{ status: 200, headers: Map{}, body: "${req.bytes.length()} bytes" }
}

let listener = try Net.listen("127.0.0.1:0")
let url = "http://${Net.address(listener)}/"
let stop = Context.new()
go { _ = Http.serve(listener, size, stop, maxBody: 16) }
println((try Http.post(url, "sixteen bytes ok")).text())
let over = try Http.post(url, "seventeen bytes!!")
println("${over.status} '${over.text()}'")
stop.cancel()
```

```text
16 bytes
413 ''
```

A request that declares a longer body in `Content-Length` gets the 413 before any of the body is
read, so no client can make the server hold more than `maxBody` bytes of a request.

The limit is one for the whole server. Set it to the most any route takes, and let a route that
takes less check the length:

```ant
func handle(req: Http.Request): Http.Reply {
  if req.path != "/upload" && req.bytes.length() > 64 {
    return Http.Reply{ status: 413, headers: Map{}, body: "too large for ${req.path}" }
  }
  Http.Reply{ status: 200, headers: Map{}, body: "${req.bytes.length()} bytes" }
}

let listener = try Net.listen("127.0.0.1:0")
let base = "http://${Net.address(listener)}"
let stop = Context.new()
go { _ = Http.serve(listener, handle, stop, maxBody: 10 * 1024 * 1024) }
let big = "x".repeat(1000)
println((try Http.post("${base}/upload", big)).text())
let refused = try Http.post("${base}/comment", big)
println("${refused.status} ${refused.text()}")
stop.cancel()
```

```text
1000 bytes
413 too large for /comment
```

### readTimeout

`readTimeout` is how long a client has to send a whole request, from its first byte to the end of
its body, one minute by default. A client whose body is late gets status 408, and its connection is
closed. This client declares ten bytes and sends three:

```ant
func ok(req: Http.Request): Http.Reply {
  Http.Reply{ status: 200, headers: Map{}, body: "ok" }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
go { _ = Http.serve(listener, ok, stop, readTimeout: 200ms) }
let conn = try Net.dial(Net.address(listener))
try conn.writeText("POST / HTTP/1.1\r\nHost: example\r\nContent-Length: 10\r\n\r\nabc")
println(try conn.readLine())
try conn.close()
stop.cancel()
```

```text
HTTP/1.1 408 Request Timeout
```

A client that does not finish its headers in ten seconds, or in `readTimeout` when that is less, has
its connection closed with no reply.

### writeTimeout

`writeTimeout` is how long the server takes to send a reply, counted from the handler's return, one
minute by default. It matters when a client reads slowly, or not at all: once it passes, the
connection is closed and the reply is cut short. A reply too large for a slow client to take in that
time needs a longer `writeTimeout`, or `null` for no bound.

No timeout counts the time the handler runs. This handler takes longer than both timeouts and still
answers:

```ant
func slow(req: Http.Request): Http.Reply {
  Time.sleep(300ms)
  Http.Reply{ status: 200, headers: Map{}, body: "done" }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
go { _ = Http.serve(listener, slow, stop, readTimeout: 100ms, writeTimeout: 100ms) }
println((try Http.get("http://${Net.address(listener)}/")).text())
stop.cancel()
```

```text
done
```

For a reply whose body is a handle, `writeTimeout` bounds each write and not the whole reply: it is
how long one chunk may wait for the client to take it. The time between chunks is not counted. This
stream lasts longer than the timeout, with pauses longer than it, and arrives whole:

```ant
func progress(req: Http.Request): Http.Reply {
  let pipe = Os.openPipe().unwrap()
  go {
    for step in ["one", "two", "three"] {
      Time.sleep(150ms)
      if pipe.write.writeLine(step) is Err { break }
    }
    _ = pipe.write.close()
  }
  Http.Reply{ status: 200, headers: Map{}, body: pipe.read }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
go { _ = Http.serve(listener, progress, stop, writeTimeout: 100ms) }
print((try Http.get("http://${Net.address(listener)}/")).text())
stop.cancel()
```

```text
one
two
three
```

A client that stops reading a streamed reply is still cut off, one `writeTimeout` after the server
has a chunk it cannot hand over.

### idleTimeout

`idleTimeout` is how long a connection that is kept alive may wait for its next request, two minutes
by default. The server then closes it. Here `readAll` returns because the server closes the idle
connection:

```ant
func ok(req: Http.Request): Http.Reply {
  Http.Reply{ status: 200, headers: Map{}, body: "ok" }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
go { _ = Http.serve(listener, ok, stop, idleTimeout: 100ms) }
let conn = try Net.dial(Net.address(listener))
try conn.writeText("GET / HTTP/1.1\r\nHost: example\r\n\r\n")
let all = try conn.readAll()
println(all.endsWith("ok"))
try conn.close()
stop.cancel()
```

```text
true
```

Behind a reverse proxy, set `idleTimeout` above the proxy's own idle timeout, so that the proxy is
the one that closes an idle connection and never sends a request on one the server has just closed.

## Applications

Read query parameters with [Url.parseQuery](../Url/parseQuery.md):

```ant
func greet(req: Http.Request): Http.Reply {
  let params = Url.parseQuery(req.query).unwrapOr(Map{})
  let name = params["name"]?.get(0) ?? "stranger"
  Http.Reply{ status: 200, headers: Map{}, body: "hello, ${name}" }
}

let listener = try Net.listen("127.0.0.1:0")
let base = "http://${Net.address(listener)}"
let stop = Context.new()
go { _ = Http.serve(listener, greet, stop) }
println((try Http.get("${base}/?name=Ann")).text())
println((try Http.get("${base}/")).text())
stop.cancel()
```

```text
hello, Ann
hello, stranger
```

A small key-value store. Handlers share the map, so a [Mutex](../Mutex/index.md) guards it:

```ant
let store: Map[string, string] = Map{}
let lock = Mutex.new()

func handle(req: Http.Request): Http.Reply {
  if req.method == "PUT" {
    lock.withLock({ store[req.path] = req.text() })
    return Http.Reply{ status: 204, headers: Map{}, body: "" }
  }
  let value = lock.withLock({ store[req.path] })
  if value == null {
    return Http.Reply{ status: 404, headers: Map{}, body: "not found" }
  }
  Http.Reply{ status: 200, headers: Map{}, body: value }
}

let listener = try Net.listen("127.0.0.1:0")
let base = "http://${Net.address(listener)}"
let stop = Context.new()
go { _ = Http.serve(listener, handle, stop) }
try Http.request("PUT", "${base}/color", "green")
let found = try Http.get("${base}/color")
let missing = try Http.get("${base}/size")
println("${found.status} ${found.text()}")
println("${missing.status} ${missing.text()}")
stop.cancel()
```

```text
200 green
404 not found
```

A JSON endpoint decodes the body at the type it expects with [Json.decode](../Json/decode.md) and
answers with [Json.encode](../Json/encode.md):

```ant
type Total = { total: float64 }

func sum(req: Http.Request): Http.Reply {
  let items = Json.decode(req.text(), type(Array[float64]))
  if items is Err {
    return Http.Reply{ status: 400, headers: Map{}, body: "want a JSON array of numbers" }
  }
  let total = items.value.sum() ?? 0.0
  let headers = Map{ "Content-Type": "application/json" }
  Http.Reply{ status: 200, headers, body: Json.encode(type(Total), Total{ total }) }
}

let listener = try Net.listen("127.0.0.1:0")
let url = "http://${Net.address(listener)}/sum"
let stop = Context.new()
go { _ = Http.serve(listener, sum, stop) }
println((try Http.post(url, "[1, 2, 3.5]")).text())
let bad = try Http.post(url, "nope")
println("${bad.status} ${bad.text()}")
stop.cancel()
```

```text
{"total":6.5}
400 want a JSON array of numbers
```

Serve a directory of files beside the program's own pages. [Http.file](file.md) answers with the
file the path names, and with 404 when there is none:

<!-- test: file public/site.css
body { margin: 0 }
-->

```ant
func handle(req: Http.Request): Http.Reply {
  if req.path == "/" { return Http.Reply{ status: 200, headers: Map{}, body: "home" } }
  Http.file(req, "public")
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
go { _ = Http.serve(listener, handle, stop) }
let base = "http://${Net.address(listener)}"
let css = try Http.get("${base}/site.css")
println("${css.status} ${css.headers["Content-Type"]}")
println((try Http.get("${base}/app.js")).status)
stop.cancel()
```

```text
200 text/css; charset=utf-8
404
```

Send events as they happen. The handler returns the reading end of a pipe, and a goroutine writes to
the other end. The status and headers go out at once, and each event reaches the client when it is
written. A write that fails means the client has left.

Here the writer waits until the client has read an event before it writes the next, so every line
the client prints arrived while the stream was still open. The client asks with HTTP/1.0, which gets
the body as it is written, without the chunk framing of HTTP/1.1:

```ant
let read: Channel[bool] = Channel.new()

func events(req: Http.Request): Http.Reply {
  let pipe = Os.openPipe().unwrap()
  go {
    for n in Iter.range(1, 4) {
      if pipe.write.writeText("data: tick ${n}\n\n") is Err { break } // the client left
      _ = read.receive()                                              // wait until the client has read this event
    }
    _ = pipe.write.close() // the end of the stream
  }
  Http.Reply{ status: 200, headers: Map{ "Content-Type": "text/event-stream" }, body: pipe.read }
}

let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
go { _ = Http.serve(listener, events, stop) }

let conn = try Net.dial(Net.address(listener))
try conn.writeText("GET /events HTTP/1.0\r\n\r\n")
println(try conn.readLine())
while (try conn.readLine()) != "" {} // the rest of the headers
for n in Iter.range(1, 4) {
  println(try conn.readLine())
  _ = try conn.readLine() // the empty line that ends an event
  read.send(true)
}
// The stream has ended, so this read gives null.
println(try conn.readLine())
try conn.close()
stop.cancel()
```

```text
HTTP/1.0 200 OK
data: tick 1
data: tick 2
data: tick 3
null
```

A proxy passes the upstream body on as `bytes`, unchanged:

```ant
let back = try Net.listen("127.0.0.1:0")
let front = try Net.listen("127.0.0.1:0")
let upstream = "http://${Net.address(back)}"
let stop = Context.new()

func origin(req: Http.Request): Http.Reply {
  Http.Reply{ status: 200, headers: Map{}, body: "origin saw ${req.method} ${req.path}" }
}

func proxy(req: Http.Request): Http.Reply {
  let reply = Http.request(req.method, "${upstream}${req.path}", req.bytes)
  if reply is Err {
    return Http.Reply{ status: 502, headers: Map{}, body: reply.error.message }
  }
  Http.Reply{ status: reply.value.status, headers: Map{}, body: reply.value.bytes }
}

go { _ = Http.serve(back, origin, stop) }
go { _ = Http.serve(front, proxy, stop) }
println((try Http.get("http://${Net.address(front)}/a/b")).text())
stop.cancel()
```

```text
origin saw GET /a/b
```

## Properties and relations

A request body arrives once, as received, in `bytes`, and `text()` decodes it. `Content-Length` is
the reply body's length in bytes:

```ant
let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
go {
  _ = Http.serve(listener, { Http.Reply{ status: 200, headers: Map{}, body: x.text() } }, stop)
}
let reply = try Http.post("http://${Net.address(listener)}/", "naïve")
assert(reply.text() == "naïve")
assert(reply.bytes == "naïve".toBytes())
assert(reply.headers["Content-Length"] == "${reply.bytes.length()}")
stop.cancel()
```

`Http.serve` closes its listener when it returns, so a listener cannot be served twice:

```ant
let listener = try Net.listen("127.0.0.1:0")
let stop = Context.new()
stop.cancel()
assert(Http.serve(listener, { Http.Reply{ status: 204, headers: Map{}, body: "" } }, stop).isOk())
println(Http.serve(listener, { Http.Reply{ status: 204, headers: Map{}, body: "" } }))
```

```text
Err{ error: Error{ message: "the listener is closed", kind: null } }
```

## Possible issues

A panic in a handler does not stop the server. The panic is reported on standard error, the client
gets status 500 with an empty body, and the next request is served as usual:

```ant
func handle(req: Http.Request): Http.Reply {
  if req.path == "/crash" { panic("handler bug") }
  Http.Reply{ status: 200, headers: Map{}, body: "fine" }
}

let listener = try Net.listen("127.0.0.1:0")
let base = "http://${Net.address(listener)}"
let stop = Context.new()
go { _ = Http.serve(listener, handle, stop) }
let crashed = try Http.get("${base}/crash")
println("${crashed.status} '${crashed.text()}'")
println((try Http.get("${base}/")).text())
stop.cancel()
```

```text
500 ''
fine
```

A reply status outside 200 to 599 panics in the handler's goroutine, so the client gets 500 as well.
Two header names that differ only in case name one header and panic the same way:

```ant
func handle(req: Http.Request): Http.Reply {
  if req.path == "/continue" {
    return Http.Reply{ status: 100, headers: Map{}, body: "" }
  }
  Http.Reply{ status: 200, headers: Map{ "X-Id": "1", "x-id": "2" }, body: "" }
}

let listener = try Net.listen("127.0.0.1:0")
let base = "http://${Net.address(listener)}"
let stop = Context.new()
go { _ = Http.serve(listener, handle, stop) }
println((try Http.get("${base}/continue")).status)
println((try Http.get("${base}/twice")).status)
stop.cancel()
```

```text
500
500
```

Closing the listener while `Http.serve` uses it is `Err`, not `Ok`. Cancel a context to stop a
server cleanly:

```ant
let listener = try Net.listen("127.0.0.1:0")
let served: Channel[Result[void, Error]] = Channel.new(1)
go { served.send(Http.serve(listener, { Http.Reply{ status: 204, headers: Map{}, body: "" } })) }
Time.sleep(50ms)
listener.close()
println(served.receive())
```

```text
Err{ error: Error{ message: "the listener is closed", kind: null } }
```

A timeout that is zero or negative, or that has years, months, or weeks, is `Err` before anything is
served, and so is a negative `maxBody`. The message names the argument. What sets no bound is
`null`:

```ant
let listener = try Net.listen("127.0.0.1:0")
println(Http.serve(listener, { Http.Reply{ status: 204, headers: Map{}, body: "" } }, readTimeout: 0s))
```

```text
Err{ error: Error{ message: "readTimeout: the timeout is zero or negative", kind: null } }
```

A stream that has no end holds the server's shutdown: `Http.serve` waits five seconds for it, and
then closes the connection. Close the stream's source when `ctx` is done, and the server stops at
once. Here `Http.serve` returns within the two seconds the program waits, with the stream still open
when `stop` is cancelled:

```ant
let stop = Context.new()

func clock(req: Http.Request): Http.Reply {
  let pipe = Os.openPipe().unwrap()
  go {
    stop.wait()
    _ = pipe.write.close() // the end of the stream
  }
  Http.Reply{ status: 200, headers: Map{}, body: pipe.read }
}

let listener = try Net.listen("127.0.0.1:0")
let served: Channel[Result[void, Error]] = Channel.new(1)
go { served.send(Http.serve(listener, clock, stop)) }

let conn = try Net.dial(Net.address(listener))
try conn.writeText("GET / HTTP/1.1\r\nHost: x\r\n\r\n")
println(try conn.readLine())
stop.cancel()
println(served.receive(Context.new(timeout: 2s)))
```

```text
HTTP/1.1 200 OK
Ok{ value: void }
```

## See also

[Http.file](file.md), [Http.readBody](readBody.md), [Http.mimeType](mimeType.md),
[Http.get](get.md), [Http.post](post.md), [Http.request](request.md),
[Http.Request](types/Request.md), [Http.Reply](types/Reply.md), [Net.listen](../Net/listen.md),
[Net.address](../Net/address.md), [Os.interrupt](../Os/interrupt.md),
[Context.new](../Context/new.md), [Url.parseQuery](../Url/parseQuery.md)
