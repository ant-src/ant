package image_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	goimage "image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	xdraw "golang.org/x/image/draw"

	"ant-lang.org"
	"ant-lang.org/builtin/image"
	"ant-lang.org/value"
)

// harness is a module that hands each function of the package to the tests, which call it from
// Go with values of their own.
const harness = `import "ant/image@0" { Image, Color, Info, Filter, Nearest, Bilinear, CatmullRom }

func make(width: int, height: int, pixels: Bytes): Image { Image{ width, height, pixels } }
func blank(width: int, height: int): Image { Image.new(width, height) }
func filled(width: int, height: int, r: int, g: int, b: int, a: int): Image { Image.new(width, height, Color{ r, g, b, a }) }
func decode(bytes: Bytes): Result[Image, Error] { Image.decode(bytes) }
func info(bytes: Bytes): Result[Info, Error] { Image.info(bytes) }
func toPng(img: Image): Result[Bytes, Error] { img.toPng() }
func toJpeg(img: Image, quality: int): Result[Bytes, Error] { img.toJpeg(quality) }
func toJpegDefault(img: Image): Result[Bytes, Error] { img.toJpeg() }
func toGif(img: Image): Result[Bytes, Error] { img.toGif() }
func at(img: Image, x: int, y: int): Array[int] {
  let c = img.at(x, y)
  [c.r, c.g, c.b, c.a]
}
func set(img: Image, x: int, y: int, r: int, g: int, b: int, a: int): void { img.set(x, y, Color{ r, g, b, a }) }
func crop(img: Image, x: int, y: int, width: int, height: int): Image { img.crop(x, y, width, height) }
func filter(name: string): Filter {
  if name == "Nearest" { return Nearest{} }
  if name == "Bilinear" { return Bilinear{} }
  CatmullRom{}
}
func resize(img: Image, width: int, height: int, name: string): Image { img.resize(width, height, filter(name)) }
func resizeDefault(img: Image, width: int, height: int): Image { img.resize(width, height) }
func draw(dst: Image, src: Image, x: int, y: int): void { dst.draw(src, x, y) }
`

// lib is the harness, started.
type lib struct {
	t  testing.TB
	in *ant.Instance
}

func start(t testing.TB) *lib {
	t.Helper()
	// The path is in no directory of the disk: beside a program here lies image.d.ant, which
	// would be read as a declaration file of its host (section 10, Declaration files).
	prog, err := ant.Load("harness/main.ant", ant.WithSource("harness/main.ant", harness), ant.WithPackage(image.Package))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range prog.Check() {
		t.Fatalf("check: %s:%d:%d: %s", d.Pos.Path, d.Pos.Line, d.Pos.Col, d.Message)
	}
	in, err := prog.Start(context.Background(), ant.WithStderr(&bytes.Buffer{}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(in.Close)
	return &lib{t, in}
}

// try calls a function of the harness and returns its value, or the panic of the program.
func (l *lib) try(name string, args ...value.Value) (value.Value, error) {
	l.t.Helper()
	f, ok := l.in.Func(name)
	if !ok {
		l.t.Fatalf("the harness has no %s", name)
	}
	return f.Call(args...)
}

func (l *lib) call(name string, args ...value.Value) value.Value {
	l.t.Helper()
	v, err := l.try(name, args...)
	if err != nil {
		l.t.Fatalf("%s: %v", name, err)
	}
	return v
}

// panics calls a function that has to panic, with a message that holds want.
func (l *lib) panics(want, name string, args ...value.Value) {
	l.t.Helper()
	_, err := l.try(name, args...)
	var pe *ant.PanicError
	if !errors.As(err, &pe) || !strings.Contains(pe.Message, want) {
		l.t.Errorf("%s: %v, want a panic with %q", name, err, want)
	}
}

// result splits a Result into its value and the message of its error.
func result(t testing.TB, v value.Value) (value.Value, string) {
	t.Helper()
	r := v.(*value.Record)
	if r.Tag.Name == "Ok" {
		return r.Get(0), ""
	}
	msg, _ := r.Get(0).(*value.Record).Field("message")
	return nil, msg.(string)
}

// pic is an image as the tests hold it.
type pic struct {
	w, h int
	pix  []byte
}

func (p pic) nrgba() *goimage.NRGBA {
	return &goimage.NRGBA{Pix: p.pix, Stride: p.w * 4, Rect: goimage.Rect(0, 0, p.w, p.h)}
}

func (p pic) clone() pic { return pic{p.w, p.h, bytes.Clone(p.pix)} }

// image makes the Image of the program over the test's own bytes.
func (l *lib) image(p pic) value.Value {
	l.t.Helper()
	return l.call("make", int64(p.w), int64(p.h), value.NewBytes(p.pix))
}

// pic reads an Image of the program, which has to be well formed.
func (l *lib) pic(v value.Value) pic {
	l.t.Helper()
	r := v.(*value.Record)
	if r.Tag.Name != "Image" {
		l.t.Fatalf("got %s, want an Image", r.Tag.Name)
	}
	p := pic{int(r.Get(0).(int64)), int(r.Get(1).(int64)), r.Get(2).(*value.Bytes).View()}
	if p.w < 0 || p.h < 0 || len(p.pix) != p.w*p.h*4 {
		l.t.Fatalf("a malformed image: %d×%d with %d bytes", p.w, p.h, len(p.pix))
	}
	return p
}

// random is an image of noise. With opaque, every alpha is 255; else alphas are of every kind,
// with runs of 0 and of 255 among them.
func random(r *rand.Rand, w, h int, opaque bool) pic {
	p := pic{w, h, make([]byte, w*h*4)}
	for i := 0; i < len(p.pix); i += 4 {
		p.pix[i], p.pix[i+1], p.pix[i+2] = byte(r.IntN(256)), byte(r.IntN(256)), byte(r.IntN(256))
		switch k := r.IntN(4); {
		case opaque || k == 0:
			p.pix[i+3] = 255
		case k == 1:
			p.pix[i+3] = 0
		default:
			p.pix[i+3] = byte(r.IntN(256))
		}
	}
	return p
}

func seeded(seed uint64) *rand.Rand { return rand.New(rand.NewPCG(seed, 1)) }

// TestDeclarations keeps the declaration file the same as the specification's.
func TestDeclarations(t *testing.T) {
	spec := os.Getenv("ANT_SPEC")
	if spec != "" {
		spec = filepath.Join(filepath.Dir(spec), "image.md")
	} else {
		spec = filepath.Join("..", "..", "..", "spec", "image.md")
	}
	data, err := os.ReadFile(spec)
	if err != nil {
		t.Skip("the specification is not checked out next to this repository; set ANT_SPEC")
	}
	m := regexp.MustCompile("(?s)\n```\n(//! .*?\n)```\n").FindSubmatch(data)
	if m == nil {
		t.Fatal("image.md has no block of declarations")
	}
	if string(m[1]) != image.Package.Signatures {
		t.Errorf("image.d.ant is not the declarations of image.md")
	}
}

// want is the pixel of a decoded image in the one layout, by the rule of image.md for each
// layout that Go's decoders return, read a pixel at a time.
func want(img goimage.Image, x, y int) [4]byte {
	switch img := img.(type) {
	case *goimage.NRGBA64:
		c := img.NRGBA64At(x, y)
		return [4]byte{byte(c.R >> 8), byte(c.G >> 8), byte(c.B >> 8), byte(c.A >> 8)}
	case *goimage.RGBA64:
		if c := img.RGBA64At(x, y); c.A == 0xffff {
			return [4]byte{byte(c.R >> 8), byte(c.G >> 8), byte(c.B >> 8), 0xff}
		}
	case *goimage.Gray16:
		v := byte(img.Gray16At(x, y).Y >> 8)
		return [4]byte{v, v, v, 0xff}
	case *goimage.Paletted:
		if c, ok := img.Palette[img.ColorIndexAt(x, y)].(color.NRGBA); ok {
			return [4]byte{c.R, c.G, c.B, c.A}
		}
	}
	c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
	return [4]byte{c.R, c.G, c.B, c.A}
}

// goFiles lists the image files of Go's own tests, which come with the toolchain.
func goFiles(t *testing.T) []string {
	t.Helper()
	out, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Skipf("go env GOROOT: %v", err)
	}
	root := filepath.Join(strings.TrimSpace(string(out)), "src", "image")
	var files []string
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.Contains(filepath.ToSlash(path), "/testdata/") {
			switch filepath.Ext(path) {
			case ".png", ".jpeg", ".jpg", ".gif":
				files = append(files, path)
			}
		}
		return nil
	})
	if len(files) < 50 {
		t.Skipf("%s holds %d image files: the toolchain came without its tests", root, len(files))
	}
	return files
}

// TestDecodeGoFiles decodes every image of Go's tests and compares each pixel with what Go
// decodes: a file that Go reads the package reads, to the same colors, and a file that Go
// refuses is an Err with Go's message.
func TestDecodeGoFiles(t *testing.T) {
	l := start(t)
	layouts := map[string]int{}
	refused := 0
	for _, file := range goFiles(t) {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(file)
		cfg, format, cfgErr := goimage.DecodeConfig(bytes.NewReader(data))
		img, _, err := goimage.Decode(bytes.NewReader(data))
		got, msg := result(t, l.call("decode", value.NewBytes(data)))
		gotInfo, infoMsg := result(t, l.call("info", value.NewBytes(data)))
		if cfgErr != nil {
			if infoMsg != cfgErr.Error() {
				t.Errorf("%s: info is %q, and Go says %q", name, infoMsg, cfgErr)
			}
		} else {
			r := gotInfo.(*value.Record)
			if r.Get(0) != format || r.Get(1) != int64(cfg.Width) || r.Get(2) != int64(cfg.Height) {
				t.Errorf("%s: info is %v, and Go says %s %d×%d", name, value.Render(r), format, cfg.Width, cfg.Height)
			}
		}
		if err != nil {
			refused++
			if msg != err.Error() {
				t.Errorf("%s: decode is %q, and Go says %q", name, msg, err)
			}
			continue
		}
		if msg != "" {
			t.Errorf("%s: decode is %q, and Go decodes it", name, msg)
			continue
		}
		p := l.pic(got)
		if p.w != cfg.Width || p.h != cfg.Height {
			t.Errorf("%s: %d×%d, and the header says %d×%d", name, p.w, p.h, cfg.Width, cfg.Height)
			continue
		}
		layouts[strings.TrimPrefix(strings.TrimPrefix(typeName(img), "*image."), "*")]++
		b := img.Bounds()
		bad := 0
		for y := 0; y < p.h && bad < 3; y++ {
			for x := 0; x < p.w && bad < 3; x++ {
				var w [4]byte // outside the frame: transparent
				if goimage.Pt(x, y).In(b) {
					w = want(img, x, y)
				}
				if g := [4]byte(p.pix[(y*p.w+x)*4:]); g != w {
					t.Errorf("%s (%s): pixel %d, %d is %v, want %v", name, typeName(img), x, y, g, w)
					bad++
				}
			}
		}
	}
	// The corpus has to reach every layout that the conversion tells apart.
	for _, layout := range []string{"NRGBA", "NRGBA64", "RGBA", "RGBA64", "Gray", "Gray16", "Paletted", "YCbCr", "CMYK"} {
		if layouts[layout] == 0 {
			t.Errorf("no file of Go's tests decodes to %s: %v", layout, layouts)
		}
	}
	if refused == 0 {
		t.Error("no file of Go's tests is refused")
	}
}

func typeName(img goimage.Image) string {
	switch img.(type) {
	case *goimage.NRGBA:
		return "*image.NRGBA"
	case *goimage.NRGBA64:
		return "*image.NRGBA64"
	case *goimage.RGBA:
		return "*image.RGBA"
	case *goimage.RGBA64:
		return "*image.RGBA64"
	case *goimage.Gray:
		return "*image.Gray"
	case *goimage.Gray16:
		return "*image.Gray16"
	case *goimage.Paletted:
		return "*image.Paletted"
	case *goimage.YCbCr:
		return "*image.YCbCr"
	case *goimage.CMYK:
		return "*image.CMYK"
	}
	return "another layout"
}

// TestDecodeLayouts decodes images that the tests encode, among them what Go's own files lack:
// a palette with entries of low alpha, 16 bits with alpha of every kind, and a GIF whose first
// frame covers a part of the image.
func TestDecodeLayouts(t *testing.T) {
	l := start(t)
	r := seeded(1)
	check := func(name string, data []byte) {
		t.Helper()
		img, _, err := goimage.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		cfg, _, _ := goimage.DecodeConfig(bytes.NewReader(data))
		got, msg := result(t, l.call("decode", value.NewBytes(data)))
		if msg != "" {
			t.Fatalf("%s: %s", name, msg)
		}
		p := l.pic(got)
		if p.w != cfg.Width || p.h != cfg.Height {
			t.Fatalf("%s: %d×%d, want %d×%d", name, p.w, p.h, cfg.Width, cfg.Height)
		}
		for y := 0; y < p.h; y++ {
			for x := 0; x < p.w; x++ {
				var w [4]byte
				if goimage.Pt(x, y).In(img.Bounds()) {
					w = want(img, x, y)
				}
				if g := [4]byte(p.pix[(y*p.w+x)*4:]); g != w {
					t.Fatalf("%s: pixel %d, %d is %v, want %v", name, x, y, g, w)
				}
			}
		}
	}
	pngOf := func(img goimage.Image) []byte {
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}

	// 8 bits with alpha: the bytes come back as they went in.
	src := random(r, 37, 23, false)
	data := pngOf(src.nrgba())
	check("nrgba", data)
	got, _ := result(t, l.call("decode", value.NewBytes(data)))
	if !bytes.Equal(l.pic(got).pix, src.pix) {
		t.Error("a PNG of 8 bits with alpha does not decode to the bytes that were encoded")
	}

	// 16 bits with alpha: the high byte of each channel, whatever the alpha.
	deep := goimage.NewNRGBA64(goimage.Rect(0, 0, 19, 11))
	for i := range deep.Pix {
		deep.Pix[i] = byte(r.IntN(256))
	}
	deep.SetNRGBA64(0, 0, color.NRGBA64{R: 0xffff, G: 0x8000, B: 0x00ff, A: 0x0001})
	deep.SetNRGBA64(1, 0, color.NRGBA64{R: 0x1234, G: 0xabcd, B: 0xff00, A: 0x00ff})
	check("nrgba64", pngOf(deep))
	got, _ = result(t, l.call("decode", value.NewBytes(pngOf(deep))))
	if px := l.pic(got).pix; [8]byte(px[:8]) != [8]byte{0xff, 0x80, 0x00, 0x00, 0x12, 0xab, 0xff, 0x00} {
		t.Errorf("16 bits: %v", px[:8])
	}

	// A palette with entries of low alpha, which Go's conversion would round.
	palette := color.Palette{color.NRGBA{200, 100, 50, 1}, color.NRGBA{255, 255, 255, 3}, color.NRGBA{1, 2, 3, 128}, color.NRGBA{9, 8, 7, 255}, color.NRGBA{77, 66, 55, 0}}
	paletted := goimage.NewPaletted(goimage.Rect(0, 0, 13, 7), palette)
	for i := range paletted.Pix {
		paletted.Pix[i] = byte(r.IntN(len(palette)))
	}
	paletted.Pix[0], paletted.Pix[1] = 0, 4
	check("paletted", pngOf(paletted))
	got, _ = result(t, l.call("decode", value.NewBytes(pngOf(paletted))))
	if px := l.pic(got).pix; [8]byte(px[:8]) != [8]byte{200, 100, 50, 1, 77, 66, 55, 0} {
		t.Errorf("palette: %v", px[:8])
	}

	for name, img := range map[string]goimage.Image{
		"gray":   &goimage.Gray{Pix: random(r, 8, 8, true).pix[:64], Stride: 8, Rect: goimage.Rect(0, 0, 8, 8)},
		"gray16": &goimage.Gray16{Pix: random(r, 8, 8, true).pix[:128], Stride: 16, Rect: goimage.Rect(0, 0, 8, 8)},
		"rgba":   &goimage.RGBA{Pix: random(r, 9, 5, true).pix, Stride: 36, Rect: goimage.Rect(0, 0, 9, 5)},
		"rgba64": opaque64(r, 9, 5),
	} {
		check(name, pngOf(img))
	}

	// JPEG, in color and in gray.
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, random(r, 33, 17, true).nrgba(), &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	check("jpeg", buf.Bytes())
	buf.Reset()
	if err := jpeg.Encode(&buf, &goimage.Gray{Pix: random(r, 8, 8, true).pix[:64], Stride: 8, Rect: goimage.Rect(0, 0, 8, 8)}, nil); err != nil {
		t.Fatal(err)
	}
	check("gray jpeg", buf.Bytes())

	// A GIF whose first frame covers a part of the image, with a transparent index: the rest of
	// the image is transparent, and only the first frame is read.
	frame := goimage.NewPaletted(goimage.Rect(3, 2, 9, 6), color.Palette{color.RGBA{}, color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}})
	for i := range frame.Pix {
		frame.Pix[i] = byte(i % 3)
	}
	second := goimage.NewPaletted(goimage.Rect(0, 0, 12, 8), frame.Palette)
	for i := range second.Pix {
		second.Pix[i] = 2
	}
	buf.Reset()
	err := gif.EncodeAll(&buf, &gif.GIF{Image: []*goimage.Paletted{frame, second}, Delay: []int{1, 1}, Config: goimage.Config{Width: 12, Height: 8, ColorModel: frame.Palette}})
	if err != nil {
		t.Fatal(err)
	}
	check("gif", buf.Bytes())
	got, _ = result(t, l.call("decode", value.NewBytes(buf.Bytes())))
	p := l.pic(got)
	if p.w != 12 || p.h != 8 || [4]byte(p.pix[:4]) != [4]byte{} || [4]byte(p.pix[(2*12+4)*4:]) != [4]byte{255, 0, 0, 255} || [4]byte(p.pix[(2*12+3)*4:]) != [4]byte{} {
		t.Errorf("gif: %d×%d, %v", p.w, p.h, p.pix[(2*12+3)*4:(2*12+6)*4])
	}
}

func opaque64(r *rand.Rand, w, h int) *goimage.RGBA64 {
	img := goimage.NewRGBA64(goimage.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 8 {
		for j := 0; j < 6; j++ {
			img.Pix[i+j] = byte(r.IntN(256))
		}
		img.Pix[i+6], img.Pix[i+7] = 0xff, 0xff
	}
	return img
}

// header is a PNG that declares an image of a size and holds no pixel.
func header(w, h uint32) []byte {
	var buf bytes.Buffer
	buf.WriteString("\x89PNG\r\n\x1a\n")
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], w)
	binary.BigEndian.PutUint32(ihdr[4:], h)
	ihdr[8], ihdr[9] = 8, 6 // 8 bits, with alpha
	binary.Write(&buf, binary.BigEndian, uint32(len(ihdr)))
	chunk := append([]byte("IHDR"), ihdr...)
	buf.Write(chunk)
	binary.Write(&buf, binary.BigEndian, crc32.ChecksumIEEE(chunk))
	return buf.Bytes()
}

// TestDecodeErrors has the failures of data as Err: bytes of no format, a file cut short, and an
// image too large to hold, which is refused from its header before anything is allocated.
func TestDecodeErrors(t *testing.T) {
	l := start(t)
	var whole bytes.Buffer
	png.Encode(&whole, random(seeded(2), 20, 20, false).nrgba())
	cases := []struct {
		name       string
		data       []byte
		info, want string
	}{
		{"empty", nil, "image: unknown format", "image: unknown format"},
		{"text", []byte("not an image at all"), "image: unknown format", "image: unknown format"},
		{"webp", []byte("RIFF\x00\x00\x00\x00WEBPVP8 "), "image: unknown format", "image: unknown format"},
		{"cut", whole.Bytes()[:whole.Len()/2], "", "png: "},
		{"header alone", header(4, 4), "", "unexpected EOF"},
		{"too large", header(60000, 60000), "", "image: too large: 60000x60000 pixels"},
		{"largest side", header(1<<31-1, 1), "", "image: too large: 2147483647x1 pixels"},
		{"jpeg cut", []byte("\xff\xd8\xff"), "unexpected EOF", "unexpected EOF"},
		{"gif cut", []byte("GIF89a"), "unexpected EOF", "unexpected EOF"},
	}
	for _, c := range cases {
		_, msg := result(t, l.call("decode", value.NewBytes(c.data)))
		if msg == "" || !strings.Contains(msg, c.want) {
			t.Errorf("%s: decode is %q, want %q", c.name, msg, c.want)
		}
		if _, msg := result(t, l.call("info", value.NewBytes(c.data))); (msg == "") != (c.info == "") || !strings.Contains(msg, c.info) {
			t.Errorf("%s: info is %q, want %q", c.name, msg, c.info)
		}
	}
	// The header of an image that is too large to decode still reads.
	v, _ := result(t, l.call("info", value.NewBytes(header(60000, 60000))))
	if got := value.Render(v); got != `Info{ format: "png", width: 60000, height: 60000 }` {
		t.Errorf("info: %s", got)
	}
	// 536,870,911 pixels are the most that Bytes holds: one more is too large.
	if _, msg := result(t, l.call("decode", value.NewBytes(header(536870912, 1)))); !strings.Contains(msg, "image: too large") {
		t.Errorf("one pixel too many: %q", msg)
	}
	if _, msg := result(t, l.call("decode", value.NewBytes(header(536870911, 1)))); strings.Contains(msg, "too large") {
		t.Errorf("the most pixels: %q", msg)
	}
}

// TestEncode writes each format as Go's encoder writes it for the same pixels, byte for byte,
// and reads a PNG back to the same bytes.
func TestEncode(t *testing.T) {
	l := start(t)
	r := seeded(3)
	encode := func(name string, p pic, args ...value.Value) []byte {
		t.Helper()
		v, msg := result(t, l.call(name, append([]value.Value{l.image(p)}, args...)...))
		if msg != "" {
			t.Fatalf("%s: %s", name, msg)
		}
		return v.(*value.Bytes).View()
	}
	for _, opaque := range []bool{true, false} {
		for _, size := range [][2]int{{1, 1}, {7, 3}, {16, 16}, {65, 33}} {
			p := random(r, size[0], size[1], opaque)
			if !opaque {
				p.pix[3] = 7 // noise could be opaque
			}
			before := bytes.Clone(p.pix)

			var buf bytes.Buffer
			png.Encode(&buf, p.clone().nrgba())
			data := encode("toPng", p)
			if !bytes.Equal(data, buf.Bytes()) {
				t.Errorf("toPng %v opaque=%v: not the bytes of Go's encoder", size, opaque)
			}
			// color type 2 has no alpha channel, and 6 has one
			if wantType := map[bool]byte{true: 2, false: 6}[opaque]; data[25] != wantType {
				t.Errorf("toPng %v opaque=%v: color type %d", size, opaque, data[25])
			}
			back, _ := result(t, l.call("decode", value.NewBytes(data)))
			if !bytes.Equal(l.pic(back).pix, before) {
				t.Errorf("toPng %v opaque=%v: the PNG does not decode to the same pixels", size, opaque)
			}

			for _, quality := range []int{1, 50, 75, 100} {
				buf.Reset()
				jpeg.Encode(&buf, p.clone().nrgba(), &jpeg.Options{Quality: quality})
				if !bytes.Equal(encode("toJpeg", p, int64(quality)), buf.Bytes()) {
					t.Errorf("toJpeg %v opaque=%v quality=%d: not the bytes of Go's encoder", size, opaque, quality)
				}
			}
			buf.Reset()
			jpeg.Encode(&buf, p.clone().nrgba(), nil)
			if !bytes.Equal(encode("toJpegDefault", p), buf.Bytes()) || !bytes.Equal(encode("toJpeg", p, int64(75)), buf.Bytes()) {
				t.Errorf("toJpeg %v opaque=%v: the default is not quality 75", size, opaque)
			}
			// a quality outside 1 to 100 is the nearest end
			if !bytes.Equal(encode("toJpeg", p, int64(-5)), encode("toJpeg", p, int64(1))) || !bytes.Equal(encode("toJpeg", p, int64(1000)), encode("toJpeg", p, int64(100))) {
				t.Errorf("toJpeg %v: a quality outside 1 to 100 is not the nearest end", size)
			}

			buf.Reset()
			gif.Encode(&buf, p.clone().nrgba(), nil)
			if !bytes.Equal(encode("toGif", p), buf.Bytes()) {
				t.Errorf("toGif %v opaque=%v: not the bytes of Go's encoder", size, opaque)
			}
			if !bytes.Equal(p.pix, before) {
				t.Errorf("an encoder changed the image")
			}
		}
	}

	// Go's errors for a size that a format cannot hold.
	empty := pic{0, 0, nil}
	wide := pic{65536, 1, make([]byte, 65536*4)}
	for _, c := range []struct {
		name string
		p    pic
		want string
	}{
		{"toPng", empty, "png: invalid format: invalid image size: 0x0"},
		{"toPng", pic{0, 5, nil}, "png: invalid format: invalid image size: 0x5"},
		{"toJpeg", wide, "jpeg: image is too large to encode"},
		{"toGif", wide, "gif: image is too large to encode"},
	} {
		args := []value.Value{l.image(c.p)}
		if c.name == "toJpeg" {
			args = append(args, int64(75))
		}
		if _, msg := result(t, l.call(c.name, args...)); msg != c.want {
			t.Errorf("%s of %d×%d: %q, want %q", c.name, c.p.w, c.p.h, msg, c.want)
		}
	}
	if _, msg := result(t, l.call("toPng", l.image(wide))); msg != "" {
		t.Errorf("toPng of a wide image: %s", msg)
	}
	// JPEG and GIF take an image without pixels, as Go's encoders do.
	for _, name := range []string{"toJpegDefault", "toGif"} {
		if _, msg := result(t, l.call(name, l.image(empty))); msg != "" {
			t.Errorf("%s of an empty image: %s", name, msg)
		}
	}
}

// TestPixels reads, writes, crops and makes images.
func TestPixels(t *testing.T) {
	l := start(t)
	p := random(seeded(4), 5, 4, false)
	img := l.image(p)
	for y := 0; y < p.h; y++ {
		for x := 0; x < p.w; x++ {
			got := l.call("at", img, int64(x), int64(y)).(*value.Array).Values()
			for ch := 0; ch < 4; ch++ {
				if got[ch] != int64(p.pix[(y*p.w+x)*4+ch]) {
					t.Fatalf("at %d, %d: %v", x, y, got)
				}
			}
		}
	}
	l.call("set", img, int64(3), int64(2), int64(1), int64(2), int64(3), int64(0))
	if got := [4]byte(p.pix[(2*5+3)*4:]); got != [4]byte{1, 2, 3, 0} {
		t.Errorf("set stores the four channels as given: %v", got)
	}
	for _, at := range [][2]int64{{-1, 0}, {0, -1}, {5, 0}, {0, 4}, {1 << 40, 0}} {
		l.panics("is outside the image of 5×4 pixels", "at", img, at[0], at[1])
		l.panics("is outside the image of 5×4 pixels", "set", img, at[0], at[1], int64(0), int64(0), int64(0), int64(0))
	}
	l.panics("Image.set: the channel g of the color is 256, outside 0 to 255", "set", img, int64(0), int64(0), int64(0), int64(256), int64(0), int64(0))
	l.panics("Image.set: the channel a of the color is -1, outside 0 to 255", "set", img, int64(0), int64(0), int64(0), int64(0), int64(0), int64(-1))

	// crop copies a rectangle that lies inside the image.
	c := l.pic(l.call("crop", img, int64(1), int64(2), int64(3), int64(2)))
	if c.w != 3 || c.h != 2 {
		t.Fatalf("crop: %d×%d", c.w, c.h)
	}
	for y := 0; y < 2; y++ {
		if !bytes.Equal(c.pix[y*12:(y+1)*12], p.pix[((y+2)*5+1)*4:((y+2)*5+4)*4]) {
			t.Errorf("crop: row %d", y)
		}
	}
	c.pix[0] ^= 0xff
	if c.pix[0] == p.pix[(2*5+1)*4] {
		t.Error("crop shares its pixels with the image")
	}
	if whole := l.pic(l.call("crop", img, int64(0), int64(0), int64(5), int64(4))); !bytes.Equal(whole.pix, p.pix) {
		t.Error("crop of the whole image")
	}
	if none := l.pic(l.call("crop", img, int64(5), int64(4), int64(0), int64(0))); none.w != 0 || none.h != 0 {
		t.Error("crop of no pixel at the far corner")
	}
	for _, r := range [][4]int64{{-1, 0, 1, 1}, {0, 0, 6, 1}, {0, 0, 1, 5}, {4, 0, 2, 1}, {0, 3, 1, 2}, {0, 0, -1, 1}, {6, 0, 0, 0}, {0, 0, 1 << 62, 1 << 62}} {
		l.panics("is not inside the image of 5×4 pixels", "crop", img, r[0], r[1], r[2], r[3])
	}

	// new: transparent by default, or of one color.
	if b := l.pic(l.call("blank", int64(3), int64(2))); b.w != 3 || b.h != 2 || !bytes.Equal(b.pix, make([]byte, 24)) {
		t.Errorf("new: %v", b)
	}
	f := l.pic(l.call("filled", int64(7), int64(3), int64(9), int64(8), int64(7), int64(6)))
	for i := 0; i < len(f.pix); i += 4 {
		if [4]byte(f.pix[i:]) != [4]byte{9, 8, 7, 6} {
			t.Fatalf("new with a color: %v at %d", f.pix[i:i+4], i)
		}
	}
	for _, size := range [][2]int64{{0, 0}, {0, 9}, {9, 0}} {
		if e := l.pic(l.call("filled", size[0], size[1], int64(1), int64(1), int64(1), int64(1))); len(e.pix) != 0 {
			t.Errorf("new %v", size)
		}
	}
	l.panics("Image.new: the size -1×2 has a negative side", "blank", int64(-1), int64(2))
	l.panics("Image.new: an image of 60000×60000 pixels holds more than 2147483647 bytes", "blank", int64(60000), int64(60000))
	l.panics("holds more than 2147483647 bytes", "blank", int64(1<<62), int64(1<<62))
	l.panics("holds more than 2147483647 bytes", "blank", int64(536870912), int64(1))
	l.panics("Image.new: the channel r of the color is 300, outside 0 to 255", "filled", int64(1), int64(1), int64(300), int64(0), int64(0), int64(0))
}

// TestMalformed has every function panic on an image whose pixels do not fit its size, before it
// does anything.
func TestMalformed(t *testing.T) {
	l := start(t)
	good := l.image(pic{2, 2, make([]byte, 16)})
	for _, c := range []struct {
		w, h, n int
		want    string
	}{
		{2, 2, 15, "its pixels hold 15 bytes, and 2×2 pixels are 16"},
		{2, 2, 17, "its pixels hold 17 bytes, and 2×2 pixels are 16"},
		{2, 2, 0, "its pixels hold 0 bytes, and 2×2 pixels are 16"},
		{0, 0, 4, "its pixels hold 4 bytes, and 0×0 pixels are 0"},
		{-2, -2, 16, "its size is -2×-2 pixels"},
		{-1, 1, 0, "its size is -1×1 pixels"},
		{1 << 40, 1 << 40, 16, "its pixels hold 16 bytes, and 1099511627776×1099511627776 pixels are more than 2147483647"},
	} {
		bad := l.call("make", int64(c.w), int64(c.h), value.NewBytes(make([]byte, c.n)))
		l.panics("Image.toPng: the image is malformed: "+c.want, "toPng", bad)
		l.panics("Image.toJpeg: the image is malformed: "+c.want, "toJpeg", bad, int64(75))
		l.panics("Image.toGif: the image is malformed: "+c.want, "toGif", bad)
		l.panics("Image.at: the image is malformed: "+c.want, "at", bad, int64(0), int64(0))
		l.panics("Image.set: the image is malformed: "+c.want, "set", bad, int64(0), int64(0), int64(0), int64(0), int64(0), int64(0))
		l.panics("Image.crop: the image is malformed: "+c.want, "crop", bad, int64(0), int64(0), int64(0), int64(0))
		l.panics("Image.resize: the image is malformed: "+c.want, "resize", bad, int64(1), int64(1), "Nearest")
		l.panics("Image.draw: the image is malformed: "+c.want, "draw", bad, good, int64(0), int64(0))
		l.panics("Image.draw: the image is malformed: "+c.want, "draw", good, bad, int64(0), int64(0))
	}
}

// TestResize scales as golang.org/x/image/draw does, with each filter, an image with alpha and
// an opaque one, which stays opaque.
func TestResize(t *testing.T) {
	l := start(t)
	r := seeded(5)
	scalers := map[string]xdraw.Scaler{"Nearest": xdraw.NearestNeighbor, "Bilinear": xdraw.BiLinear, "CatmullRom": xdraw.CatmullRom}
	for name, scaler := range scalers {
		for _, opaque := range []bool{true, false} {
			for _, sizes := range [][4]int{{16, 16, 8, 8}, {16, 16, 31, 5}, {9, 7, 64, 48}, {40, 30, 13, 11}, {5, 5, 5, 5}, {3, 200, 200, 3}, {1, 1, 7, 7}, {64, 64, 1, 1}} {
				src := random(r, sizes[0], sizes[1], opaque)
				before := bytes.Clone(src.pix)
				want := goimage.NewNRGBA(goimage.Rect(0, 0, sizes[2], sizes[3]))
				scaler.Scale(want, want.Rect, src.clone().nrgba(), goimage.Rect(0, 0, src.w, src.h), xdraw.Src, nil)
				got := l.pic(l.call("resize", l.image(src), int64(sizes[2]), int64(sizes[3]), name))
				if got.w != sizes[2] || got.h != sizes[3] || !bytes.Equal(got.pix, want.Pix) {
					t.Errorf("%s opaque=%v %v: not the pixels of Go's scaler", name, opaque, sizes)
				}
				if !bytes.Equal(src.pix, before) {
					t.Errorf("%s: resize changed its argument", name)
				}
				if opaque {
					for i := 3; i < len(got.pix); i += 4 {
						if got.pix[i] != 0xff {
							t.Errorf("%s %v: an opaque image scaled to a pixel of alpha %d", name, sizes, got.pix[i])
							break
						}
					}
				}
			}
		}
	}
	// The default filter is CatmullRom.
	src := random(r, 20, 20, false)
	a := l.pic(l.call("resizeDefault", l.image(src), int64(7), int64(9)))
	b := l.pic(l.call("resize", l.image(src), int64(7), int64(9), "CatmullRom"))
	if !bytes.Equal(a.pix, b.pix) {
		t.Error("the default filter is not CatmullRom")
	}
	// The color of a transparent pixel does not bleed into its neighbors: white with alpha 0
	// beside opaque black scales to shades of black.
	edge := pic{2, 1, []byte{255, 255, 255, 0, 0, 0, 0, 255}}
	for _, name := range []string{"Bilinear", "CatmullRom"} {
		out := l.pic(l.call("resize", l.image(edge), int64(8), int64(1), name))
		for i := 0; i < len(out.pix); i += 4 {
			if out.pix[i+3] != 0 && (out.pix[i] > 1 || out.pix[i+1] > 1 || out.pix[i+2] > 1) {
				t.Errorf("%s: white bled into pixel %d: %v", name, i/4, out.pix[i:i+4])
			}
		}
	}
	// A pixel that comes out with alpha 0 has no color, with the filter that copies pixels too.
	if out := l.pic(l.call("resize", l.image(pic{1, 1, []byte{9, 8, 7, 0}}), int64(2), int64(2), "Nearest")); !bytes.Equal(out.pix, make([]byte, 16)) {
		t.Errorf("a transparent pixel scaled: %v", out.pix)
	}
	// To or from no pixel.
	for _, size := range [][2]int64{{0, 0}, {0, 5}, {5, 0}} {
		if out := l.pic(l.call("resize", l.image(src), size[0], size[1], "Bilinear")); out.w != int(size[0]) || out.h != int(size[1]) {
			t.Errorf("resize to %v: %d×%d", size, out.w, out.h)
		}
	}
	if out := l.pic(l.call("resize", l.image(pic{0, 0, nil}), int64(3), int64(2), "CatmullRom")); out.w != 3 || out.h != 2 || !bytes.Equal(out.pix, make([]byte, 24)) {
		t.Errorf("resize of an empty image: %v", out)
	}
	l.panics("Image.resize: the size 4×-1 has a negative side", "resize", l.image(src), int64(4), int64(-1), "Nearest")
	l.panics("Image.resize: an image of 60000×60000 pixels holds more than 2147483647 bytes", "resize", l.image(src), int64(60000), int64(60000), "Nearest")
}

// TestDraw draws as Go's image/draw does with Over: at any place, the parts outside left out.
func TestDraw(t *testing.T) {
	l := start(t)
	r := seeded(6)
	for _, at := range [][2]int{{0, 0}, {3, 2}, {-4, -3}, {12, 9}, {-8, 0}, {0, -6}, {16, 0}, {0, 12}, {-100, -100}, {100, 100}, {15, 11}, {-7, -5}} {
		for _, opaque := range []bool{true, false} {
			dst, src := random(r, 16, 12, false), random(r, 8, 6, opaque)
			want := dst.clone()
			draw.Draw(want.nrgba(), goimage.Rect(at[0], at[1], at[0]+src.w, at[1]+src.h), src.clone().nrgba(), goimage.Point{}, draw.Over)
			srcBefore := bytes.Clone(src.pix)
			l.call("draw", l.image(dst), l.image(src), int64(at[0]), int64(at[1]))
			if !bytes.Equal(dst.pix, want.pix) {
				t.Errorf("draw at %v opaque=%v: not the pixels of Go's draw", at, opaque)
			}
			if !bytes.Equal(src.pix, srcBefore) {
				t.Errorf("draw changed src")
			}
		}
	}
	// Where src is opaque it replaces, and where it is transparent it leaves dst.
	dst := random(r, 4, 1, false)
	before := bytes.Clone(dst.pix)
	src := pic{4, 1, []byte{10, 20, 30, 255, 99, 99, 99, 0, 1, 2, 3, 255, 0, 0, 0, 0}}
	l.call("draw", l.image(dst), l.image(src), int64(0), int64(0))
	if [4]byte(dst.pix[0:]) != [4]byte{10, 20, 30, 255} || [4]byte(dst.pix[8:]) != [4]byte{1, 2, 3, 255} ||
		!bytes.Equal(dst.pix[4:8], before[4:8]) || !bytes.Equal(dst.pix[12:], before[12:]) {
		t.Errorf("draw: %v, was %v", dst.pix, before)
	}
	// Go blends in premultiplied alpha and rounds back, also under a transparent pixel of src:
	// a pixel of dst that is not opaque may move by one, and one of alpha 0 loses its color.
	low := pic{2, 1, []byte{100, 200, 50, 1, 50, 60, 70, 0}}
	l.call("draw", l.image(low), l.image(pic{2, 1, make([]byte, 8)}), int64(0), int64(0))
	for ch, was := range []byte{100, 200, 50} {
		if d := int(low.pix[ch]) - int(was); d < -1 || d > 1 {
			t.Errorf("a pixel of alpha 1 under a transparent one: %v", low.pix[:4])
		}
	}
	if low.pix[3] != 1 || [4]byte(low.pix[4:]) != [4]byte{} {
		t.Errorf("draw of a transparent image: %v", low.pix)
	}
	// A place far outside, which no int of Go holds on every machine.
	l.call("draw", l.image(dst), l.image(src), int64(1<<62), int64(-1<<62))

	// An image drawn onto itself is drawn as it was before the call.
	self := random(r, 10, 8, false)
	want := self.clone()
	draw.Draw(want.nrgba(), goimage.Rect(2, 1, 12, 9), self.clone().nrgba(), goimage.Point{}, draw.Over)
	img := l.image(self)
	l.call("draw", img, img, int64(2), int64(1))
	if !bytes.Equal(self.pix, want.pix) {
		t.Error("an image drawn onto itself is not drawn as it was before the call")
	}
	// So is one drawn onto an image that shares its pixels.
	shared := random(r, 10, 8, false)
	want = shared.clone()
	draw.Draw(want.nrgba(), goimage.Rect(-3, -2, 7, 6), shared.clone().nrgba(), goimage.Point{}, draw.Over)
	px := value.NewBytes(shared.pix)
	one := l.call("make", int64(10), int64(8), px)
	two := l.call("make", int64(10), int64(8), px)
	l.call("draw", one, two, int64(-3), int64(-2))
	if !bytes.Equal(shared.pix, want.pix) {
		t.Error("an image drawn onto one that shares its pixels is not drawn as it was before the call")
	}
}

// run runs a script that pins the package and returns what it printed, and its error.
func run(t *testing.T, src string, check bool) (string, error) {
	t.Helper()
	prog, err := ant.Load("program/main.ant", ant.WithSource("program/main.ant", src), ant.WithPackage(image.Package))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if check {
		for _, d := range prog.Check() {
			if d.Severity == "error" {
				t.Errorf("check: %d:%d: %s", d.Pos.Line, d.Pos.Col, d.Message)
			}
		}
	}
	var out bytes.Buffer
	err = prog.Run(context.Background(), ant.WithStdout(&out), ant.WithStderr(&bytes.Buffer{}))
	return out.String(), err
}

// TestProgram uses the package as a program does: the examples of image.md, in a host that
// gives the program no store of packages.
func TestProgram(t *testing.T) {
	dir := t.TempDir()
	photo := random(seeded(7), 64, 48, true)
	var buf bytes.Buffer
	jpeg.Encode(&buf, photo.nrgba(), nil)
	os.WriteFile(filepath.Join(dir, "photo.jpg"), buf.Bytes(), 0o644)
	buf.Reset()
	png.Encode(&buf, random(seeded(8), 32, 32, false).nrgba())
	os.WriteFile(filepath.Join(dir, "logo.png"), buf.Bytes(), 0o644)

	src := `import "ant/image@0" { Image, Color, Info, Bilinear }

let dir = ` + "`" + dir + "`" + `

func load(bytes: Bytes): Result[Image, Error] {
  let info = try Image.info(bytes)
  if info.width * info.height > 50_000_000 {
    return Result.err(Error{ message: "${info.format} of ${info.width}×${info.height} is too large" })
  }
  Image.decode(bytes)
}

// gray turns img to shades of gray in place, by the weights of ITU-R BT.601.
func gray(img: Image): void {
  let px = img.pixels
  var i = 0
  while i < len(px) {
    let y = (int(px[i]) * 299 + int(px[i + 1]) * 587 + int(px[i + 2]) * 114) / 1000
    px[i] = byte(y)
    px[i + 1] = byte(y)
    px[i + 2] = byte(y)
    i += 4
  }
}

let photo = try load(try File.readBytes(Path.join([dir, "photo.jpg"])))
println("${photo.width}×${photo.height}, ${len(photo.pixels)} bytes")
let small = photo.resize(32, photo.height * 32 / photo.width)
println("${small.width}×${small.height}")
try File.writeBytes(Path.join([dir, "thumb.png"]), try small.toPng())
println(try Image.info(try File.readBytes(Path.join([dir, "thumb.png"]))))

let logo = try Image.decode(try File.readBytes(Path.join([dir, "logo.png"])))
let framed = Image.new(photo.width + 20, photo.height + 20, Color{ r: 255, g: 255, b: 255 })
framed.draw(photo, 10, 10)
framed.draw(logo.resize(16, 16, Bilinear{}), framed.width - 26, framed.height - 26)
println(framed.at(0, 0))
println(framed.at(10, 10) == photo.at(0, 0))
let jpg = try framed.toJpeg(quality: 90)
println(try Image.info(jpg))

gray(small)
let c = small.at(3, 3)
println(c.r == c.g && c.g == c.b && c.a == 255)
println(Image.new(2, 1))
println(Image.decode(Bytes.fromArray([1, 2, 3])))
println(load(String.toBytes("no image")))
println(Color{ r: 1, g: 2, b: 3 })
let corner = framed.crop(0, 0, 2, 1)
corner.set(1, 0, Color{ r: 1, g: 2, b: 3, a: 4 })
println(corner.pixels)
println(framed.at(1, 0))
`
	out, err := run(t, src, true)
	if err != nil {
		t.Fatal(err)
	}
	want := `64×48, 12288 bytes
32×24
Info{ format: "png", width: 32, height: 24 }
Color{ r: 255, g: 255, b: 255, a: 255 }
true
Info{ format: "jpeg", width: 84, height: 68 }
true
Image{ width: 2, height: 1, pixels: Bytes(00 00 00 00 00 00 00 00) }
Err{ error: Error{ message: "image: unknown format", kind: null } }
Err{ error: Error{ message: "image: unknown format", kind: null } }
Color{ r: 1, g: 2, b: 3, a: 255 }
Bytes(ff ff ff ff 01 02 03 04)
Color{ r: 255, g: 255, b: 255, a: 255 }
`
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

// TestProgramPanics has the errors of a program as panics at the call, among them an image that
// the program made malformed and, in a program that was not checked, an argument of another
// kind.
func TestProgramPanics(t *testing.T) {
	head := "import \"ant/image@0\" { Image, Color, Nearest }\nlet img = Image.new(2, 2)\n"
	cases := []struct {
		src, want string
		checked   bool
	}{
		{"img.pixels.push(byte(0))\nimg.toPng()", "Image.toPng: the image is malformed: its pixels hold 17 bytes, and 2×2 pixels are 16", true},
		{"img.width = 3\nimg.at(0, 0)", "Image.at: the image is malformed: its pixels hold 16 bytes, and 3×2 pixels are 24", true},
		{"img.at(2, 0)", "Image.at: 2, 0 is outside the image of 2×2 pixels", true},
		{"img.set(0, 0, Color{ r: 256, g: 0, b: 0 })", "Image.set: the channel r of the color is 256, outside 0 to 255", true},
		{"img.crop(1, 1, 2, 2)", "Image.crop: the rectangle of 2×2 pixels at 1, 1 is not inside the image of 2×2 pixels", true},
		{"Image.new(-1, 1)", "Image.new: the size -1×1 has a negative side", true},
		{"img.resize(1, 1, 5)", "Image.resize needs a Filter, got int", false},
		{"Image.at(1, 2, 3)", "Image.at needs an Image, got int", false},
		{"Image.at(Color{ r: 1, g: 2, b: 3 }, 0, 0)", "Image.at needs an Image, got Color", false},
		{"img.at(\"0\", 0)", "Image.at needs an int, got string", false},
		{"Image.decode(\"png\")", "Image.decode needs Bytes, got string", false},
		{"img.set(0, 0, img)", "Image.set needs a Color, got Image", false},
		{"img.draw(Nearest{}, 0, 0)", "Image.draw needs an Image, got Nearest", false},
		{"Image.new(1, 1, 2)", "Image.new needs a Color, got int", false},
		{"img.at(0)", "Image.at needs an argument for y", false},
		{"img.toJpeg(quality: 1, q: 2)", "Image.toJpeg has no parameter q", false},
	}
	for _, c := range cases {
		_, err := run(t, head+c.src+"\n", c.checked)
		var pe *ant.PanicError
		if !errors.As(err, &pe) || pe.Message != c.want {
			t.Errorf("%s: %v, want the panic %q", c.src, err, c.want)
			continue
		}
		if len(pe.Trace) != 1 || pe.Trace[0].Pos.Line != 3 && pe.Trace[0].Pos.Line != 4 {
			t.Errorf("%s: the panic is not at the call: %+v", c.src, pe.Trace)
		}
	}
}

// FuzzDecode decodes any bytes to an Err or to a well-formed image, and info agrees with it.
func FuzzDecode(f *testing.F) {
	var buf bytes.Buffer
	p := random(seeded(9), 9, 7, false)
	png.Encode(&buf, p.nrgba())
	f.Add(bytes.Clone(buf.Bytes()))
	buf.Reset()
	jpeg.Encode(&buf, p.nrgba(), nil)
	f.Add(bytes.Clone(buf.Bytes()))
	buf.Reset()
	gif.Encode(&buf, p.nrgba(), nil)
	f.Add(bytes.Clone(buf.Bytes()))
	f.Add(header(3, 3))
	f.Add([]byte("GIF89a"))
	started := start(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		l := &lib{t, started.in}
		// The header of a file may declare gigabytes, which Go's decoder then allocates: the
		// fuzzer stays with images that fit a test.
		if cfg, _, err := goimage.DecodeConfig(bytes.NewReader(data)); err == nil && int64(cfg.Width)*int64(cfg.Height) > 1<<22 {
			t.Skip()
		}
		got, msg := result(t, l.call("decode", value.NewBytes(bytes.Clone(data))))
		inf, infoMsg := result(t, l.call("info", value.NewBytes(bytes.Clone(data))))
		if msg != "" {
			return
		}
		p := l.pic(got)
		if infoMsg != "" {
			t.Fatalf("decode read an image that info refuses: %s", infoMsg)
		}
		if r := inf.(*value.Record); r.Get(1) != int64(p.w) || r.Get(2) != int64(p.h) {
			t.Fatalf("decode is %d×%d, and info says %s", p.w, p.h, value.Render(r))
		}
	})
}
