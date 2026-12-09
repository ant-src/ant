// Package image is ant/image, the built-in package of Ant for raster images (spec/image.md): it
// decodes and encodes PNG, JPEG and GIF, and resizes, crops and draws, over Go's image packages
// and golang.org/x/image/draw. The ant command has it, and a host that embeds Ant gets it with
//
//	ant.Load(path, ant.WithPackage(image.Package))
//
// An image is a record of the program: a width, a height, and its pixels as Bytes, four to a
// pixel, not premultiplied. That is the layout of Go's image.NRGBA with no gap between rows, so
// every function works on the program's own bytes and copies nothing it does not return.
package image

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	goimage "image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"

	xdraw "golang.org/x/image/draw"

	"ant-lang.org"
	"ant-lang.org/value"
)

//go:embed image.d.ant
var declarations string

// Package is ant/image at version 0.
var Package = ant.Package{
	Path:       "ant/image",
	Version:    0,
	Signatures: declarations,
	Funcs: map[string]ant.HostFunc{
		"Image.new":    fn("Image.new", newImage),
		"Image.decode": fn("Image.decode", decode),
		"Image.info":   fn("Image.info", info),
		"Image.toPng":  fn("Image.toPng", toPng),
		"Image.toJpeg": fn("Image.toJpeg", toJpeg),
		"Image.toGif":  fn("Image.toGif", toGif),
		"Image.at":     fn("Image.at", at),
		"Image.set":    fn("Image.set", set),
		"Image.crop":   fn("Image.crop", crop),
		"Image.resize": fn("Image.resize", resize),
		"Image.draw":   fn("Image.draw", drawOver),
	},
}

// maxBytes is the most bytes the pixels of an image hold: what Bytes.new makes.
const maxBytes = math.MaxInt32

// A call is one call of a function of the package: the program it runs in, the function's name
// for its panics, and its arguments.
type call struct {
	rt   ant.Runtime
	who  string
	args []value.Value
}

// failure is a panic of the program that a function reports: a malformed image, or an argument
// that cannot be.
type failure struct{ msg string }

// fn makes a function of the package from its body, which reports a panic of the program with
// fail.
func fn(who string, body func(c *call) value.Value) ant.HostFunc {
	return func(rt ant.Runtime, args []value.Value) (v value.Value, err error) {
		defer func() {
			if r := recover(); r != nil {
				f, ok := r.(failure)
				if !ok {
					panic(r)
				}
				err = errors.New(f.msg)
			}
		}()
		return body(&call{rt: rt, who: who, args: args}), nil
	}
}

func (c *call) fail(format string, args ...any) {
	panic(failure{c.who + ": " + fmt.Sprintf(format, args...)})
}

// needs reports an argument of another kind than its parameter's, which only a program that
// was not checked passes, as the standard library reports one.
func (c *call) needs(what string, v value.Value) {
	panic(failure{fmt.Sprintf("%s needs %s, got %s", c.who, what, value.Describe(v))})
}

func (c *call) int(i int) int64 {
	n, ok := c.args[i].(int64)
	if !ok {
		c.needs("an int", c.args[i])
	}
	return n
}

func (c *call) bytes(i int) []byte {
	b, ok := c.args[i].(*value.Bytes)
	if !ok {
		c.needs("Bytes", c.args[i])
	}
	return b.View()
}

// record is the argument at i as a record of a type the package declares.
func (c *call) record(i int, name string) *value.Record {
	r, ok := c.args[i].(*value.Record)
	if !ok || r.Tag != c.tag(name) {
		c.needs(article(name), c.args[i])
	}
	return r
}

func article(name string) string {
	if name == "Image" {
		return "an Image"
	}
	return "a " + name
}

// tag is the tag of a record type of the package, as the running program has it.
func (c *call) tag(name string) *value.Tag {
	tag, ok := c.rt.Tag(name)
	if !ok {
		c.fail("the package has no type %s", name)
	}
	return tag
}

// pixels is an image as the functions work on it: its size, and its pixels, which are the
// program's own bytes.
type pixels struct {
	w, h int
	pix  []byte
}

// nrgba is the image as Go's, over the same bytes.
func (p pixels) nrgba() *goimage.NRGBA {
	return &goimage.NRGBA{Pix: p.pix, Stride: p.w * 4, Rect: goimage.Rect(0, 0, p.w, p.h)}
}

// rgba is an image whose every pixel is opaque as Go's premultiplied one, which is then the same
// bytes, for the functions of Go that are fast only for it.
func (p pixels) rgba() *goimage.RGBA {
	return &goimage.RGBA{Pix: p.pix, Stride: p.w * 4, Rect: goimage.Rect(0, 0, p.w, p.h)}
}

// opaque reports whether every pixel has alpha 255.
func (p pixels) opaque() bool {
	for i := 3; i < len(p.pix); i += 4 {
		if p.pix[i] != 0xff {
			return false
		}
	}
	return true
}

// image is the argument at i as an image. One whose pixels do not hold width × height × 4
// bytes, or with a negative side, is malformed, which is an error of the program.
func (c *call) image(i int) pixels {
	r := c.record(i, "Image")
	w, wok := r.Get(0).(int64)
	h, hok := r.Get(1).(int64)
	b, bok := r.Get(2).(*value.Bytes)
	if !wok || !hok || !bok {
		c.needs("an Image", c.args[i])
	}
	pix := b.View()
	switch {
	case w < 0 || h < 0:
		c.fail("the image is malformed: its size is %d×%d pixels", w, h)
	case w > maxBytes || h > maxBytes || w*h > maxBytes/4 || int(w*h*4) != len(pix):
		c.fail("the image is malformed: its pixels hold %d bytes, and %d×%d pixels are %s", len(pix), w, h, count(w, h))
	}
	return pixels{int(w), int(h), pix}
}

// count is the bytes of w×h pixels as a message says them, which may be more than an int holds.
func count(w, h int64) string {
	if w > maxBytes || h > maxBytes || w*h > maxBytes/4 {
		return fmt.Sprintf("more than %d", maxBytes)
	}
	return fmt.Sprint(w * h * 4)
}

// size is a width and a height that a function was given for a new image: neither is negative,
// and the pixels are not more than Bytes holds.
func (c *call) size(w, h int64) (int, int) {
	switch {
	case w < 0 || h < 0:
		c.fail("the size %d×%d has a negative side", w, h)
	case w > maxBytes || h > maxBytes || w*h > maxBytes/4:
		c.fail("an image of %d×%d pixels holds more than %d bytes", w, h, maxBytes)
	}
	return int(w), int(h)
}

// color is the argument at i as a color, each channel from 0 to 255.
func (c *call) color(i int) [4]byte {
	r := c.record(i, "Color")
	var out [4]byte
	for ch, name := range [4]string{"r", "g", "b", "a"} {
		n, ok := r.Get(ch).(int64)
		if !ok {
			c.needs("a Color", c.args[i])
		}
		if n < 0 || n > 255 {
			c.fail("the channel %s of the color is %d, outside 0 to 255", name, n)
		}
		out[ch] = byte(n)
	}
	return out
}

// result is an image as a record of the program, which takes the pixels over.
func (c *call) result(w, h int, pix []byte) value.Value {
	return value.NewRecord(c.tag("Image"), []value.Value{int64(w), int64(h), value.NewBytes(pix)})
}

func ok(v value.Value) value.Value { return value.Ok(v) }

// failed is the Err of a failure of data, with Go's message.
func failed(err error) value.Value { return value.Err(value.ErrorValue(err.Error())) }

func newImage(c *call) value.Value {
	w, h := c.size(c.int(0), c.int(1))
	fill := c.color(2)
	pix := make([]byte, w*h*4)
	if fill != [4]byte{} && len(pix) > 0 {
		copy(pix, fill[:])
		for n := 4; n < len(pix); n *= 2 {
			copy(pix[n:], pix[:n])
		}
	}
	return c.result(w, h, pix)
}

// The three formats, told apart by their first bytes, as Go's image.Decode tells them. The
// package reads these three whatever other formats the host has registered with Go.
type format struct {
	name   string
	magic  string // ? stands for any byte
	decode func(r *bytes.Reader) (goimage.Image, error)
	config func(r *bytes.Reader) (goimage.Config, error)
}

var formats = []format{
	{"png", "\x89PNG\r\n\x1a\n",
		func(r *bytes.Reader) (goimage.Image, error) { return png.Decode(r) },
		func(r *bytes.Reader) (goimage.Config, error) { return png.DecodeConfig(r) }},
	{"jpeg", "\xff\xd8",
		func(r *bytes.Reader) (goimage.Image, error) { return jpeg.Decode(r) },
		func(r *bytes.Reader) (goimage.Config, error) { return jpeg.DecodeConfig(r) }},
	{"gif", "GIF8?a",
		func(r *bytes.Reader) (goimage.Image, error) { return gif.Decode(r) },
		func(r *bytes.Reader) (goimage.Config, error) { return gif.DecodeConfig(r) }},
}

// sniff finds the format of encoded bytes, or reports Go's error for bytes of no format.
func sniff(data []byte) (*format, error) {
next:
	for i := range formats {
		f := &formats[i]
		if len(data) < len(f.magic) {
			continue
		}
		for j := 0; j < len(f.magic); j++ {
			if f.magic[j] != '?' && f.magic[j] != data[j] {
				continue next
			}
		}
		return f, nil
	}
	return nil, goimage.ErrFormat
}

func info(c *call) value.Value {
	data := c.bytes(0)
	f, err := sniff(data)
	if err != nil {
		return failed(err)
	}
	cfg, err := f.config(bytes.NewReader(data))
	if err != nil {
		return failed(err)
	}
	return ok(value.NewRecord(c.tag("Info"), []value.Value{f.name, int64(cfg.Width), int64(cfg.Height)}))
}

func decode(c *call) value.Value {
	data := c.bytes(0)
	f, err := sniff(data)
	if err != nil {
		return failed(err)
	}
	// The header first: a file of a few bytes can declare more pixels than Bytes holds, and
	// Go's decoder would allocate them all before it read a pixel.
	cfg, err := f.config(bytes.NewReader(data))
	if err != nil {
		return failed(err)
	}
	w, h := int64(cfg.Width), int64(cfg.Height)
	if w < 0 || h < 0 || w > maxBytes || h > maxBytes || w*h > maxBytes/4 {
		return failed(fmt.Errorf("image: too large: %dx%d pixels", w, h))
	}
	src, err := f.decode(bytes.NewReader(data))
	if err != nil {
		return failed(err)
	}
	out := pixels{int(w), int(h), make([]byte, w*h*4)}
	convert(out, src)
	return ok(c.result(out.w, out.h, out.pix))
}

// convert writes a decoded image into dst, which is transparent, in the one layout: each of the
// layouts Go's three decoders return, directly, and any other through Go's own conversion. The
// image lies at its own bounds in dst, which has the size of the header: the first frame of a
// GIF may cover only a part of it.
func convert(dst pixels, src goimage.Image) {
	r := src.Bounds().Intersect(goimage.Rect(0, 0, dst.w, dst.h))
	if r.Empty() {
		return
	}
	row := func(y int) []byte { return dst.pix[(y*dst.w+r.Min.X)*4 : (y*dst.w+r.Max.X)*4] }
	switch src := src.(type) {
	case *goimage.NRGBA:
		for y := r.Min.Y; y < r.Max.Y; y++ {
			i := src.PixOffset(r.Min.X, y)
			copy(row(y), src.Pix[i:i+r.Dx()*4])
		}
	case *goimage.NRGBA64:
		// the high byte of each channel
		for y := r.Min.Y; y < r.Max.Y; y++ {
			s, d := src.Pix[src.PixOffset(r.Min.X, y):], row(y)
			for i := range d {
				d[i] = s[i*2]
			}
		}
	case *goimage.Paletted:
		// the colors of the palette as they are written, the transparent index alpha 0
		var lut [256][4]byte
		for i, col := range src.Palette {
			if i == len(lut) {
				break
			}
			n := color.NRGBAModel.Convert(col).(color.NRGBA)
			lut[i] = [4]byte{n.R, n.G, n.B, n.A}
		}
		for y := r.Min.Y; y < r.Max.Y; y++ {
			s, d := src.Pix[src.PixOffset(r.Min.X, y):], row(y)
			for x := 0; x < r.Dx(); x++ {
				copy(d[x*4:], lut[s[x]][:])
			}
		}
	case *goimage.Gray16:
		for y := r.Min.Y; y < r.Max.Y; y++ {
			s, d := src.Pix[src.PixOffset(r.Min.X, y):], row(y)
			for x := 0; x < r.Dx(); x++ {
				v := s[x*2]
				d[x*4], d[x*4+1], d[x*4+2], d[x*4+3] = v, v, v, 0xff
			}
		}
	case *goimage.RGBA64:
		if !src.Opaque() {
			draw.Draw(dst.nrgba(), r, src, r.Min, draw.Src)
			return
		}
		for y := r.Min.Y; y < r.Max.Y; y++ {
			s, d := src.Pix[src.PixOffset(r.Min.X, y):], row(y)
			for i := range d {
				d[i] = s[i*2]
			}
		}
	case *goimage.RGBA:
		if !src.Opaque() {
			draw.Draw(dst.nrgba(), r, src, r.Min, draw.Src)
			return
		}
		for y := r.Min.Y; y < r.Max.Y; y++ {
			i := src.PixOffset(r.Min.X, y)
			copy(row(y), src.Pix[i:i+r.Dx()*4])
		}
	case *goimage.Gray, *goimage.YCbCr, *goimage.CMYK:
		// Opaque, so Go's premultiplied layout holds the same bytes, and Go converts into it
		// with a loop of its own for each.
		draw.Draw(dst.rgba(), r, src, r.Min, draw.Src)
	default:
		draw.Draw(dst.nrgba(), r, src, r.Min, draw.Src)
	}
}

// encoded is the Ok of bytes an encoder wrote, which the program takes over.
func encoded(buf *bytes.Buffer) value.Value {
	b := buf.Bytes()
	if cap(b)-len(b) > len(b)/8 {
		return ok(value.CopyBytes(b)) // not the spare room a buffer grows with
	}
	return ok(value.NewBytes(b))
}

func toPng(c *call) value.Value {
	img := c.image(0)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img.nrgba()); err != nil {
		return failed(err)
	}
	return encoded(&buf)
}

func toJpeg(c *call) value.Value {
	img := c.image(0)
	quality := c.int(1)
	// Go takes a quality outside 1 to 100 as the nearest end.
	opts := &jpeg.Options{Quality: int(min(max(quality, 1), 100))}
	// Go's encoder converts an image of its premultiplied layout with a loop of its own, and any
	// other a pixel at a time. For an opaque image the two layouts hold the same bytes and the
	// same file is written.
	var src goimage.Image = img.nrgba()
	if img.opaque() {
		src = img.rgba()
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, opts); err != nil {
		return failed(err)
	}
	return encoded(&buf)
}

func toGif(c *call) value.Value {
	img := c.image(0)
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img.nrgba(), nil); err != nil {
		return failed(err)
	}
	return encoded(&buf)
}

// inside checks that x, y is a pixel of img and returns the index of its first byte.
func (c *call) inside(img pixels, x, y int64) int {
	if x < 0 || y < 0 || x >= int64(img.w) || y >= int64(img.h) {
		c.fail("%d, %d is outside the image of %d×%d pixels", x, y, img.w, img.h)
	}
	return (int(y)*img.w + int(x)) * 4
}

func at(c *call) value.Value {
	img := c.image(0)
	i := c.inside(img, c.int(1), c.int(2))
	p := img.pix[i : i+4]
	return value.NewRecord(c.tag("Color"), []value.Value{int64(p[0]), int64(p[1]), int64(p[2]), int64(p[3])})
}

func set(c *call) value.Value {
	img := c.image(0)
	i := c.inside(img, c.int(1), c.int(2))
	col := c.color(3)
	copy(img.pix[i:i+4], col[:])
	return nil
}

func crop(c *call) value.Value {
	img := c.image(0)
	x, y, w, h := c.int(1), c.int(2), c.int(3), c.int(4)
	if x < 0 || y < 0 || w < 0 || h < 0 || x > int64(img.w) || y > int64(img.h) || w > int64(img.w)-x || h > int64(img.h)-y {
		c.fail("the rectangle of %d×%d pixels at %d, %d is not inside the image of %d×%d pixels", w, h, x, y, img.w, img.h)
	}
	pix := make([]byte, w*h*4)
	for row := 0; row < int(h); row++ {
		from := ((int(y)+row)*img.w + int(x)) * 4
		copy(pix[row*int(w)*4:(row+1)*int(w)*4], img.pix[from:])
	}
	return c.result(int(w), int(h), pix)
}

// scalers are the filters of golang.org/x/image/draw, by the type of Filter that names each.
var scalers = []struct {
	name   string
	scaler xdraw.Scaler
}{
	{"CatmullRom", xdraw.CatmullRom},
	{"Bilinear", xdraw.BiLinear},
	{"Nearest", xdraw.NearestNeighbor},
}

func resize(c *call) value.Value {
	img := c.image(0)
	w, h := c.size(c.int(1), c.int(2))
	filter, isRecord := c.args[3].(*value.Record)
	var scaler xdraw.Scaler
	for _, s := range scalers {
		if isRecord && filter.Tag == c.tag(s.name) {
			scaler = s.scaler
		}
	}
	if scaler == nil {
		c.needs("a Filter", c.args[3])
	}
	// Go's scalers blend in premultiplied alpha and round the result back. Nothing is drawn
	// from or to an image without pixels.
	out := pixels{w, h, make([]byte, w*h*4)}
	if len(out.pix) > 0 && len(img.pix) > 0 {
		scaler.Scale(out.nrgba(), out.nrgba().Rect, img.nrgba(), img.nrgba().Rect, xdraw.Src, nil)
	}
	return c.result(w, h, out.pix)
}

func drawOver(c *call) value.Value {
	dst, src := c.image(0), c.image(1)
	x, y := c.int(2), c.int(3)
	// Only the part of src that falls on dst is read, so a place far outside is not an error.
	r := goimage.Rectangle{Max: goimage.Pt(src.w, src.h)}
	if x <= -int64(src.w) || y <= -int64(src.h) || x >= int64(dst.w) || y >= int64(dst.h) || r.Empty() {
		return nil
	}
	r = r.Add(goimage.Pt(int(x), int(y)))
	if overlap(dst.pix, src.pix) {
		// drawn as it was before the call
		src.pix = bytes.Clone(src.pix)
	}
	draw.Draw(dst.nrgba(), r, src.nrgba(), goimage.Point{}, draw.Over)
	return nil
}

// overlap reports whether two images share their pixels. The pixels of an image are the whole
// of a Bytes, so two that share memory start at the same byte.
func overlap(a, b []byte) bool {
	return len(a) > 0 && len(b) > 0 && &a[0] == &b[0]
}
