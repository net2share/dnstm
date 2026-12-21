package system

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckReadableBy(t *testing.T) {
	uid, gid := os.Getuid(), os.Getgid()
	other := uid + 4242
	dir := t.TempDir()
	// t.TempDir creates its directories 0700; other users must be able to
	// enter them for the group and other cases.
	for _, d := range []string{filepath.Dir(dir), dir} {
		if err := os.Chmod(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	key := filepath.Join(dir, "sub", "server.key")
	if err := os.MkdirAll(filepath.Dir(key), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, []byte("k"), 0o640); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.key")
	if err := os.Symlink(key, link); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name     string
		path     string
		uid, gid int
		hidden   []string
		dirMode  os.FileMode
		wantErr  string
	}{
		{name: "owner can read", path: key, uid: uid, gid: gid, dirMode: 0o755},
		{name: "group can read", path: key, uid: other, gid: gid, dirMode: 0o755},
		{name: "others cannot read 0640", path: key, uid: other, gid: other, dirMode: 0o755, wantErr: "cannot read"},
		{name: "parent not searchable", path: key, uid: other, gid: gid, dirMode: 0o700, wantErr: "cannot enter"},
		{name: "hidden from services", path: key, uid: uid, gid: gid, hidden: []string{filepath.Dir(dir)}, dirMode: 0o755, wantErr: "cannot see"},
		{name: "symlink into a hidden dir", path: link, uid: uid, gid: gid, hidden: []string{filepath.Dir(key)}, dirMode: 0o755, wantErr: "cannot see"},
		{name: "prefix is not a parent", path: key, uid: uid, gid: gid, hidden: []string{filepath.Dir(key) + "x"}, dirMode: 0o755},
		{name: "missing file", path: filepath.Join(dir, "nope"), uid: uid, gid: gid, dirMode: 0o755, wantErr: "no such file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := os.Chmod(filepath.Dir(key), tt.dirMode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(filepath.Dir(key), 0o755) })
			err := checkReadableBy(tt.path, tt.uid, tt.gid, tt.hidden)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("unexpected error: %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("error = %v, want one containing %q", err, tt.wantErr)
			}
		})
	}
}
