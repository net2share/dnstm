package fsutil

import "os"

// ChownHook, set by tests, gets the ownership a file at path would be
// given.
var ChownHook func(path string, uid, gid int) error

func chown(f *os.File, path string, uid, gid int) error {
	if ChownHook != nil {
		return ChownHook(path, uid, gid)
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
