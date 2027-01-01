package service

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const tunnelsDir = "/etc/dnstm/tunnels/"

// tunnelUnit is the unit of a tunnel that reads these files.
func tunnelUnit(reads ...string) *ServiceConfig {
	return &ServiceConfig{Name: "dnstm-tag", User: "u", Group: "g", Command: []string{"/bin/x"},
		HiddenDir: "/etc/dnstm", VisiblePaths: []string{tunnelsDir + "tag"}, ReadOnlyPaths: reads}
}

func TestSeparation(t *testing.T) {
	const hide = "TemporaryFileSystem=/etc/dnstm:ro\nBindReadOnlyPaths=-/etc/dnstm/tunnels/tag\n"
	for name, c := range map[string]struct {
		cfg  *ServiceConfig
		want string
	}{
		"own key":                      {tunnelUnit(tunnelsDir + "tag/server.key"), hide},
		"key elsewhere":                {tunnelUnit("/srv/keys/a.key", "/etc/dnstm-keys/a.key"), hide},
		"key of another tunnel":        {tunnelUnit(tunnelsDir + "other/server.key"), hide + "BindReadOnlyPaths=-/etc/dnstm/tunnels/other/server.key\n"},
		"tag that begins with another": {tunnelUnit(tunnelsDir + "tag2/server.key"), hide + "BindReadOnlyPaths=-/etc/dnstm/tunnels/tag2/server.key\n"},
		"colon and percent":            {tunnelUnit("/etc/dnstm/a:%b.key"), hide + `BindReadOnlyPaths=-/etc/dnstm/a\:%%b.key` + "\n"},
		"not a tunnel":                 {&ServiceConfig{ReadOnlyPaths: []string{"/etc/dnstm"}}, ""},
	} {
		if got, err := separation(c.cfg); err != nil || got != c.want {
			t.Errorf("%s: %v, got\n%s\nwant\n%s", name, err, got, c.want)
		}
	}
	if _, err := separation(tunnelUnit("/etc/dnstm/a b.key")); err == nil {
		t.Error("a path with a space was accepted")
	}
}

// useUnits puts a temporary directory in place of the units, and a systemctl
// that does nothing.
func useUnits(t *testing.T, canSeparate bool) {
	t.Helper()
	bin, dir, can := t.TempDir(), UnitDir, CanSeparate
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Cleanup(func() { UnitDir, CanSeparate = dir, can })
	UnitDir, CanSeparate = t.TempDir(), func() bool { return canSeparate }
}

func readUnit(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(GetServicePath(name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// An older unit gets exactly what a new one has, once, and can go back.
func TestSeparateOlderUnit(t *testing.T) {
	cfg := tunnelUnit(tunnelsDir+"tag/server.key", tunnelsDir+"other/server.key")
	want, err := RenderUnit(cfg)
	if err != nil {
		t.Fatal(err)
	}
	useUnits(t, false)
	if err := CreateGenericService(cfg); err != nil {
		t.Fatal(err)
	}
	old := readUnit(t, cfg.Name)
	if old == want || strings.Contains(old, "TemporaryFileSystem=") {
		t.Fatalf("the older unit has the settings:\n%s", old)
	}
	for _, step := range []struct {
		name string
		undo bool
		want string
	}{{"first", false, want}, {"again", false, want}, {"undo", true, old}, {"undo again", true, old}} {
		before, err := readUnit(t, cfg.Name), error(nil)
		if step.undo {
			var undone bool
			if undone, err = UndoSeparate(cfg.Name, cfg.HiddenDir); undone != (before == want) {
				t.Errorf("%s: undone %v", step.name, undone)
			}
		} else {
			err = Separate(cfg)
		}
		if got := readUnit(t, cfg.Name); err != nil || got != step.want {
			t.Errorf("%s: %v, got\n%s\nwant\n%s", step.name, err, got, step.want)
		}
	}

	const own = "[Service]\nPrivateTmp=yes\nTemporaryFileSystem=/var:ro\nBindReadOnlyPaths=-/var/a\n"
	if err := os.WriteFile(GetServicePath(cfg.Name), []byte(own), 0644); err != nil {
		t.Fatal(err)
	}
	if err := Separate(cfg); err != nil || !strings.Contains(readUnit(t, cfg.Name), "TemporaryFileSystem=/etc/dnstm:ro\n") {
		t.Errorf("beside a setting of the admin: %v\n%s", err, readUnit(t, cfg.Name))
	}
	if undone, err := UndoSeparate(cfg.Name, cfg.HiddenDir); !undone || err != nil || readUnit(t, cfg.Name) != own {
		t.Errorf("a setting of the admin: %v, %v\n%s", undone, err, readUnit(t, cfg.Name))
	}
}

// A key behind links must be there as well, and each link on the way.
func TestSeparateLinks(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	links := map[string]string{
		filepath.Join(outside, "a.key"): filepath.Join(dir, "current/a.key"),
		filepath.Join(dir, "current"):   "v1",
		filepath.Join(dir, "v1/a.key"):  "../keys/a.key",
		filepath.Join(dir, "loop"):      "loop",
	}
	for _, sub := range []string{"v1", "keys"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range links {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	useUnits(t, true)
	cfg := tunnelUnit(filepath.Join(outside, "a.key"), filepath.Join(dir, "loop"))
	cfg.HiddenDir, cfg.VisiblePaths = dir, nil
	if err := CreateGenericService(cfg); err != nil {
		t.Fatal(err)
	}
	var got []string
	for line := range strings.Lines(readUnit(t, cfg.Name)) {
		if p, ok := strings.CutPrefix(line, "BindReadOnlyPaths=-"+dir+"/"); ok {
			got = append(got, strings.TrimSpace(p))
		}
	}
	if want := []string{"current/a.key", "v1/a.key", "keys/a.key", "loop"}; !slices.Equal(got, want) {
		t.Errorf("visible: %q, want %q", got, want)
	}
}

func TestProgram(t *testing.T) {
	const odd = `/opt/100% "my" $x\y`
	useUnits(t, true)
	for unit, want := range map[string]string{
		"[Service]\nExecStartPre=/bin/a\nExecStart=\"/opt/x y\" \"-v\"\n": "/opt/x y",
		"[Service]\nExecStart=\"/opt/x\" \"-v\"\n":                        "/opt/x",
		"[Service]\nExecStart=/opt/x -v\n":                                "/opt/x",
		"[Service]\nExecStart=/opt/x\nExecStop=/bin/a\n":                  "/opt/x",
		"[Service]\nExecStart=" + QuoteExecArg(odd) + " \"-v\"\n":         odd,
		"[Service]\n": "",
	} {
		if err := os.WriteFile(GetServicePath("dnstm-tag"), []byte(unit), 0644); err != nil {
			t.Fatal(err)
		}
		if got := Program("dnstm-tag"); got != want {
			t.Errorf("%q: %q, want %q", unit, got, want)
		}
	}
	if got := Program("dnstm-none"); got != "" {
		t.Errorf("no unit: %q", got)
	}
}
