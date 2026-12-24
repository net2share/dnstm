package fsutil

import (
	"io/fs"
	"os"
	"syscall"
)

// Set by tests, these replace changing and reading who owns a file.
var (
	ChownHook func(path string, uid, gid int) error
	OwnerHook func(path string) (uid, gid int)
)

func chown(f *os.File, uid, gid int) error {
	if ChownHook != nil {
		return ChownHook(f.Name(), uid, gid)
	}
	return f.Chown(uid, gid)
}

// Lchown is os.Lchown.
func Lchown(path string, uid, gid int) error {
	if ChownHook != nil {
		return ChownHook(path, uid, gid)
	}
	return os.Lchown(path, uid, gid)
}

// Owner returns the owner and group of the file at path, which info
// describes.
func Owner(path string, info fs.FileInfo) (uid, gid int, ok bool) {
	if OwnerHook != nil {
		uid, gid = OwnerHook(path)
		return uid, gid, true
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(st.Uid), int(st.Gid), true
}
