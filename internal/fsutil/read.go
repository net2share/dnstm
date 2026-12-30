// Package fsutil holds file helpers shared by packages that read files a
// user names, such as key and certificate paths.
package fsutil

import (
	"fmt"
	"io"
	"math"
	"os"
	"syscall"
)

// ReadRegularFile reads path, refusing anything but a regular file. Opening
// does not block, so a FIFO or a device returns an error at once instead of
// waiting for a writer.
func ReadRegularFile(path string) ([]byte, error) {
	return ReadRegularFileMax(path, math.MaxInt64-1)
}

// ReadRegularFileMax is ReadRegularFile for a file that another user can
// write: one of more than most bytes is an error.
func ReadRegularFileMax(path string, most int64) ([]byte, error) {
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
	data, err := io.ReadAll(io.LimitReader(f, most+1))
	if err == nil && int64(len(data)) > most {
		return nil, fmt.Errorf("%s has more than %d bytes", path, most)
	}
	return data, err
}
