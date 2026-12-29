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
		want       string
	}{
		{"missing", filepath.Join(dir, "none.service"), "one two\n"},
		{"link", link, "one two\n"},
		{"first time", path, "one\n"},
		{"again", path, "one\n"},
	} {
		err := EditUnit(c.path, drop)
		if got, _ := os.ReadFile(path); err != nil || string(got) != c.want {
			t.Errorf("%s: %v, the unit is %q; want %q", c.name, err, got, c.want)
		}
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0644 {
		t.Errorf("the unit's mode: %v, %v", fi.Mode(), err)
	}
}
