package main

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// antRun runs ant with the words of line as its arguments.
func antRun(line string) (status int, out, errOut string) {
	var o, e strings.Builder
	status = run(strings.Fields(line), strings.NewReader(""), &o, &e)
	return status, o.String(), e.String()
}

// TestHelp checks that ant help lists every command but help itself, and that -h or --help right
// after a command and ant help before it print the same help to standard output and exit 0: the
// command's forms first, in lines a terminal of 80 columns holds.
func TestHelp(t *testing.T) {
	_, list, _ := antRun("help")
	for _, form := range []string{"-h", "--help"} {
		if status, out, errOut := antRun(form); status != 0 || out != list || errOut != "" {
			t.Errorf("ant %s: status %d, stdout %q, stderr %q", form, status, out, errOut)
		}
	}
	if !strings.HasPrefix(list, "usage: ant <command> [arguments]\n\n  run <file.ant> [args...]  run a program") {
		t.Errorf("ant help prints\n%s", list)
	}
	for _, tp := range topics {
		if listed := strings.Contains(list, "\n  "+tp.name+" "); listed != (tp.name != "help") {
			t.Errorf("ant help lists %s: %v", tp.name, listed)
		}
		status, want, errOut := antRun(tp.name + " -h")
		if status != 0 || errOut != "" || !strings.HasPrefix(want, "usage: ant "+tp.usage[0]+"\n") {
			t.Errorf("ant %s -h: status %d, stdout %q, stderr %q", tp.name, status, want, errOut)
		}
		for _, line := range []string{tp.name + " --help", "help " + tp.name, "-h " + tp.name} {
			if status, out, errOut := antRun(line); status != 0 || out != want || errOut != "" {
				t.Errorf("ant %s: status %d, stdout %q, stderr %q, want what ant %s -h prints", line, status, out, errOut, tp.name)
			}
		}
		for _, l := range strings.Split(list+want, "\n") {
			if len(l) > 80 {
				t.Errorf("ant %s -h: a line of %d columns: %s", tp.name, len(l), l)
			}
		}
	}
	// a flag before -h, and a subcommand of ant code
	_, want, _ := antRun("check -h")
	if status, out, _ := antRun("check -strict -h"); status != 0 || out != want {
		t.Errorf("ant check -strict -h: status %d, stdout %q", status, out)
	}
	if !strings.Contains(want, "\n  -strict          exit with 1 on a warning as on an error\n") {
		t.Errorf("ant check -h does not say what -strict does:\n%s", want)
	}
	_, want, _ = antRun("code rename -h")
	if status, out, _ := antRun("help code rename"); status != 0 || out != want || !strings.Contains(out, "\n  -diff ") {
		t.Errorf("ant help code rename: status %d, stdout %q", status, out)
	}
}

// TestHelpFlags checks that the help of a command lists the flags its completion offers, and no
// other.
func TestHelpFlags(t *testing.T) {
	flagLine := regexp.MustCompile(`(?m)^  (--?[a-z]+)`)
	check := func(line string, want []string) {
		t.Helper()
		_, out, _ := antRun(line + " -h")
		var got []string
		for _, m := range flagLine.FindAllStringSubmatch(out, -1) {
			got = append(got, m[1])
		}
		want = slices.Clone(want)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("ant %s -h lists the flags %v, and its completion %v", line, got, want)
		}
	}
	for _, c := range commands {
		if topicOf(c.name) == nil {
			t.Errorf("ant help has no topic for %s", c.name)
		}
		check(c.name, c.flags)
		for sub, flags := range c.sub {
			check(c.name+" "+sub, flags)
			if !strings.Contains(topicOf(c.name).about, "\n  "+sub+" ") {
				t.Errorf("ant help %s does not say what %s does", c.name, sub)
			}
		}
	}
}

// TestUsageErrors checks that a command line that is wrong exits with 2 and says on standard
// error what is wrong with it, then the forms of its command.
func TestUsageErrors(t *testing.T) {
	for _, c := range []struct{ line, want string }{
		{"-x", "ant: -x is not a flag of ant\nRun \"ant help\" for the commands.\n"},
		{"run", "ant run: no file given\nusage: ant run <file.ant> [args...]\n       ant <file.ant> [args...]\n       ant run <path>@<version>[/file.ant] [args...]\nRun \"ant help run\" for details.\n"},
		{"check -x", "ant check: flag provided but not defined: -x\nusage: ant check [-json] [-strict] [path...]\n"},
		{"check -explain", "ant check: flag needs an argument: -explain\nusage: ant check "},
		{"test -x", "ant test: flag provided but not defined: -x\nusage: ant test [flags] [path...]\nRun \"ant help test\" for details.\n"},
		{"fmt", "ant fmt: no path given; the current directory is ant fmt .\nusage: ant fmt [--check] <path>...\n"},
		{"fmt --check", "ant fmt: no path given; the current directory is ant fmt .\n"},
		{"fmt -x a.ant", "ant fmt: flag provided but not defined: -x\n"},
		{"fmt a.ant --check", "ant fmt: --check goes before the paths\n"},
		{"doc", "ant doc: takes a name, or a file.ant or a built-in package and a name\nusage: ant doc <name>\n       ant doc <file.ant> [name]\n       ant doc <package> [name]\n"},
		{"doc Array map", "ant doc: takes a name, or a file.ant or a built-in package and a name\n"},
		{"code", "ant code: no subcommand given\nusage: ant code def [flags] <loc>\n"},
		{"lsp x", "ant lsp: takes no arguments\nusage: ant lsp\n"},
		{"dap x", "ant dap: takes no arguments\nusage: ant dap\n"},
		{"version x", "ant version: takes no arguments\nusage: ant version\n"},
		{"--comp", "ant --comp: takes one shell\nusage: ant --comp bash|zsh|fish\n"},
		{"--comp tcsh", "ant --comp: unknown shell \"tcsh\"\nusage: ant --comp bash|zsh|fish\n"},
		{"help frobnicate", "ant help: unknown command \"frobnicate\"\nusage: ant help [command]\n"},
		{"help main.ant", "ant help: unknown command \"main.ant\"\n"},
		{"help check test", "ant help: takes one command\n"},
	} {
		if status, out, errOut := antRun(c.line); status != 2 || out != "" || !strings.HasPrefix(errOut, c.want) {
			t.Errorf("ant %s: status %d, stdout %q, stderr %q, want stderr to start with %q", c.line, status, out, errOut, c.want)
		}
	}
}
