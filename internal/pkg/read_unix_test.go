//go:build unix

package pkg

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A lock that is a FIFO is an error at once, where a read would wait for a writer.
func TestReadFIFO(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "ant.lock")
	if err := syscall.Mkfifo(fifo, 0o666); err != nil {
		t.Skip(err)
	}
	done := make(chan error, 1)
	go func() { _, err := ReadFile(fifo); done <- err }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "it is not a regular file") {
			t.Errorf("ReadFile of a FIFO: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ReadFile waited on a FIFO")
	}
}
