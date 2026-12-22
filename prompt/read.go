package prompt

import (
	"errors"
	"io"
	"os"
	"syscall"
)

var ErrNotRegular = errors.New("not a regular file")

// ReadRegular reads a regular file, following symlinks. Anything else is refused before it is read: a device such as
// /dev/zero never ends, and a FIFO blocks. O_NONBLOCK keeps opening a FIFO from blocking; the check is on the opened
// file, so the path can't be swapped between the check and the read.
func ReadRegular(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrNotRegular
	}
	return io.ReadAll(f)
}
