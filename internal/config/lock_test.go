package config

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestLock(t *testing.T) {
	old := LockPath
	t.Cleanup(func() { LockPath = old })
	LockPath = filepath.Join(t.TempDir(), "dnstm.lock")

	unlock, err := Lock(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(false, nil); !errors.Is(err, ErrBusy) {
		t.Fatalf("second lock: %v, want ErrBusy", err)
	}

	got := make(chan bool)
	waited := false
	go func() {
		unlock2, err := Lock(true, func() { waited = true })
		if err == nil {
			unlock2()
		}
		got <- err == nil
	}()
	select {
	case <-got:
		t.Fatal("a waiting lock was taken while held")
	case <-time.After(100 * time.Millisecond):
	}
	unlock()
	if !<-got || !waited {
		t.Fatal("the waiting lock was not taken once released")
	}
}

// A dnstm started by the lock holder acts under its lock.
func TestLockHeldByParent(t *testing.T) {
	old := LockPath
	t.Cleanup(func() { LockPath = old })
	LockPath = filepath.Join(t.TempDir(), "dnstm.lock")

	unlock, err := Lock(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	t.Setenv(lockHeldEnv, "1")
	child, err := Lock(false, nil)
	if err != nil {
		t.Fatalf("under the holder's lock: %v", err)
	}
	child()
}
