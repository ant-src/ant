<!-- status: draft -->
<!-- generated from internal/prelude/prelude.d.ant; ANT_DOCS_UPDATE=1 go test ./tests -run TestDocsReference rewrites it -->

# Http.mimeType

```ant signature
func Http.mimeType(path: string): string | null
```

Http.mimeType returns the media type for the extension of path, in any letter case, or null when the
table has none.

The table is fixed and the same on every host: Go's built-in one, plus .md, .otf, .ttf, .woff,
.woff2, and .webmanifest. A text type carries its charset.

<!-- end generated -->

## Details

- The lookup takes the extension of `path`, what [Path.ext](../Path/ext.md) returns, and ignores its
  letter case. The rest of the path is not looked at, and no file is read.
- The table is fixed, so the answer is the same on every machine. It holds the types a web server
  sends most: text, images, audio, video, fonts, and a few application types.
- `null` means the table has no entry, not that the file has no type. A server usually falls back to
  `application/octet-stream`. [Http.file](file.md) looks at the file's first bytes instead.

## Basic examples

`Http.mimeType(path)` gives the media type for a file name:

```ant
Http.mimeType("site.css") // "text/css; charset=utf-8"
Http.mimeType("logo.png") // "image/png"
Http.mimeType("app.js")   // "text/javascript; charset=utf-8"
```

An extension the table does not have gives `null`:

```ant
Http.mimeType("backup.tar") // null
Http.mimeType("Makefile")   // null
```

Set the `Content-Type` of a reply from the name of what it holds:

```ant
func asset(name: string, body: Bytes): Http.Reply {
  let kind = Http.mimeType(name) ?? "application/octet-stream"
  Http.Reply{ status: 200, headers: Map{ "Content-Type": kind }, body }
}

println(asset("photo.jpg", Bytes.new(3)).headers)
println(asset("notes", Bytes.new(3)).headers)
```

```text
Map{ "Content-Type": "image/jpeg" }
Map{ "Content-Type": "application/octet-stream" }
```

## Scope

The argument may be a name, a path, or an extension alone:

```ant
Http.mimeType("index.html")               // "text/html; charset=utf-8"
Http.mimeType("/var/www/docs/index.html") // "text/html; charset=utf-8"
Http.mimeType(".html")                    // "text/html; charset=utf-8"
```

Letter case does not matter:

```ant
Http.mimeType("PHOTO.JPG") // "image/jpeg"
Http.mimeType("Readme.Md") // "text/markdown; charset=utf-8"
```

Only the last extension counts:

```ant
Http.mimeType("site.tar.gz")     // "application/gzip"
Http.mimeType("app.min.js")      // "text/javascript; charset=utf-8"
Http.mimeType("archive.css.bak") // null
```

A text type carries its charset, and the other types carry none:

```ant
Http.mimeType("data.csv")  // "text/csv; charset=utf-8"
Http.mimeType("feed.xml")  // "text/xml; charset=utf-8"
Http.mimeType("data.json") // "application/json"
Http.mimeType("icon.svg")  // "image/svg+xml"
```

Fonts, media, and the files of a web app are in the table:

```ant
Http.mimeType("inter.woff2")      // "font/woff2"
Http.mimeType("intro.mp4")        // "video/mp4"
Http.mimeType("chime.mp3")        // "audio/mpeg"
Http.mimeType("engine.wasm")      // "application/wasm"
Http.mimeType("site.webmanifest") // "application/manifest+json"
Http.mimeType("favicon.ico")      // "image/vnd.microsoft.icon"
```

A name with no extension, a name that ends in a dot, and the empty string give `null`:

```ant
Http.mimeType("LICENSE") // null
Http.mimeType("draft.")  // null
Http.mimeType("")        // null
```

## Applications

Count the files of a directory by type:

<!-- test: file site/index.html
<h1>Home</h1>
-->

<!-- test: file site/about.html
<h1>About</h1>
-->

<!-- test: file site/site.css
body {}
-->

<!-- test: file site/LICENSE
MIT
-->

```ant
let names = try File.list("site")
let kinds = names.countBy({ Http.mimeType(x) ?? "unknown" })
for kind in kinds.keys().sort() {
  println("${kinds[kind]} ${kind}")
}
```

```text
1 text/css; charset=utf-8
2 text/html; charset=utf-8
1 unknown
```

Accept an upload only when its name says it is an image:

```ant
func isImage(name: string): bool {
  (Http.mimeType(name) ?? "").startsWith("image/")
}

println(["cat.png", "cat.webp", "cat.pdf", "cat"].filter(isImage))
```

```text
["cat.png", "cat.webp"]
```

## Properties and relations

The answer depends on the extension alone, so it is that of `Path.ext(path)`:

```ant
for path in ["a/b/site.css", "photo.JPEG", "notes", ".env"] {
  assert(Http.mimeType(path) == Http.mimeType(Path.ext(path)))
}
```

[Http.file](file.md) sends the same type for a file whose extension the table has:

<!-- test: file public/site.css
body {}
-->

```ant
let req = Http.Request{ method: "HEAD", path: "/site.css", query: "", headers: Map{}, bytes: Bytes.new(), remote: "" }
assert(Http.file(req, "public").headers["Content-Type"] == Http.mimeType("site.css"))
```

## Possible issues

The name decides, not the content. A file named `.png` that holds text is still `image/png`:

```ant
Http.mimeType("not-really.png") // "image/png"
```

The result is `string | null`, so it cannot go where a string is needed until the `null` is handled:

```ant
let kind: string = Http.mimeType("notes") // error: cannot use string | null where string is expected
```

Give a fallback with `??`:

```ant
let kind: string = Http.mimeType("notes") ?? "text/plain; charset=utf-8"
println(Http.Reply{ status: 200, headers: Map{ "Content-Type": kind }, body: "" })
```

```text
Http.Reply{ status: 200, headers: Map{ "Content-Type": "text/plain; charset=utf-8" }, body: "", cookies: [] }
```

## See also

[Http.file](file.md) · [Http.Reply](types/Reply.md) · [Http.serve](serve.md) ·
[Path.ext](../Path/ext.md)
