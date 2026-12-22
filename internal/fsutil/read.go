// Package fsutil holds file helpers shared by packages that read files a
// user names, such as key and certificate paths.
package fsutil

import (
	"fmt"
	"io"
	"os"
	"syscall"
)

// ReadRegularFile reads path, refusing anything but a regular file. Opening
// does not block, so a FIFO or a device returns an error at once instead of
// waiting for a writer.
func ReadRegularFile(path string) ([]byte, error) {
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
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	return io.ReadAll(f)
}
