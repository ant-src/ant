//go:build unix

package lib

import (
	"os"
	"syscall"
)

// openNoWait opens a file for reading without waiting for the writer of a named pipe.
const openNoWait = os.O_RDONLY | syscall.O_NONBLOCK
