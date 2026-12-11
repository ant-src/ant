//go:build !unix

package lib

import "os"

// openNoWait opens a file for reading; only Unix has named pipes among its files.
const openNoWait = os.O_RDONLY
