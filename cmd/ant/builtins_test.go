package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// builtinWorld is a directory with files and an empty store, with no git on the PATH: a
// built-in package needs neither (packages.md section 12).
func builtinWorld(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("ANT_STORE", filepath.Join(t.TempDir(), "store"))
	t.Setenv("PATH", t.TempDir())
	dir, err := filepath.EvalSymlinks(tree(t, files))
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	return dir
}

// TestBuiltinProject follows a project that requires ant/image through the commands.
func TestBuiltinProject(t *testing.T) {
	builtinWorld(t, map[string]string{
		"main.ant":      "import \"ant/image\" { Image }\n\nprintln(Image.new(2, 3).pixels.length())\n",
		"main_test.ant": "import \"ant/image\" { Image, Color }\n\ntest \"fill\" {\n  assert(Image.new(1, 1, Color{ r: 1, g: 2, b: 3 }).at(0, 0).g == 2)\n}\n",
	})
	// With no project file a bare name is an error that offers the pin.
	if _, errOut := antLine(t, 2, "run", "main.ant"); !strings.Contains(errOut, `"ant/image@0"`) {
		t.Errorf("ant run with no project file:\n%s", errOut)
	}
	// ant add writes the highest version this ant has, under the path as the name, and fetches
	// nothing.
	if out, errOut := antLine(t, 0, "add", "ant/image"); out != "+ ant/image 0\n" || errOut != "" {
		t.Errorf("ant add: stdout %q, stderr %q", out, errOut)
	}
	if got := read(t, "ant.json"); got != "{\n  \"dependencies\": {\n    \"ant/image\": \"ant/image@0\"\n  }\n}\n" {
		t.Errorf("ant.json:\n%s", got)
	}
	if lock := read(t, "ant.lock"); !strings.HasSuffix(lock, "\nant/image 0 builtin\n") {
		t.Errorf("ant.lock:\n%s", lock)
	}
	if out, _ := antLine(t, 0, "run", "main.ant"); out != "24\n" {
		t.Errorf("ant run: %q", out)
	}
	if out, errOut := antLine(t, 0, "check"); out != "" || errOut != "" {
		t.Errorf("ant check: stdout %q, stderr %q", out, errOut)
	}
	if out, _ := antLine(t, 0, "test"); !strings.Contains(out, "ok") {
		t.Errorf("ant test: %q", out)
	}
	// Again, with a version, and under a plain name: the entry keeps its version.
	if out, _ := antLine(t, 0, "add", "ant/image"); out != "" {
		t.Errorf("ant add again: %q", out)
	}
	if out, _ := antLine(t, 0, "add", "ant/image@0"); out != "" {
		t.Errorf("ant add ant/image@0: %q", out)
	}
	// What this ant does not have is a failure that names what it has.
	for args, want := range map[string]string{
		"add ant/image@1":      "ant add: this ant has no built-in package ant/image@1; it has ant/image@0\n",
		"add ant/sqlite":       "ant add: this ant has no built-in package ant/sqlite\n",
		"add ant/sqlite@2":     "ant add: this ant has no built-in package ant/sqlite\n",
		"add img:ant/sqlite@2": "ant add: this ant has no built-in package ant/sqlite\n",
	} {
		if _, errOut := antLine(t, 1, strings.Fields(args)...); errOut != want {
			t.Errorf("ant %s: %q, want %q", args, errOut, want)
		}
	}
	if _, errOut := antLine(t, 2, "add", "ant/image@1.0.0"); !strings.Contains(errOut, "one number") {
		t.Errorf("ant add ant/image@1.0.0: %q", errOut)
	}
	// ant update asks no server and changes nothing, ant vendor copies nothing.
	if out, errOut := antLine(t, 0, "update"); out != "" || errOut != "" {
		t.Errorf("ant update: stdout %q, stderr %q", out, errOut)
	}
	if out, errOut := antLine(t, 0, "update", "ant/image"); out != "" || errOut != "" {
		t.Errorf("ant update ant/image: stdout %q, stderr %q", out, errOut)
	}
	if out, errOut := antLine(t, 0, "vendor"); out != "" || errOut != "" || exists("ant.vendor") {
		t.Errorf("ant vendor: stdout %q, stderr %q, ant.vendor %v", out, errOut, exists("ant.vendor"))
	}
	// A lock that a newer ant wrote, with a version this one lacks, stops only the import.
	os.WriteFile("ant.json", []byte("{ \"dependencies\": { \"ant/image\": \"ant/image@7\" } }\n"), 0o644)
	if out, _ := antLine(t, 0, "lock"); out != "+ ant/image 7\n- ant/image 0\n" && out != "- ant/image 0\n+ ant/image 7\n" {
		t.Errorf("ant lock: %q", out)
	}
	_, errOut := antLine(t, 2, "run", "main.ant")
	if !strings.Contains(errOut, `cannot import "ant/image": the host that runs the program has no built-in package ant/image@7; it has ant/image@0 [missing-module]`) {
		t.Errorf("ant run with a version this ant lacks:\n%s", errOut)
	}
	if out, _ := antLine(t, 0, "remove", "ant/image"); out != "- ant/image 7\n" || exists("ant.lock") {
		t.Errorf("ant remove: %q", out)
	}
}

// TestBuiltinScript: a script pins the package, and nothing is fetched or written.
func TestBuiltinScript(t *testing.T) {
	dir := builtinWorld(t, map[string]string{
		"tool.ant": "#!/usr/bin/env ant\nimport \"ant/image@0\" { Image }\n\nlet png = try Image.new(3, 2).toPng()\nprintln(try Image.info(png))\n",
		"bad.ant":  "import \"ant/image@0\" { Image }\n\nprintln(Image.rotate(Image.new(1, 1)))\n",
	})
	if out, errOut := antLine(t, 0, "tool.ant"); out != "Info{ format: \"png\", width: 3, height: 2 }\n" || errOut != "" {
		t.Errorf("ant tool.ant: stdout %q, stderr %q", out, errOut)
	}
	// The help of an unknown member names the package for ant doc.
	if _, errOut := antLine(t, 1, "check", "bad.ant"); !strings.Contains(errOut, "Image has no member rotate") || !strings.Contains(errOut, "ant doc ant/image Image lists its members") {
		t.Errorf("ant check bad.ant:\n%s", errOut)
	}
	// ant lock of the script writes the line, and the script runs under it.
	if out, _ := antLine(t, 0, "lock", "tool.ant"); out != "+ ant/image 0\n" || !strings.HasSuffix(read(t, "tool.ant.lock"), "\nant/image 0 builtin\n") {
		t.Errorf("ant lock tool.ant: %q", out)
	}
	if out, _ := antLine(t, 0, "tool.ant"); !strings.HasPrefix(out, "Info{") {
		t.Errorf("ant tool.ant under its lock: %q", out)
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "..", "store"))
	if len(entries) != 0 || exists(os.Getenv("ANT_STORE")) {
		t.Errorf("a built-in package made a store")
	}
}

// TestBuiltinRun: a built-in package has no command.
func TestBuiltinRun(t *testing.T) {
	builtinWorld(t, map[string]string{"ant/tool": "println(\"a file\")\n"})
	for _, args := range [][]string{
		{"run", "ant/image@0"}, {"run", "ant/image"}, {"ant/image@0"}, {"ant/image"},
		{"run", "ant/image@latest"}, {"run", "ant/sqlite@1"}, {"run", "ant/tool@0"},
	} {
		arg := args[len(args)-1]
		if _, errOut := antLine(t, 2, args...); errOut != "ant: "+arg+" is a built-in package, which has no command: a program imports it\n" {
			t.Errorf("ant %s: %q", strings.Join(args, " "), errOut)
		}
	}
	// A file of that name on the disk is run as any file.
	if out, _ := antLine(t, 0, "run", "ant/tool"); out != "a file\n" {
		t.Errorf("ant run ant/tool: %q", out)
	}
	if out, _ := antLine(t, 0, "ant/tool"); out != "a file\n" {
		t.Errorf("ant ant/tool: %q", out)
	}
}

// TestBuiltinDoc: ant doc documents a built-in package as its declaration file.
func TestBuiltinDoc(t *testing.T) {
	out, _ := antLine(t, 0, "doc", "ant/image")
	if !strings.HasPrefix(out, "    Decodes and encodes raster images in PNG, JPEG, and GIF, and resizes, crops, and draws them.\n\ntype Image = { width: int, height: int, pixels: Bytes }\n") ||
		!strings.HasSuffix(out, "\nfunc Image.draw(dst: Image, src: Image, x: int, y: int): void\n") {
		t.Errorf("ant doc ant/image:\n%s", out)
	}
	if at, _ := antLine(t, 0, "doc", "ant/image@0"); at != out {
		t.Errorf("ant doc ant/image@0:\n%s", at)
	}
	out, _ = antLine(t, 0, "doc", "ant/image", "image.RESIZE")
	if !strings.HasPrefix(out, "func Image.resize(img: Image, width: int, height: int, filter: Filter = CatmullRom{}): Image\n\n    Image.resize returns img scaled") {
		t.Errorf("ant doc ant/image image.RESIZE:\n%s", out)
	}
	out, _ = antLine(t, 0, "doc", "ant/image@0", "Color")
	if !strings.HasPrefix(out, "type Color = { r: int, g: int, b: int, a: int = 255 }\n\n    Color is one pixel") {
		t.Errorf("ant doc ant/image@0 Color:\n%s", out)
	}
	for args, want := range map[string]string{
		"doc ant/image Image.rezise": "ant doc: no declaration Image.rezise in ant/image@0; did you mean Image.resize?\n",
		"doc ant/image@3":            "ant doc: this ant has no built-in package ant/image@3; it has ant/image@0\n",
		"doc ant/sqlite":             "ant doc: this ant has no built-in package ant/sqlite\n",
		"doc ant/sqlite Db.open":     "ant doc: this ant has no built-in package ant/sqlite\n",
	} {
		if _, errOut := antLine(t, 1, strings.Fields(args)...); errOut != want {
			t.Errorf("ant %s: %q, want %q", args, errOut, want)
		}
	}
	if _, errOut := antLine(t, 2, "doc", "ant/image@1.0.0"); !strings.Contains(errOut, "one number") {
		t.Errorf("ant doc ant/image@1.0.0: %q", errOut)
	}
	if _, errOut := antLine(t, 2, "doc", "ant/image", "Image", "resize"); !strings.HasPrefix(errOut, "ant doc: takes a name, or a file.ant or a built-in package and a name\n") {
		t.Errorf("ant doc with three operands: %q", errOut)
	}
}

// TestBuiltinREPL: the REPL imports a built-in package by its pin, and by its name in a project.
func TestBuiltinREPL(t *testing.T) {
	builtinWorld(t, nil)
	session := func(lines ...string) (string, string) {
		var out, errOut strings.Builder
		if status := run(nil, strings.NewReader(strings.Join(lines, "\n")+"\n"), &out, &errOut); status != 0 {
			t.Errorf("status %d", status)
		}
		return out.String(), errOut.String()
	}
	out, errOut := session(`import "ant/image@0" { Image }`, `Image.new(2, 2).resize(3, 1).width`)
	if !strings.Contains(out, "3\n") || errOut != "" {
		t.Errorf("a pin: stdout %q, stderr %q", out, errOut)
	}
	antLine(t, 0, "add", "ant/image")
	out, errOut = session(`import "ant/image" Img`, `Img.Image.new(1, 5).height`)
	if !strings.Contains(out, "5\n") || errOut != "" {
		t.Errorf("a name: stdout %q, stderr %q", out, errOut)
	}
}

// TestBuiltinCode: ant code goes to the declaration file of a built-in package, which no disk
// holds, and refuses to rename what it declares.
func TestBuiltinCode(t *testing.T) {
	builtinWorld(t, map[string]string{"main.ant": "import \"ant/image@0\" { Image }\n\nlet img = Image.new(4, 2)\nprintln(img.resize(2, 1).width)\n"})
	if out, errOut := antLine(t, 0, "code", "def", "main.ant:3:17"); !strings.HasPrefix(out, "ant:/ant/image@0.d.ant:") || !strings.Contains(out, ": func Image.new(width: int, height: int") || errOut != "" {
		t.Errorf("ant code def: stdout %q, stderr %q", out, errOut)
	}
	if out, _ := antLine(t, 0, "code", "type", "main.ant:4:14"); !strings.Contains(out, "func Image.resize(") || !strings.Contains(out, "Image.resize returns img scaled") {
		t.Errorf("ant code type: %q", out)
	}
	if out, _ := antLine(t, 0, "code", "refs", "main.ant:3:11"); !strings.Contains(out, "main.ant:1:24") || !strings.Contains(out, "main.ant:3:11") {
		t.Errorf("ant code refs: %q", out)
	}
	for _, loc := range []string{"main.ant:3:17", "main.ant:3:11", "main.ant:4:14"} {
		if _, errOut := antLine(t, 1, "code", "rename", loc, "other"); errOut != "ant code: the rename would change ant/image@0, a built-in package\n" {
			t.Errorf("ant code rename %s: %q", loc, errOut)
		}
	}
	if got := read(t, "main.ant"); !strings.Contains(got, "Image.new(4, 2)") {
		t.Errorf("a refused rename wrote the file:\n%s", got)
	}
}
