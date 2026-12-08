package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"ant-lang.org"
	"ant-lang.org/internal/lsp"
	"ant-lang.org/internal/pkg"
	proj "ant-lang.org/internal/pkg/project"
	"ant-lang.org/internal/pkg/store"
)

// withStore gives a program the store of packages of the ant command: the directory ANT_STORE
// names, or ant/store in the user's directory for caches (spec/packages.md section 8). The
// loads of one command take one such option, so that they read a project file and its lock once.
func withStore() ant.Option {
	dir, _ := ant.DefaultStore() // with none, a package is an error when a program imports one
	return ant.WithStore(dir)
}

// analysisPackages lets ant lsp and ant code read the packages a program imports from the store
// without fetching any: a package the store lacks is an error whose message names ant check.
func analysisPackages() lsp.Option {
	dir, _ := store.DefaultDir()
	ps := proj.New(store.New(dir)).Offline()
	return lsp.WithPackages(ps, ps.Reset)
}

// packagesCommand is ant add, ant remove, ant update and ant lock, the four commands that write
// an ant.json or a lock (spec/packages.md section 6), and ant vendor, which copies the trees of
// the lock into ant.vendor (section 10). Each works on the project file of the current
// directory, and prints what changed.
func packagesCommand(name string, args []string, stdout, stderr io.Writer) int {
	dev := false
	var operands []string
	for _, arg := range args {
		switch {
		case isHelpFlag(arg):
			printHelp(stdout, name, nil)
			return 0
		case name == "add" && (arg == "--dev" || arg == "-dev"):
			dev = true
		case strings.HasPrefix(arg, "-"):
			return usageError(stderr, name, "unknown flag "+arg)
		default:
			operands = append(operands, arg)
		}
	}
	dir, err := store.DefaultDir()
	if err != nil {
		fmt.Fprintf(stderr, "ant %s: %s\n", name, err)
		return 1
	}
	s := store.New(dir)
	s.Log = stderr
	c := &proj.Command{Packages: proj.New(s), Stdout: stdout, Stderr: stderr}
	switch name {
	case "add":
		err = c.Add(operands, dev)
	case "remove":
		err = c.Remove(operands)
	case "update":
		err = c.Update(operands)
	case "lock":
		switch len(operands) {
		case 0:
			err = c.Lock()
		case 1:
			err = c.LockScript(operands[0])
		default:
			return usageError(stderr, name, "takes one script at most")
		}
	case "vendor":
		if len(operands) > 0 {
			return usageError(stderr, name, "takes no arguments")
		}
		err = c.Vendor()
	}
	var usage *proj.UsageError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &usage):
		return usageError(stderr, name, usage.Msg)
	}
	fmt.Fprintf(stderr, "ant %s: %s\n", name, err)
	return 1
}

// dependencyNames lists the names the project file of the current directory gives its
// dependencies, for the shell to complete.
func dependencyNames() []string {
	dir, err := os.Getwd()
	if err != nil {
		return nil
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	file := proj.ProjectFile(dir)
	if file == "" {
		return nil
	}
	data, err := pkg.ReadFile(file)
	if err != nil {
		return nil
	}
	m, err := pkg.ParseManifest(data, pkg.OfProject)
	if err != nil {
		return nil
	}
	return m.Names()
}
