package main

import (
	"context"
	"io"

	"ant-lang.org/internal/lsp"
)

// lspCommand is ant lsp: it serves the Language Server Protocol on
// standard input and standard output until the client sends exit, logging to standard error.
func lspCommand(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		return usageError(stderr, "lsp", "takes no arguments")
	}
	return lsp.Serve(context.Background(), stdin, stdout, stderr, analysisPackages()...)
}
