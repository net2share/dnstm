package fsutil

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestReadRegularFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "key")
	if err := os.WriteFile(file, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadRegularFile(file); err != nil || string(got) != "data" {
		t.Fatalf("regular file: %q, %v", got, err)
	}
	if got, err := ReadRegularFileMax(file, 4); err != nil || string(got) != "data" {
		t.Errorf("just small enough: %q, %v", got, err)
	}
	if got, err := ReadRegularFileMax(file, 3); err == nil {
		t.Errorf("too large: %q", got)
	}

	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(fifo, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{fifo, link, dir} {
		done := make(chan error, 1)
		go func() { _, err := ReadRegularFile(p); done <- err }()
		select {
		case err := <-done:
			if err == nil || !strings.Contains(err.Error(), "not a regular file") {
				t.Errorf("%s: err = %v, want not a regular file", p, err)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: ReadRegularFile blocked", p)
		}
	}
	if _, err := ReadRegularFile(filepath.Join(dir, "missing")); !os.IsNotExist(err) {
		t.Errorf("missing file: err = %v", err)
	}
}
