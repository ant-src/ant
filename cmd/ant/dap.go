package main

import (
	"context"
	"io"

	"ant-lang.org/internal/dap"
	proj "ant-lang.org/internal/pkg/project"
	"ant-lang.org/internal/pkg/store"
)

// dapCommand is ant dap: it serves the Debug Adapter Protocol on
// standard input and standard output until the client disconnects, logging to standard error.
func dapCommand(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		return usageError(stderr, "dap", "takes no arguments")
	}
	// A program that is debugged takes its packages from the store, as one that is run does.
	dir, _ := store.DefaultDir()
	st := store.New(dir)
	st.Log = stderr
	return dap.ServePackages(context.Background(), proj.New(st), builtins(), stdin, stdout, stderr)
}
