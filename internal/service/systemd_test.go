package service

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteUnit(t *testing.T) {
	dir := t.TempDir()
	unit := filepath.Join(dir, "a.service")
	for _, content := range []string{"one", "two"} {
		if err := writeUnit(unit, []byte(content)); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(unit); string(got) != content {
			t.Errorf("got %q, want %q", got, content)
		}
		if fi, err := os.Stat(unit); err != nil || fi.Mode().Perm() != 0644 {
			t.Errorf("mode %v, %v", fi.Mode(), err)
		}
	}
	// A masked unit stays masked.
	masked := filepath.Join(dir, "b.service")
	if err := os.Symlink(os.DevNull, masked); err != nil {
		t.Fatal(err)
	}
	if err := writeUnit(masked, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(masked); err != nil || target != os.DevNull {
		t.Errorf("the mask is gone: %q, %v", target, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Errorf("left behind: %v", entries)
	}
}
