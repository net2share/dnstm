package system

import (
	"errors"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestCheckNotHidden(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")       // a hidden directory
	srv := filepath.Join(dir, "srv")         // a visible one
	varHome := filepath.Join(dir, "varhome") // where a symlinked hidden dir points
	for _, d := range []string{home, srv, varHome, filepath.Join(dir, "home2")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{filepath.Join(home, "k"), filepath.Join(srv, "k"), filepath.Join(varHome, "k"), filepath.Join(dir, "home2", "k")} {
		if err := os.WriteFile(f, []byte("k"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustLink := func(target, link string) string {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		return link
	}
	intoHome := mustLink(filepath.Join(home, "k"), filepath.Join(srv, "into-home"))
	fromHome := mustLink(filepath.Join(srv, "k"), filepath.Join(home, "from-srv"))
	homeLink := mustLink(varHome, filepath.Join(dir, "homelink"))

	tests := []struct {
		name   string
		path   string
		hidden []string
		hide   bool
	}{
		{"visible", filepath.Join(srv, "k"), []string{home}, false},
		{"under a hidden dir", filepath.Join(home, "k"), []string{home}, true},
		{"the hidden dir itself", home, []string{home}, true},
		{"a name sharing the prefix", filepath.Join(dir, "home2", "k"), []string{home}, false},
		{"symlink into a hidden dir", intoHome, []string{home}, true},
		{"configured under a hidden dir, target outside", fromHome, []string{home}, true},
		{"hidden dir is a symlink", filepath.Join(varHome, "k"), []string{homeLink}, true},
		{"missing file outside", filepath.Join(srv, "nope"), []string{home}, false},
		{"missing file inside", filepath.Join(home, "nope"), []string{home}, true},
		{"nothing hidden", filepath.Join(home, "k"), nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkNotHidden(tt.path, tt.hidden)
			if tt.hide != (err != nil) {
				t.Fatalf("checkNotHidden(%s) = %v, want hidden=%v", tt.path, err, tt.hide)
			}
			if err != nil && !strings.Contains(err.Error(), "cannot see") {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

func TestUseraddArgs(t *testing.T) {
	got := strings.Join(useraddArgs("dnstm", false), " ")
	if want := "--system --no-create-home --shell /usr/sbin/nologin --user-group dnstm"; got != want {
		t.Errorf("no group: %q, want %q", got, want)
	}
	got = strings.Join(useraddArgs("dnstm", true), " ")
	if want := "--system --no-create-home --shell /usr/sbin/nologin --gid=dnstm dnstm"; got != want {
		t.Errorf("group exists: %q, want %q", got, want)
	}
}

func TestRegroup(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "tunnels", "a"), 0750)
	os.WriteFile(filepath.Join(root, "tunnels", "a", "server.key"), nil, 0600)
	os.Symlink("/etc/passwd", filepath.Join(root, "link"))
	uid, gid := os.Getuid(), os.Getgid()

	var got []string
	record := func(p string, u, g int) error {
		if u != -1 || g != 4242 {
			t.Errorf("chown(%s, %d, %d)", p, u, g)
		}
		rel, _ := filepath.Rel(root, p)
		got = append(got, rel)
		return nil
	}
	if err := regroup(root, uid, gid, 4242, record); err != nil {
		t.Fatal(err)
	}
	// Everything here is ours; the symlink itself is regrouped, not its target.
	want := []string{".", "link", "tunnels", "tunnels/a", "tunnels/a/server.key"}
	if !slices.Equal(got, want) {
		t.Errorf("regrouped %v, want %v", got, want)
	}

	got = nil
	if err := regroup(root, uid, gid+1, 4242, record); err != nil || len(got) != 0 {
		t.Errorf("files with another group were regrouped: %v, %v", got, err)
	}
	if err := regroup(root, uid+1, gid, 4242, record); err != nil || len(got) != 0 {
		t.Errorf("files of another owner were regrouped: %v, %v", got, err)
	}
}

func TestRegroupSymlinkedRootAndVanishedFiles(t *testing.T) {
	real := t.TempDir()
	os.WriteFile(filepath.Join(real, "a"), nil, 0600)
	os.WriteFile(filepath.Join(real, "b"), nil, 0600)
	link := filepath.Join(t.TempDir(), "dnstm")
	os.Symlink(real, link)

	var got []string
	chown := func(p string, _, _ int) error {
		got = append(got, filepath.Base(p))
		if filepath.Base(p) == "a" {
			os.Remove(filepath.Join(real, "b")) // removed while the walk runs
		}
		return nil
	}
	if err := regroup(link, os.Getuid(), os.Getgid(), 4242, chown); err != nil {
		t.Fatalf("a file removed meanwhile failed the walk: %v", err)
	}
	// The walk follows the symlinked root, and skips the file removed meanwhile.
	if want := []string{filepath.Base(real), "a"}; !slices.Equal(got, want) {
		t.Errorf("regrouped %v, want %v", got, want)
	}
}

func TestRegroupMissingRoot(t *testing.T) {
	if err := regroup(filepath.Join(t.TempDir(), "absent"), 0, 0, 1, nil); err != nil {
		t.Fatalf("a missing root failed: %v", err)
	}
}

// It needs root, as in a container: others cannot take the rights of a user.
func TestOpenAs(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("not root")
	}
	dir := t.TempDir()
	for _, d := range []string{dir, filepath.Dir(dir)} { // both are this test's own
		if err := os.Chmod(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	nobody, err := user.Lookup("nobody")
	if err != nil {
		t.Skip(err)
	}
	gid, _ := strconv.Atoi(nobody.Gid)
	// As with a group that is not in /etc/group.
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "id"), []byte("#!/bin/sh\n[ \"$*\" = '-G nobody' ] && echo "+nobody.Gid+" 54321\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	for _, c := range []struct {
		name string
		mode os.FileMode
		gid  int
		want error
	}{{"public", 0644, 0, nil}, {"root's", 0600, 0, fs.ErrPermission}, {"of the group", 0640, gid, nil}, {"of another group of the user", 0640, 54321, nil}, {"of root's group", 0640, 0, fs.ErrPermission}} {
		path := filepath.Join(dir, c.name)
		if err := os.WriteFile(path, nil, c.mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(path, 0, c.gid); err != nil {
			t.Fatal(err)
		}
		if err := openAs(nobody, path); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
		if f, err := os.Open(path); err != nil {
			t.Errorf("%s: root cannot open it afterwards: %v", c.name, err)
		} else {
			f.Close()
		}
	}
}
