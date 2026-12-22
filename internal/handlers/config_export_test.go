package handlers

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteExport(t *testing.T) {
	dir := t.TempDir()

	// An existing world-readable file is tightened before the data is written.
	p := filepath.Join(dir, "old.json")
	if err := os.WriteFile(p, []byte("a much longer old content"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := writeExport(p, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(p)
	got, _ := os.ReadFile(p)
	if fi.Mode().Perm() != 0640 || string(got) != "{}" {
		t.Errorf("existing file: mode %o, content %q", fi.Mode().Perm(), got)
	}

	// A symlink is followed, as before, and its target tightened.
	target := filepath.Join(dir, "target.json")
	os.WriteFile(target, nil, 0644)
	link := filepath.Join(dir, "link.json")
	os.Symlink(target, link)
	if err := writeExport(link, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the symlink was replaced")
	}
	if fi, _ := os.Stat(target); fi.Mode().Perm() != 0640 {
		t.Errorf("symlink target mode %o", fi.Mode().Perm())
	}

	// A stricter mode is kept.
	strict := filepath.Join(dir, "strict.json")
	os.WriteFile(strict, []byte("old"), 0600)
	if err := writeExport(strict, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(strict); fi.Mode().Perm() != 0600 {
		t.Errorf("0600 file became %o", fi.Mode().Perm())
	}

	// A new file is created 0640 (under a umask of at most 027).
	n := filepath.Join(dir, "new.json")
	if err := writeExport(n, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(n); fi.Mode().Perm()&^0640 != 0 {
		t.Errorf("new file mode %o", fi.Mode().Perm())
	}

	// A device is written without a chmod.
	if err := writeExport(os.DevNull, []byte("{}")); err != nil {
		t.Errorf("/dev/null: %v", err)
	}
}
