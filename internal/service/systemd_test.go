package service

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"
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

func TestParseStates(t *testing.T) {
	got := parseStates("ActiveState=active\nActiveEnterTimestampMonotonic=4000000\nNRestarts=0\nInvocationID=aa\nNames=one.service\n\n"+
		"NRestarts=12\nInvocationID=bb\nNames=admin.service alias.service\nActiveState=active\nActiveEnterTimestampMonotonic=9000000\n\n"+
		"Names=down.service\nNRestarts=3\nInvocationID=\nActiveState=activating\nActiveEnterTimestampMonotonic=10000000\n\n"+
		"Names=old-systemd.service\nActiveState=active\nActiveEnterTimestampMonotonic=10000000\n", 10*time.Second)
	linked := State{Active: true, Age: time.Second, Restarted: true, Run: "bb"}
	want := map[string]State{"one": {Active: true, Age: 6 * time.Second, Run: "aa"}, "admin": linked, "alias": linked, "down": {Restarted: true}, "old-systemd": {Active: true}}
	if !maps.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
}
