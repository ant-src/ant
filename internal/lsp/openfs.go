package lsp

import (
	"io/fs"
	"strings"
	"testing/fstest"
)

// openFS is the open documents as a file system, by path: what a client with no disk gives the
// server (WithOpenPackages). A name is a document's path, with or without its leading slash,
// and a directory is there when a document lies under it.
type openFS struct{ m fstest.MapFS }

func newOpenFS(sources map[string]string) openFS {
	m := fstest.MapFS{}
	for p, text := range sources {
		m[strings.TrimPrefix(p, "/")] = &fstest.MapFile{Data: []byte(text)}
	}
	return openFS{m}
}

func (o openFS) Open(name string) (fs.File, error) {
	name = strings.TrimPrefix(name, "/")
	if name == "" {
		name = "."
	}
	return o.m.Open(name)
}
