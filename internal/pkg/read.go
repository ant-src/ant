package pkg

import (
	"fmt"
	"io"
	"io/fs"
	"os"
)

// MaxFileSize is the largest ant.json or ant.lock that is read: 1 MiB, as the file stores it.
// Every tool reads these files whole, and the limit keeps that cheap.
const MaxFileSize = 1 << 20

// errTooLarge is the reason ParseManifest and ParseLock give for a file over MaxFileSize.
var errTooLarge = fmt.Errorf("it is larger than 1 MiB")

// ReadFile reads an ant.json or ant.lock from the disk. A file that is not a regular file, as a
// FIFO or a link to a device, is an error, so a reader never waits on one. It reads at most one
// byte past MaxFileSize, and does not trust the size it was told: ParseManifest and ParseLock
// refuse what is over the limit.
func ReadFile(name string) ([]byte, error) {
	return readLimited(func() (fs.File, error) {
		info, err := os.Stat(name)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, &fs.PathError{Op: "open", Path: name, Err: errNotRegular}
		}
		return os.Open(name)
	})
}

// ReadFileFS is ReadFile for a file of fsys.
func ReadFileFS(fsys fs.FS, name string) ([]byte, error) {
	return readLimited(func() (fs.File, error) {
		info, err := fs.Stat(fsys, name)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, &fs.PathError{Op: "open", Path: name, Err: errNotRegular}
		}
		return fsys.Open(name)
	})
}

var errNotRegular = fmt.Errorf("it is not a regular file")

func readLimited(open func() (fs.File, error)) ([]byte, error) {
	f, err := open()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, MaxFileSize+1))
}
