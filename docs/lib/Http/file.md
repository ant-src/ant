<!-- status: reviewed -->
<!-- generated from internal/prelude/prelude.d.ant; ANT_DOCS_UPDATE=1 go test ./tests -run TestDocsReference rewrites it -->

# Http.file

```ant signature
func Http.file(req: Http.Request, root: string, path: string | null = null, headers: Map[string, string] = Map{}): Http.Reply
```

Http.file returns the reply that answers req with a file under the directory root: the file at path,
or when path is null the file at req.path. It sends nothing, so a handler returns the reply, and a
test calls it without a server.

The file is opened through Go's os.Root, so neither ".." nor a symbolic link leaves root. A
directory is served by its index.html, and is never listed.

A file that is found gives status 200, with Content-Type, Content-Length, Last-Modified, and
Accept-Ranges, and a body that is a handle on the file, which [`Http.serve`](serve.md) streams. For
HEAD the body is empty. Content-Type is the one headers gives, else [`Http.mimeType`](mimeType.md)
of the name, else it is sniffed from the first 512 bytes.

headers are set on the reply first, and the file's own headers after them. An ETag there takes part
in If-Match, If-None-Match, and If-Range. Http.file makes no ETag of its own. Two names in headers
that differ only in case panic.

Conditions and ranges are those of Go's http.ServeContent: 304 or 412 for a condition, 206 for one
range, 416 for a range past the end. Two or more ranges give the whole file.

When the path comes from req, a directory without a trailing slash, a file with one, and a path that
ends in /index.html are answered with a 301. With path given there is no redirect.

A file that cannot be served is a reply and never an Err: 404 for a missing file, a path that leaves
root, and a missing root, 403 for a file that may not be read, and 500 for anything else.

<!-- end generated -->

## Details

- Of the request, `Http.file` reads `method`, `path`, `query`, and `headers`. A header name in the
  request may be in any letter case.
- The body of a 200 or 206 reply is a [File.Handle](../File/types/Handle.md) on the open file,
  except for `HEAD`, where it is the empty string. [Http.serve](serve.md) reads the handle a chunk
  at a time, so a large file is never held in memory. Outside a server, read it with
  [Http.readBody](readBody.md).
- The names in the reply's `headers` are in canonical form: each word starts upper case and goes on
  lower case. An `ETag` given in `headers` is held as `Etag`.
- `Http.file` answers every method as it answers `GET`, except that a reply to `HEAD` has no body,
  and that `If-Modified-Since` counts for `GET` and `HEAD` only.
- Every file under `root` can be asked for, files whose names begin with a dot too, so `root` holds
  only what is public.
- A file that cannot be served is a reply, not an `Err`: 404, 403, or 500, with a one-line body.

## Basic examples

`Http.file(req, root)` answers a request with the file that the request's path names under `root`.
The examples on this page serve the directory `public`, which holds `index.html`, `site.css`,
`docs/index.html`, `docs/guide.txt`, and `img/logo.svg`:

<!-- test: file public/index.html
<h1>Home</h1>
-->

<!-- test: file public/site.css
body { margin: 0 }
-->

<!-- test: file public/docs/index.html
<h1>Docs</h1>
-->

<!-- test: file public/docs/guide.txt
0123456789
-->

<!-- test: file public/img/logo.svg
<svg/>
-->

```ant
let listener = try Net.listen("127.0.0.1:0")
go { _ = Http.serve(listener, { Http.file(x, "public") }) }
let base = "http://${listener.address()}"

let css = try Http.get("${base}/site.css")
println("${css.status} ${css.headers["Content-Type"]}")
println(css.text())
println((try Http.get("${base}/")).text())
println((try Http.get("${base}/missing.css")).status)
```

```text
200 text/css; charset=utf-8
body { margin: 0 }

<h1>Home</h1>

404
```

`Http.file` needs no server. Give it a request and look at the reply. The body is a handle on the
file, which `Http.readBody` reads:

```ant
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}

let reply = Http.file(get("/site.css"), "public")
println(reply.status)
println(reply.headers["Content-Type"])
println(reply.headers["Content-Length"])
println(text(reply))
```

```text
200
text/css; charset=utf-8
19
body { margin: 0 }

```

The examples below build a request with `get` and read a reply's body with `text`.

## Scope

A directory is served by its `index.html`:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
println(text(Http.file(get("/docs/"), "public")))
```

```text
<h1>Docs</h1>

```

A directory without a trailing slash is redirected to the path with one, so that the page's relative
links work. The `Location` is relative and percent-encoded, and keeps the request's query:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
let req = Http.Request{ method: "GET", path: "/docs", query: "page=2", headers: Map{}, bytes: Bytes.new(), remote: "" }
let reply = Http.file(req, "public")
println("${reply.status} ${reply.headers["Location"]}")
```

```text
301 docs/?page=2
```

A path that ends in `/index.html` is redirected to its directory, and a file asked for with a
trailing slash to the path without it:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
println(Http.file(get("/docs/index.html"), "public").headers["Location"])
println(Http.file(get("/site.css/"), "public").headers["Location"])
```

```text
./
../site.css
```

A directory without an `index.html` is 404, as `public/img` is here. `Http.file` never lists a
directory:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
let reply = Http.file(get("/img/"), "public")
println(reply.status)
print(text(reply))
```

```text
404
404 page not found
```

A `HEAD` request gets the headers of a `GET` and an empty body:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
let req = Http.Request{ method: "HEAD", path: "/site.css", query: "", headers: Map{}, bytes: Bytes.new(), remote: "" }
let reply = Http.file(req, "public")
println("${reply.status} ${reply.headers["Content-Length"]} ${reply.body == ""}")
```

```text
200 19 true
```

The reply carries `Last-Modified`, the time the file was last written. A request that sends it back
in `If-Modified-Since` gets 304 with no body, which is how a browser checks its copy:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
let first = Http.file(get("/site.css"), "public")
let modified = first.headers["Last-Modified"] ?? ""
_ = Http.readBody(first)

let again = Http.file(get("/site.css", Map{ "If-Modified-Since": modified }), "public")
println("${again.status} ${again.body == ""}")
```

```text
304 true
```

A `Range` header asks for part of a file. The reply is 206, and its body reads only those bytes:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
let reply = Http.file(get("/docs/guide.txt", Map{ "Range": "bytes=2-5" }), "public")
println("${reply.status} ${reply.headers["Content-Range"]}")
println(text(reply))
```

```text
206 bytes 2-5/11
2345
```

A range that begins past the end of the file is 416:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
let reply = Http.file(get("/docs/guide.txt", Map{ "Range": "bytes=500-" }), "public")
println("${reply.status} ${reply.headers["Content-Range"]}")
```

```text
416 bytes */11
```

A file whose extension [Http.mimeType](mimeType.md) does not know gets its type from its first
bytes, and `application/octet-stream` when they say nothing:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
try File.write("public/notes", "Remember the milk.\n")
try File.write("public/page", "<!doctype html><title>Hi</title>\n")
try File.writeBytes("public/blob", Bytes.fromArray([0, 1, 2, 3]))

for path in ["/notes", "/page", "/blob"] {
  let reply = Http.file(get(path), "public")
  println("${path}: ${reply.headers["Content-Type"]}")
  _ = Http.readBody(reply)
}
```

```text
/notes: text/plain; charset=utf-8
/page: text/html; charset=utf-8
/blob: application/octet-stream
```

A path cannot climb out of `root`. `..` is resolved first, and never goes above the root:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
print(text(Http.file(get("/docs/../site.css"), "public")))
println(Http.file(get("/../../../etc/passwd"), "public").status)
```

```text
body { margin: 0 }
404
```

A symbolic link is followed while it stays under `root`. One that leads outside is 404, and so is
one whose target is an absolute path, even a path inside `root`:

<!-- test: file secret.txt
the password
-->

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
try File.symlink("site.css", "public/style")
try File.symlink("../secret.txt", "public/leak")

print(text(Http.file(get("/style"), "public")))
println(Http.file(get("/leak"), "public").status)
```

```text
body { margin: 0 }
404
```

The reply's `headers` hold the headers `Http.file` sets, in order of name:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
let reply = Http.file(get("/site.css"), "public")
println(reply.headers.keys())
_ = Http.readBody(reply)
```

```text
["Accept-Ranges", "Content-Length", "Content-Type", "Last-Modified"]
```

## Named arguments

### path

`path` names the file, in place of the request's path. Use it to serve a directory under a prefix of
the site:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
func handle(req: Http.Request): Http.Reply {
  if req.path.startsWith("/static/") {
    return Http.file(req, "public", path: req.path.trimPrefix("/static/"))
  }
  Http.Reply{ status: 200, headers: Map{}, body: "the app" }
}

println(text(handle(get("/static/site.css"))))
println(text(handle(get("/about"))))
```

```text
body { margin: 0 }

the app
```

With `path` given there is no redirect, since the handler decides which URL means which file. A
directory is still served by its `index.html`:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
print(text(Http.file(get("/anything"), "public", path: "docs")))
print(text(Http.file(get("/anything"), "public", path: "docs/index.html")))
```

```text
<h1>Docs</h1>
<h1>Docs</h1>
```

`path` cannot leave `root` either:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
println(text(Http.file(get("/"), "public", path: "../../site.css")))
```

```text
body { margin: 0 }

```

### headers

`headers` are set on the reply first. Use them for caching:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
let headers = Map{ "Cache-Control": "public, max-age=3600" }
let reply = Http.file(get("/site.css"), "public", headers: headers)
println(reply.headers["Cache-Control"])
_ = Http.readBody(reply)
```

```text
public, max-age=3600
```

The file's own `Content-Length`, `Last-Modified`, and `Accept-Ranges` replace any that `headers`
gives. A `Content-Type` in `headers` is kept:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
let headers = Map{ "Content-Type": "text/x-guide", "Content-Length": "1" }
let reply = Http.file(get("/docs/guide.txt"), "public", headers: headers)
println("${reply.headers["Content-Type"]} ${reply.headers["Content-Length"]}")
_ = Http.readBody(reply)
```

```text
text/x-guide 11
```

An `ETag` given in `headers` takes part in the conditions. A request whose `If-None-Match` names it
gets 304, and the 304 keeps the `ETag` and the `Cache-Control`:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
let headers = Map{ "ETag": "\"v7\"", "Cache-Control": "max-age=60" }
let fresh = Http.file(get("/site.css", Map{ "If-None-Match": "\"v7\"" }), "public", headers: headers)
println(fresh.status)
println(fresh.headers)

let stale = Http.file(get("/site.css", Map{ "If-None-Match": "\"v6\"" }), "public", headers: headers)
println(stale.status)
_ = Http.readBody(stale)
```

```text
304
Map{ "Cache-Control": "max-age=60", "Etag": "\"v7\"" }
200
```

A reply for a failure drops `Cache-Control`, `Content-Encoding`, `ETag`, and `Last-Modified`, so an
error is not cached as the file would be. A redirect drops them too:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
let headers = Map{ "Cache-Control": "public, max-age=3600", "X-Site": "docs" }
println(Http.file(get("/missing"), "public", headers: headers).headers)
```

```text
Map{ "Content-Type": "text/plain; charset=utf-8", "X-Content-Type-Options": "nosniff", "X-Site": "docs" }
```

## Applications

Serve an API and a directory of files from one handler:

```ant
func handle(req: Http.Request): Http.Reply {
  if req.path == "/api/time" {
    return Http.Reply{ status: 200, headers: Map{ "Content-Type": "application/json" }, body: "{\"hour\": 9}" }
  }
  Http.file(req, "public")
}

let listener = try Net.listen("127.0.0.1:0")
go { _ = Http.serve(listener, handle) }
let base = "http://${listener.address()}"

println((try Http.get("${base}/api/time")).text())
print((try Http.get("${base}/docs/")).text())
```

```text
{"hour": 9}
<h1>Docs</h1>
```

A single-page app answers every unknown path with its `index.html`, and lets the page route:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
func app(req: Http.Request): Http.Reply {
  let reply = Http.file(req, "public")
  if reply.status != 404 { return reply }
  Http.file(req, "public", path: "index.html")
}

print(text(app(get("/site.css"))))
print(text(app(get("/settings/profile"))))
```

```text
body { margin: 0 }
<h1>Home</h1>
```

Offer a file as a download, under a name of its own:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
func download(req: Http.Request): Http.Reply {
  let headers = Map{ "Content-Disposition": "attachment; filename=\"guide.txt\"" }
  Http.file(req, "public", path: "docs/guide.txt", headers: headers)
}

let reply = download(get("/download"))
println(reply.headers["Content-Disposition"])
print(text(reply))
```

```text
attachment; filename="guide.txt"
0123456789
```

Allow only `GET` and `HEAD`, since `Http.file` answers any method:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
func readOnly(req: Http.Request): Http.Reply {
  if req.method != "GET" && req.method != "HEAD" {
    return Http.Reply{ status: 405, headers: Map{ "Allow": "GET, HEAD" }, body: "" }
  }
  Http.file(req, "public")
}

let post = Http.Request{ method: "POST", path: "/site.css", query: "", headers: Map{}, bytes: Bytes.new(), remote: "" }
println(readOnly(post).status)
print(text(readOnly(get("/site.css"))))
```

```text
405
body { margin: 0 }
```

Test a handler's files without a server or a port:

<!-- test: cmd ant test site_test.ant -->

```ant [site_test.ant]
func get(path: string): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers: Map{}, bytes: Bytes.new(), remote: "" }
}

test "serves the stylesheet" {
  let reply = Http.file(get("/site.css"), "public")
  assert(reply.status == 200)
  assert(reply.headers["Content-Type"] == "text/css; charset=utf-8")
  assert(Http.readBody(reply).unwrap() == File.readBytes("public/site.css").unwrap())
}

test "a missing file is 404" {
  assert(Http.file(get("/nope.css"), "public").status == 404)
}
```

```text
ok    2 passed (0.00s)
```

## Properties and relations

The body of a reply to `GET` holds the bytes of the file, and its `Content-Length` is their count:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
let reply = Http.file(get("/site.css"), "public")
let length = reply.headers["Content-Length"]
let body = try Http.readBody(reply)
assert(body == try File.readBytes("public/site.css"))
assert(length == "${len(body)}")
```

A reply to `HEAD` has the headers of the reply to `GET`:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
let head = Http.Request{ method: "HEAD", path: "/site.css", query: "", headers: Map{}, bytes: Bytes.new(), remote: "" }
let whole = Http.file(get("/site.css"), "public")
assert(Http.file(head, "public").headers == whole.headers)
_ = Http.readBody(whole)
```

The `Content-Type` is [Http.mimeType](mimeType.md) of the file's name, when the table has it:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
for path in ["/site.css", "/docs/guide.txt"] {
  let reply = Http.file(get(path), "public")
  assert(reply.headers["Content-Type"] == Http.mimeType(path))
  _ = Http.readBody(reply)
}
```

## Possible issues

The body of a file's reply is a handle, not text, so comparing it with a string is always false.
Read it with [Http.readBody](readBody.md):

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
let reply = Http.file(get("/docs/guide.txt"), "public")
println(reply.body == "0123456789\n")
println(try Http.readBody(reply) == "0123456789\n".toBytes())
```

```text
false
true
```

A 200 or 206 reply holds the file open until it is sent. A handler that makes such a reply and
answers with another one closes the body. [File.close](../File/close.md) does that without reading
the file, once the body is narrowed to the handle, which is what is left after `string` and `Bytes`:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
func assetsOnly(req: Http.Request): Http.Reply {
  let reply = Http.file(req, "public")
  if reply.headers["Content-Type"] != "text/html; charset=utf-8" { return reply }
  let body = reply.body
  if !(body is string) && !(body is Bytes) {
    _ = body.close() // not sent: close the file
  }
  Http.Reply{ status: 404, headers: Map{}, body: "no pages here" }
}

print(text(assetsOnly(get("/site.css"))))
println(text(assetsOnly(get("/docs/"))))
```

```text
body { margin: 0 }
no pages here
```

Two names in `headers` that differ only in case name one header twice, and panic:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
let headers = Map{ "ETag": "\"v7\"", "etag": "\"v8\"" }
let reply = Http.file(get("/site.css"), "public", headers: headers)
// panic: Http.file: the headers "ETag" and "etag" differ only in case
```

The reply holds its header names in canonical form, so a header given as `ETag` is read back as
`Etag`:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
let reply = Http.file(get("/site.css"), "public", headers: Map{ "ETag": "\"v7\"" })
println(reply.headers["ETag"])
println(reply.headers["Etag"])
_ = Http.readBody(reply)
```

```text
null
"v7"
```

A `root` that does not exist is not an error: every reply is 404. Check the directory when the
program starts:

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
println(Http.file(get("/"), "no-such-directory").status)
println(File.exists("no-such-directory"))
```

```text
404
false
```

Files whose names begin with a dot are served like any other. Keep secrets out of `root`:

<!-- test: file public/.env
TOKEN=abc
-->

<!-- test: before
func get(path: string, headers: Map[string, string] = Map{}): Http.Request {
  Http.Request{ method: "GET", path, query: "", headers, bytes: Bytes.new(), remote: "" }
}

func text(reply: Http.Reply): string {
  String.fromBytesLossy(Http.readBody(reply).unwrap())
}
-->

```ant
print(text(Http.file(get("/.env"), "public")))
```

```text
TOKEN=abc
```

`Http.file` makes no `ETag`, and `Last-Modified` has whole seconds. A file that is written twice
within a second, or restored with an older time, can pass for unchanged, and a build that stamps
every file with one time gives every version of a file the same `Last-Modified`. Pass an `ETag` in
`headers` when the program knows a better one, such as a hash of the content. A file whose time is
the Unix epoch gets no `Last-Modified` at all.

## See also

[Http.serve](serve.md) · [Http.readBody](readBody.md) · [Http.mimeType](mimeType.md) ·
[Http.Reply](types/Reply.md) · [Http.Request](types/Request.md) · [File.open](../File/open.md) ·
[File.close](../File/close.md) · [File.readBytes](../File/readBytes.md) ·
[Path.join](../Path/join.md)
