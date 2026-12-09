package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
)

// A topic is what ant help says about one command.
type topic struct {
	name string
	// operands and summary are its line in the list of commands; a topic with no summary is
	// not listed.
	operands, summary string
	// usage is its forms, each as it follows "ant ".
	usage []string
	// about says what it does, and exit what its exit status means, when that is its own.
	about, exit string
}

// topics are ant's commands, in the order ant help lists them. The flags a command reads with
// the flag package are not here: its help lists them from the flags themselves.
var topics = []topic{
	{
		name: "run", operands: "<file.ant> [args...]", summary: "run a program; ant <file.ant> does the same",
		usage: []string{"run <file.ant> [args...]", "<file.ant> [args...]", "run <path>@<version>[/file.ant] [args...]"},
		about: `Runs the program in the file. Types are not checked first: that is
ant check. The arguments after the file are the program's, which reads
them with Os.args().

A package path and a version name a command of a package, run with no
project around it: its one bin entry, or the file after the version.
The package is fetched when the store lacks it, and runs with its own
ant.lock. The version latest is the highest release, asked of the
server at each run.

  ant run github.com/ant-src/serve@1.2.0 --port 8080
  ant run github.com/ant-src/serve@1.2.0/cli.ant
  ant run github.com/ant-src/serve@latest`,
		exit: `0 when the program ends, 1 when it returns an Err or panics,
2 when it cannot be loaded.`,
	},
	{
		name: "check", operands: "[path...]", summary: "check the types of files and of all they import",
		usage: []string{"check [-json] [-strict] [path...]", "check -explain <code>"},
		about: `Checks the types of the files the paths name and of every module they
import, and reports each error and each warning with the code of its
rule. A path is a file or a directory, searched for .ant files; with no
path, it is the current directory.`,
		exit: `0 when there are no errors, 1 when there are, 2 when a file
cannot be loaded.`,
	},
	{
		name: "test", operands: "[path...]", summary: "run the tests of test files",
		usage: []string{"test [flags] [path...]"},
		about: `Runs the tests of the test files the paths name, after checking their
types. A path is a test file, whose name ends in _test.ant, or a
directory, searched for test files; with no path, it is the current
directory.`,
		exit: `0 when no test fails, 1 when a test fails, the checker reports
an error, or the time runs out, 2 when a file cannot be loaded.`,
	},
	{
		name: "fmt", operands: "<path>...", summary: "format files in place",
		usage: []string{"fmt [--check] <path>..."},
		about: `Rewrites each file in the one layout Ant code has. A path is a file or a
directory, searched for .ant files, or -, which reads standard input and
writes the formatted source to standard output.

  --check  list the files that are not formatted, and change nothing`,
		exit: `0 when every file is formatted or was rewritten, 1 when
--check finds one that is not, 2 when a file cannot be read, parsed, or
written.`,
	},
	{
		name: "add", operands: "<path>...", summary: "add a package to the project file, ant.json",
		usage: []string{"add [--dev] [name:]<path>[@version]..."},
		about: `Adds a package to the project file, the ant.json in the current directory
or the nearest above, or changes the version of one that is there. It
selects the versions of every package the project needs, fetches them,
and writes ant.lock. With no ant.json it makes one here.

  ant add github.com/ant-src/yaml         the highest release
  ant add github.com/ant-src/yaml@1.2.0   that version
  ant add y2:github.com/ant-src/yaml@2.0.0   under the name y2

A program then imports the package by its name, the last segment of the
path unless one is given: import "yaml" Yaml. Adding a package again
raises it to the highest release of the line it is in; a version moves
it to another line.

A built-in package is part of ant, so nothing is fetched for it. Its
path is ant/ and a word, its version one number, and its name the path:
import "ant/image" { Image }.

  ant add ant/image       the highest version this ant has
  ant add ant/image@0     that version

  --dev  add it to devDependencies, which only test files import

It prints what changed in the lock: + path version for a line added and
- path version for one removed.`,
		exit: `0 when the files were written, 1 when a package cannot be
fetched or an entry cannot be told, 2 when the usage is wrong.`,
	},
	{
		name: "remove", operands: "<name>...", summary: "remove a dependency from the project file",
		usage: []string{"remove <name>..."},
		about: `Removes the dependencies of those names from the project file, selects
again, and writes ant.lock. It prints what changed in the lock.`,
		exit: `0 when the files were written, 1 when a name is not a
dependency or there is no project file, 2 when the usage is wrong.`,
	},
	{
		name: "update", operands: "[name...]", summary: "raise dependencies to their highest release",
		usage: []string{"update [name...]"},
		about: `Raises the dependencies of those names in the project file, or all of
them, to the highest release of their line, and writes ant.lock. A line
is a major version, or a minor version below 1.0, so an update does not
break a program; ant add <path>@<version> moves to another line. Only
the project's own dependencies are raised. It prints what changed in the
lock.`,
		exit: `0 when the files were written, 1 when a package cannot be
fetched or a name is not a dependency, 2 when the usage is wrong.`,
	},
	{
		name: "lock", operands: "[file.ant]", summary: "select versions again and write ant.lock",
		usage: []string{"lock", "lock <file.ant>"},
		about: `Selects the versions of every package the project file requires and
writes ant.lock beside it, which says what a program runs with: each
package, its version, and the hash of its files. Run it after a change
to ant.json by hand, or after a merge of ant.lock.

With a script that has no project file and pins packages in its imports,
as import "github.com/ant-src/yaml@1.2.0" Yaml, it writes the lock of
the script, file.ant.lock, beside it.

When nothing is required it writes no lock, and removes one that is
there. It prints what changed in the lock.`,
		exit: `0 when the lock was written, 1 when a package cannot be
fetched or there is no project file, 2 when the usage is wrong.`,
	},
	{
		name: "vendor", summary: "copy the packages of the lock into ant.vendor",
		usage: []string{"vendor"},
		about: `Copies the files of every package that ant.lock names into ant.vendor,
beside the project file, and removes the packages that no line names.
A project with ant.vendor loads its packages from there: it needs no
store, no git and no server, and it loads where a host gives a program
its files, as a Go program that embeds Ant or the online editor do.
Commit the directory with the project.

It prints + path version for a package it wrote and - path version for
one it removed. A run that changes nothing prints nothing, so running
it is also the check that ant.vendor holds what the lock names.`,
		exit: `0 when ant.vendor holds what the lock names, 1 when the lock
is missing or out of date or a package cannot be fetched, 2 when the
usage is wrong.`,
	},
	{
		name: "doc", operands: "<name>", summary: "print a declaration's signature and doc comment",
		usage: []string{"doc <name>", "doc <file.ant> [name]", "doc <package> [name]"},
		about: `Prints the signature and doc comment of a declaration.

  ant doc Array.map       a declaration of the standard library
  ant doc Array           a namespace, with the signatures of its members
  ant doc geo.ant         a module's doc and its exported declarations
  ant doc geo.ant Point   one exported declaration of a module
  ant doc ant/image       a built-in package's doc and its declarations
  ant doc ant/image Image.resize   one declaration of a built-in package

A built-in package is named by its path, at the highest version this ant
has, or at one: ant doc ant/image@0.`,
		exit: `0 when it is found, 1 when there is no such declaration or
built-in package, 2 when the file cannot be read or parsed.`,
	},
	{
		name: "code", operands: "<subcommand>", summary: "find declarations, uses, and types, and rename",
		usage: []string{"code def [flags] <loc>", "code refs [flags] <loc>", "code type [flags] <loc>",
			"code symbols [flags] [path...]", "code rename [flags] <loc> <name>"},
		about: `Answers what an editor answers about a name, from the files on disk.

  def       where a name is declared
  refs      every use of a declaration
  type      the type and doc of a name or an expression
  symbols   the declarations of modules
  rename    rename a declaration and its uses

` + codeLoc + `
Run "ant code <subcommand> -h" for the flags of a subcommand.`,
		exit: `0 for an answer, 1 when nothing is found, a location is
ambiguous, or a rename is refused, 2 when a file cannot be read, parsed,
or written, or an answer may be incomplete.`,
	},
	{
		name: "lsp", summary: "serve the Language Server Protocol to an editor",
		usage: []string{"lsp"},
		about: `Serves the Language Server Protocol on standard input and standard
output, for an editor to start. It logs to standard error.`,
	},
	{
		name: "dap", summary: "serve the Debug Adapter Protocol to an editor",
		usage: []string{"dap"},
		about: `Serves the Debug Adapter Protocol on standard input and standard output,
for an editor to start. It logs to standard error.`,
	},
	{
		name: "version", summary: "print the version of ant",
		usage: []string{"version"},
		about: `Prints the version of ant. ant --version does the same.`,
	},
	{
		name:  "help",
		usage: []string{"help [command]"},
		about: `Lists the commands of ant, or says what one command does and which flags
it takes. ant -h and ant --help do the same, and so does -h or --help
right after a command.`,
	},
	{
		name: "--comp", operands: "bash|zsh|fish", summary: "print the script that completes ant in a shell",
		usage: []string{"--comp bash|zsh|fish"},
		about: `Prints the script that completes ant's commands, flags, and files in the
shell. Load it when the shell starts:

  source <(ant --comp zsh)    in ~/.zshrc, after compinit
  source <(ant --comp bash)   in ~/.bashrc
  ant --comp fish | source    in ~/.config/fish/config.fish`,
	},
}

// codeLoc says what the <loc> of ant code is.
const codeLoc = "A loc is file:line:col, file:line:name, file:Name, or Name."

// topicOf is the topic of a command, or nil for a name that is no command.
func topicOf(name string) *topic {
	for i := range topics {
		if topics[i].name == name {
			return &topics[i]
		}
	}
	return nil
}

// usageText is the forms of the command, as its help and a usage error print them.
func (t *topic) usageText() string {
	return "usage: ant " + strings.Join(t.usage, "\n       ant ")
}

func isHelpFlag(arg string) bool { return arg == "-h" || arg == "--help" }

// helpCommand is ant help: with no argument it lists the commands, and with a command, or
// ant code's subcommand after it, it prints what that command's -h prints.
func helpCommand(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	switch {
	case len(args) == 0:
		printCommands(stdout)
		return 0
	case topicOf(args[0]) == nil:
		return usageError(stderr, "help", fmt.Sprintf("unknown command %q", args[0]))
	case len(args) == 1, len(args) == 2 && args[0] == "code":
		return run(append(slices.Clip(args), "-h"), stdin, stdout, stderr)
	}
	return usageError(stderr, "help", "takes one command")
}

// printCommands writes the list of commands, each with what it does.
func printCommands(w io.Writer) {
	width := 0
	for _, t := range topics {
		width = max(width, len(t.name)+1+len(t.operands))
	}
	fmt.Fprint(w, "usage: ant <command> [arguments]\n\n")
	for _, t := range topics {
		if t.summary != "" {
			fmt.Fprintf(w, "  %-*s  %s\n", width, t.name+" "+t.operands, t.summary)
		}
	}
	fmt.Fprint(w, "\nWith no command, ant starts a REPL.\n"+
		"Run \"ant help <command>\" for what a command does and the flags it takes.\n")
}

// printHelp writes the help of a command: its forms, what it does, the flags of fl when the
// command reads its flags from one, and its exit status. It reports whether name is a command.
func printHelp(w io.Writer, name string, fl *flag.FlagSet) bool {
	t := topicOf(name)
	if t == nil {
		return false
	}
	fmt.Fprintf(w, "%s\n\n%s\n", t.usageText(), t.about)
	if fl != nil {
		fmt.Fprintln(w)
		printFlags(w, fl, nil)
	}
	if t.exit != "" {
		fmt.Fprintf(w, "\nExit status: %s\n", t.exit)
	}
	return true
}

// printFlags lists the flags of fl that keep accepts, all of them when keep is nil: each with
// the name of its value, which its usage has in backquotes, what it does, and its default when
// that is not the zero value.
func printFlags(w io.Writer, fl *flag.FlagSet, keep func(name string) bool) {
	var rows [][2]string
	width := 0
	fl.VisitAll(func(f *flag.Flag) {
		if keep != nil && !keep(f.Name) {
			return
		}
		value, text := flag.UnquoteUsage(f)
		name := "-" + f.Name
		if value != "" {
			name += " <" + value + ">"
		}
		if d := f.DefValue; d != "" && d != "false" && d != "0" {
			text += " (default " + d + ")"
		}
		rows = append(rows, [2]string{name, text})
		width = max(width, len(name))
	})
	for _, r := range rows {
		fmt.Fprintf(w, "  %-*s  %s\n", width, r[0], r[1])
	}
}

// parseFlags reads the flags of a command from args. It reports false, with the exit status,
// when the command ends here: after -h or --help, which print its help, and after a flag that
// is wrong.
func parseFlags(fl *flag.FlagSet, name string, args []string, stdout, stderr io.Writer) (status int, ok bool) {
	fl.SetOutput(io.Discard)
	switch err := fl.Parse(args); {
	case err == nil:
		return 0, true
	case errors.Is(err, flag.ErrHelp):
		printHelp(stdout, name, fl)
		return 0, false
	default:
		return usageError(stderr, name, err.Error()), false
	}
}

// usageError reports a command line that is wrong: what is wrong with it, the forms of its
// command, and where the rest is said. It returns the exit status of a wrong usage, 2.
func usageError(w io.Writer, name, problem string) int {
	fmt.Fprintf(w, "ant %s: %s\n%s\nRun \"ant help %s\" for details.\n", name, problem, topicOf(name).usageText(), name)
	return 2
}
