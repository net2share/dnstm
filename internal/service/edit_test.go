package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEditUnit(t *testing.T) {
	dir := t.TempDir()
	path, link := filepath.Join(dir, "a.service"), filepath.Join(dir, "link.service")
	if err := os.WriteFile(path, []byte("one two\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	drop := func(s string) string { return strings.ReplaceAll(s, " two", "") }
	for _, c := range []struct {
		name, path string
		changed    bool
		want       string
	}{
		{"missing", filepath.Join(dir, "none.service"), false, "one two\n"},
		{"link", link, false, "one two\n"},
		{"first time", path, true, "one\n"},
		{"again", path, false, "one\n"},
	} {
		changed, err := EditUnit(c.path, drop)
		if got, _ := os.ReadFile(path); err != nil || changed != c.changed || string(got) != c.want {
			t.Errorf("%s: %v, %v, the unit is %q; want %v and %q", c.name, changed, err, got, c.changed, c.want)
		}
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0644 {
		t.Errorf("the unit's mode: %v, %v", fi.Mode(), err)
	}
}
