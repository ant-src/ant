<!-- status: draft -->

# ant/image

`ant/image` reads and writes pictures: it decodes and encodes PNG, JPEG, and GIF, and resizes,
crops, and draws images. It is a [built-in package](../../guide/packages.md#built-in-packages), part
of the `ant` command, so a program imports it and nothing is fetched.

```ant
import "ant/image@1" { Image, Color }

let img = Image.new(3, 2, Color{ r: 255, g: 255, b: 255 })
img.set(1, 0, Color{ r: 255, g: 0, b: 0 })

println(img.at(1, 0))
println("${img.width}×${img.height}, ${img.pixels.length()} bytes")
```

```text
Color{ r: 255, g: 0, b: 0, a: 255 }
3×2, 24 bytes
```

## Importing the package

A script with no project file pins the version in the `import`, as above: `ant/image@1`.

A project adds the package to its `ant.json` with [`ant add`](../../tools/add.md), and every file of
the project imports it by its name, which is its path:

```sh
ant add ant/image
```

```json [gallery/ant.json]
{
  "dependencies": {
    "ant/image": "ant/image@1"
  }
}
```

<!-- test: cmd ant run gallery/main.ant -->

```ant [gallery/main.ant]
import "ant/image" { Image }

let img = Image.new(640, 480)
println(img.resize(64, 48).pixels.length())
```

```text
12288
```

The version is one number. A release of Ant only adds to version 1: a change that would break a
program is the next version, `ant/image@2`, and `ant` then carries both.

## Types

| Type                                | Is                                                                 |
| ----------------------------------- | ------------------------------------------------------------------ |
| `Image`                             | A picture: `{ width: int, height: int, pixels: Bytes }`            |
| `Color`                             | One pixel: `{ r: int, g: int, b: int, a: int = 255 }`, 0 to 255    |
| `Info`                              | A file's header: `{ format: string, width: int, height: int }`     |
| `Filter`                            | How `resize` computes a pixel: `Nearest \| Bilinear \| CatmullRom` |
| `Nearest`, `Bilinear`, `CatmullRom` | The filters, each an empty record                                  |

## Functions

| Function                            | Does                                                       |
| ----------------------------------- | ---------------------------------------------------------- |
| `Image.new(width, height, fill)`    | Makes an image of one color, transparent by default        |
| `Image.info(bytes)`                 | Reads the format and the size of a file, without decoding  |
| `Image.decode(bytes)`               | Decodes a PNG, a JPEG, or a GIF                            |
| `img.toPng()`                       | Encodes as PNG, which loses nothing                        |
| `img.toJpeg(quality)`               | Encodes as JPEG, at a quality from 1 to 100, 75 by default |
| `img.toGif()`                       | Encodes as GIF, in 256 colors                              |
| `img.at(x, y)`                      | Returns the color of a pixel                               |
| `img.set(x, y, c)`                  | Stores a color in a pixel                                  |
| `img.crop(x, y, width, height)`     | Returns a rectangle of the image as a new image            |
| `img.resize(width, height, filter)` | Returns the image scaled to a new size                     |
| `dst.draw(src, x, y)`               | Draws `src` over `dst`, blending by the alpha of `src`     |

[`ant doc ant/image`](../../tools/doc.md) prints every declaration, and
`ant doc ant/image Image.resize` one of them with its comment.

## Details

- An image is a plain record. `pixels` holds four bytes for each pixel, red, green, blue, and alpha,
  row by row from the top left. The pixel at `x`, `y` starts at byte `(y * width + x) * 4`.
- The colors are not premultiplied by alpha. A pixel with alpha 0 is invisible, whatever color it
  holds.
- `decode`, `info`, and the three encoders return a [`Result`](../../lib/Result/index.md). The
  message of an `Err` is Go's, such as `image: unknown format`.
- `crop` and `resize` return new images. `set` and `draw` change the image in place. No other
  function changes its argument.
- Every function panics when its image is malformed: when `pixels` does not hold
  `width * height * 4` bytes.
- The package does what Go's `image` packages do. A file that Go decodes, it decodes, and an encoder
  writes the bytes that Go's encoder writes.

## Basic examples

Write an image to a file, and read it back:

```ant
import "ant/image@1" { Image, Color }

let sky = Image.new(64, 48, Color{ r: 30, g: 144, b: 255 })
try File.writeBytes("sky.png", try sky.toPng())

let bytes = try File.readBytes("sky.png")
println(try Image.info(bytes))

let img = try Image.decode(bytes)
println(img.at(10, 10))
```

```text
Info{ format: "png", width: 64, height: 48 }
Color{ r: 30, g: 144, b: 255, a: 255 }
```

Make a thumbnail that keeps the proportions of the picture:

```ant
import "ant/image@1" { Image, Color }

func thumbnail(img: Image, width: int): Image {
  img.resize(width, img.height * width / img.width)
}

let photo = Image.new(1600, 1200, Color{ r: 200, g: 180, b: 160 })
let small = thumbnail(photo, 320)
println("${small.width}×${small.height}")

let jpeg = try small.toJpeg(quality: 85)
println(try Image.info(jpeg))
```

```text
320×240
Info{ format: "jpeg", width: 320, height: 240 }
```

## Scope

### Formats

`Image.decode` tells the three formats apart by the first bytes of the data, not by a file name.
`Image.info` reads the same header and decodes nothing:

```ant
import "ant/image@1" { Image, Color }

let img = Image.new(8, 4, Color{ r: 0, g: 128, b: 0 })
let files = [try img.toPng(), try img.toJpeg(), try img.toGif()]
for bytes in files {
  let info = try Image.info(bytes)
  println("${info.format} ${info.width}×${info.height}")
}
```

```text
png 8×4
jpeg 8×4
gif 8×4
```

PNG keeps every pixel as it is. JPEG and GIF do not:

```ant
import "ant/image@1" { Image, Color }

let img = Image.new(8, 8, Color{ r: 200, g: 30, b: 90, a: 128 })
let png = try Image.decode(try img.toPng())
let jpeg = try Image.decode(try img.toJpeg())
println(png.pixels == img.pixels)
println(jpeg.at(0, 0).a)
```

```text
true
255
```

JPEG has no alpha: the encoder blends each pixel onto black first.

### Pixels as bytes

`pixels` is a [`Bytes`](../../lib/Bytes/index.md), so a loop over it changes a whole image without a
call for each pixel. This turns an image to shades of gray in place:

```ant
import "ant/image@1" { Image, Color }

func gray(img: Image): void {
  let px = img.pixels
  var i = 0
  while i < px.length() {
    let y = (int(px[i]) * 299 + int(px[i + 1]) * 587 + int(px[i + 2]) * 114) / 1000
    px[i] = byte(y)
    px[i + 1] = byte(y)
    px[i + 2] = byte(y)
    i += 4
  }
}

let img = Image.new(2, 1, Color{ r: 255, g: 0, b: 0 })
gray(img)
println(img.at(0, 0))
```

```text
Color{ r: 76, g: 76, b: 76, a: 255 }
```

### Transparency

`Image.new` without a color makes a transparent image, and a `Color` without `a` is opaque:

```ant
import "ant/image@1" { Image, Color }

println(Image.new(1, 1).at(0, 0))
println(Color{ r: 255, g: 200, b: 0 })
```

```text
Color{ r: 0, g: 0, b: 0, a: 0 }
Color{ r: 255, g: 200, b: 0, a: 255 }
```

`set` stores the four channels as you give them. `draw` blends: where `src` is opaque it replaces
the pixel of `dst`, and where it is transparent it leaves the pixel:

```ant
import "ant/image@1" { Image, Color }

let page = Image.new(3, 1, Color{ r: 255, g: 255, b: 255 })
let ink = Image.new(3, 1)
ink.set(0, 0, Color{ r: 255, g: 0, b: 0 })
ink.set(1, 0, Color{ r: 255, g: 0, b: 0, a: 128 })

page.draw(ink, 0, 0)
println(page.at(0, 0))
println(page.at(1, 0))
println(page.at(2, 0))
```

```text
Color{ r: 255, g: 0, b: 0, a: 255 }
Color{ r: 255, g: 127, b: 127, a: 255 }
Color{ r: 255, g: 255, b: 255, a: 255 }
```

### Cropping and drawing

`crop` copies a rectangle that lies inside the image. `draw` takes any position, and leaves out the
parts of `src` that fall outside `dst`:

```ant
import "ant/image@1" { Image, Color }

let board = Image.new(4, 4, Color{ r: 255, g: 255, b: 255 })
let tile = Image.new(2, 2, Color{ r: 0, g: 0, b: 0 })
board.draw(tile, -1, -1)
board.draw(tile, 3, 3)

let corner = board.crop(0, 0, 2, 2)
println(corner.at(0, 0))
println(corner.at(1, 1))
println(board.at(3, 3))
```

```text
Color{ r: 0, g: 0, b: 0, a: 255 }
Color{ r: 255, g: 255, b: 255, a: 255 }
Color{ r: 0, g: 0, b: 0, a: 255 }
```

A cropped image has pixels of its own, so a change to it leaves the image it came from as it was.

### Filters

`resize` takes a filter. `Nearest` copies the nearest pixel: it is fast, and blocky when it
enlarges. `Bilinear` weighs the pixels around each point, which is smoother. `CatmullRom`, the
default, is the slowest, and the sharpest when an image shrinks:

```ant
import "ant/image@1" { Image, Color, Nearest, Bilinear }

let img = Image.new(2, 1, Color{ r: 0, g: 0, b: 0 })
img.set(1, 0, Color{ r: 255, g: 255, b: 255 })

func row(img: Image): Array[int] {
  Array.range(0, img.width).map({ img.at(x, 0).r })
}

println(row(img.resize(4, 1, Nearest{})))
println(row(img.resize(4, 1, Bilinear{})))
println(row(img.resize(4, 1)))
```

```text
[0, 0, 255, 255]
[0, 64, 191, 255]
[0, 53, 202, 255]
```

## Named arguments

`quality` sets how much a JPEG keeps, from 1 to 100. A lower quality gives a smaller file:

```ant
import "ant/image@1" { Image, Color }

let img = Image.new(64, 64, Color{ r: 240, g: 240, b: 240 })
for i in Array.range(0, 64) {
  img.set(i, i, Color{ r: 200, g: 0, b: 0 })
}

let small = try img.toJpeg(quality: 30)
let large = try img.toJpeg(quality: 95)
println(small.length() < large.length())
```

```text
true
```

`fill` is the color of a new image, and `filter` the way `resize` computes a pixel:

```ant
import "ant/image@1" { Image, Color, Nearest }

let img = Image.new(2, 2, fill: Color{ r: 9, g: 9, b: 9 })
println(img.resize(4, 4, filter: Nearest{}).at(3, 3))
```

```text
Color{ r: 9, g: 9, b: 9, a: 255 }
```

## Applications

### Checking a file before decoding it

A file of a few bytes can declare a huge picture, and `decode` allocates every pixel of it. Read the
size with `Image.info` first when the data comes from someone else:

```ant
import "ant/image@1" { Image, Color }

func load(bytes: Bytes): Result[Image, Error] {
  let info = try Image.info(bytes)
  if info.width * info.height > 50_000_000 {
    return Result.err(Error{ message: "${info.format} of ${info.width}×${info.height} is too large" })
  }
  Image.decode(bytes)
}

let upload = try Image.new(32, 32, Color{ r: 1, g: 2, b: 3 }).toPng()
println(Result.isOk(load(upload)))
println(load(String.toBytes("not a picture")))
```

```text
true
Err{ error: Error{ message: "image: unknown format", kind: null } }
```

### Putting a picture on a background

JPEG has no alpha. To save a picture with transparent parts as a JPEG, draw it on a background
first:

```ant
import "ant/image@1" { Image, Color }

func flatten(img: Image, background: Color): Image {
  let out = Image.new(img.width, img.height, background)
  out.draw(img, 0, 0)
  out
}

let logo = Image.new(16, 16)
logo.set(8, 8, Color{ r: 0, g: 0, b: 255 })

let flat = flatten(logo, Color{ r: 255, g: 255, b: 255 })
println(flat.at(0, 0))
println(flat.at(8, 8))
println(Result.isOk(flat.toJpeg()))
```

```text
Color{ r: 255, g: 255, b: 255, a: 255 }
Color{ r: 0, g: 0, b: 255, a: 255 }
true
```

### A frame and a mark

```ant
import "ant/image@1" { Image, Color }

let photo = Image.new(120, 80, Color{ r: 90, g: 140, b: 60 })
let mark = Image.new(16, 16, Color{ r: 255, g: 255, b: 255, a: 128 })

let framed = Image.new(photo.width + 20, photo.height + 20, Color{ r: 255, g: 255, b: 255 })
framed.draw(photo, 10, 10)
framed.draw(mark, framed.width - 30, framed.height - 30)

println("${framed.width}×${framed.height}")
println(framed.at(0, 0))
println(framed.at(10, 10))
println(framed.at(framed.width - 20, framed.height - 20))
```

```text
140×100
Color{ r: 255, g: 255, b: 255, a: 255 }
Color{ r: 90, g: 140, b: 60, a: 255 }
Color{ r: 173, g: 198, b: 158, a: 255 }
```

## Possible issues

### Data that is no picture

Bytes in none of the three formats, and a file cut short, are an `Err`, not a panic:

```ant
import "ant/image@1" { Image }

println(Image.decode(String.toBytes("<svg></svg>")))
println(Image.info(Bytes.new(0)))
```

```text
Err{ error: Error{ message: "image: unknown format", kind: null } }
Err{ error: Error{ message: "image: unknown format", kind: null } }
```

### A position outside the image

`at`, `set`, and `crop` panic outside the image. `draw` does not: it clips.

```ant
import "ant/image@1" { Image }

let img = Image.new(2, 2)
let c = img.at(2, 0) // panic: Image.at: 2, 0 is outside the image of 2×2 pixels
```

### A malformed image

The fields of an `Image` are yours to change, and `pixels` can grow. An image whose `pixels` no
longer fits its size is a mistake of the program, and every function panics on it:

```ant
import "ant/image@1" { Image }

let img = Image.new(2, 2)
img.pixels.push(byte(0))
let png = img.toPng()
// panic: Image.toPng: the image is malformed: its pixels hold 17 bytes, and 2×2 pixels are 16
```

### What an encoder cannot hold

An encoder returns an `Err` for a size its format has no room for. PNG cannot hold an image without
pixels, and JPEG and GIF no side of 65,536 pixels or more:

```ant
import "ant/image@1" { Image }

println(Image.new(0, 0).toPng())
```

```text
Err{ error: Error{ message: "png: invalid format: invalid image size: 0x0", kind: null } }
```

### What the package does not do

- A photo from a phone can come out on its side. The package does not read the EXIF orientation of a
  JPEG.
- An animated GIF decodes to its first frame.
- Color profiles and gamma are not applied.
- `resize` and `draw` blend as Go does, with premultiplied alpha, and round back to 8 bits. A pixel
  that is not opaque can differ by one from the exact value.

## See also

[Packages](../../guide/packages.md), [`Bytes`](../../lib/Bytes/index.md),
[`File.readBytes`](../../lib/File/readBytes.md), [`File.writeBytes`](../../lib/File/writeBytes.md),
[`ant add`](../../tools/add.md), [`ant doc`](../../tools/doc.md)
