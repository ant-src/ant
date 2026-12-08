package pkg

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestSizeLimit(t *testing.T) {
	at := "{}" + strings.Repeat(" ", MaxFileSize-2)
	if _, err := ParseManifest([]byte(at), OfProject); err != nil {
		t.Errorf("an ant.json of exactly 1 MiB: %v", err)
	}
	if _, err := ParseManifest([]byte(at+" "), OfProject); err == nil || err.Error() != "it is larger than 1 MiB" {
		t.Errorf("an ant.json one byte over: %v", err)
	}
	lock := "# ant lock v1\n"
	if _, err := ParseLock([]byte(lock + strings.Repeat("\n", MaxFileSize-len(lock)))); err != nil {
		t.Errorf("a lock of exactly 1 MiB: %v", err)
	}
	if _, err := ParseLock([]byte(lock + strings.Repeat("\n", MaxFileSize-len(lock)+1))); err == nil || err.Error() != "it is larger than 1 MiB" {
		t.Errorf("a lock one byte over: %v", err)
	}

	// The reader stops one byte past the limit, so the parser sees the file is too large.
	dir := t.TempDir()
	big := filepath.Join(dir, "ant.json")
	os.WriteFile(big, []byte(strings.Repeat(" ", 3*MaxFileSize)), 0o666)
	if data, err := ReadFile(big); err != nil || len(data) != MaxFileSize+1 {
		t.Errorf("ReadFile of 3 MiB: %d bytes, %v", len(data), err)
	}
	fsys := fstest.MapFS{"app/ant.json": {Data: []byte(strings.Repeat(" ", 2*MaxFileSize))}}
	if data, err := ReadFileFS(fsys, "app/ant.json"); err != nil || len(data) != MaxFileSize+1 {
		t.Errorf("ReadFileFS of 2 MiB: %d bytes, %v", len(data), err)
	}
	if _, err := ReadFile(dir); err == nil || !strings.Contains(err.Error(), "it is not a regular file") {
		t.Errorf("ReadFile of a directory: %v", err)
	}
}
