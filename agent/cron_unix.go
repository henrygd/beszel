//go:build unix

package agent

import (
	"os"
	"syscall"
)

// openCronFile opens a file for reading without following a final symlink
// (O_NOFOLLOW) and without blocking on a FIFO (O_NONBLOCK). The caller
// checks that the opened file is regular.
func openCronFile(name string) (*os.File, error) {
	return os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
}
