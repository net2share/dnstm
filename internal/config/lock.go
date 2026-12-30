package config

import (
	"errors"
	"os"
	"syscall"
)

// LockPath is the file whose lock keeps two dnstm commands from changing
// the server at once. It is outside ConfigDir, which install creates and
// uninstall deletes while holding the lock. A variable so tests can use a
// scratch file.
var LockPath = "/run/dnstm.lock"

// lockHeldEnv, set to 1, tells a dnstm started by a lock holder (update
// running the new version) that it acts under that lock.
const lockHeldEnv = "DNSTM_LOCK_HELD"

// LockHeldEnv is the environment entry a lock holder gives the dnstm it
// starts and waits for.
func LockHeldEnv() string { return lockHeldEnv + "=1" }

// ErrBusy means another dnstm command holds the lock.
var ErrBusy = errors.New("another dnstm command is changing this server; try again when it has finished. It may also be a dnstm menu that waits for an answer")

// Lock takes the lock that keeps two dnstm commands from changing the
// server at once: their changes, made from the configuration each read,
// would collide (two tunnels on one port) or undo each other. With wait it
// waits for the lock, calling waiting first if it has to; without, it fails
// at once with ErrBusy. It returns the func that releases the lock.
func Lock(wait bool, waiting func()) (unlock func(), err error) {
	if os.Getenv(lockHeldEnv) == "1" {
		return func() {}, nil
	}
	f, err := os.OpenFile(LockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if !errors.Is(err, syscall.EWOULDBLOCK) || !wait {
			f.Close()
			if errors.Is(err, syscall.EWOULDBLOCK) {
				return nil, ErrBusy
			}
			return nil, err
		}
		if waiting != nil {
			waiting()
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			f.Close()
			return nil, err
		}
	}
	return func() { f.Close() }, nil
}
