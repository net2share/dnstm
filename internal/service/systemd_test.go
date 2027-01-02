package service

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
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
	relative, err := filepath.Rel(dir, os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	masked := filepath.Join(dir, "b.service")
	for _, mask := range []string{relative, os.DevNull} {
		os.Remove(masked)
		if err := os.Symlink(mask, masked); err != nil {
			t.Fatal(err)
		}
		if err := writeUnit(masked, []byte("x")); err != nil {
			t.Fatal(err)
		}
		if target, err := os.Readlink(masked); err != nil || target != mask {
			t.Errorf("the mask %s is gone: %q, %v", mask, target, err)
		}
	}
	// The admin's own file stays as it is.
	own, linked := filepath.Join(t.TempDir(), "own.service"), filepath.Join(dir, "c.service")
	if err := os.WriteFile(own, []byte("own"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(own, linked); err != nil {
		t.Fatal(err)
	}
	if err := writeUnit(linked, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(own); string(got) != "own" {
		t.Errorf("the admin's file has %q", got)
	}
	if got, _ := os.ReadFile(linked); string(got) != "x" {
		t.Errorf("the unit has %q", got)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 3 {
		t.Errorf("left behind: %v", entries)
	}
}

// fakeSystemctl logs its calls and, like systemctl, deletes a unit that is a
// link when it disables it, unless the unit is masked.
func fakeSystemctl(t *testing.T, enabledState string) (calls func() string) {
	t.Helper()
	bin, dir := t.TempDir(), t.TempDir()
	log := filepath.Join(bin, "calls")
	script := `#!/bin/sh
echo "$*" >> '` + log + `'
unit="` + dir + `/$2.service"
case "$1" in
disable) [ -L "$unit" ] && [ ! -c "$unit" ] && mv "$unit" '` + bin + `/deleted';;
is-enabled) echo ` + enabledState + `;;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	prev := UnitDir
	t.Cleanup(func() { UnitDir = prev })
	UnitDir = dir
	return func() string {
		data, _ := os.ReadFile(log)
		return strings.ReplaceAll(strings.TrimSpace(string(data)), "\n", ", ")
	}
}

// Disabling a service keeps a link that the admin put in place of its unit.
func TestDisableServiceKeepsLinks(t *testing.T) {
	elsewhere := filepath.Join(t.TempDir(), "own.service")
	if err := os.WriteFile(elsewhere, nil, 0644); err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct{ link, calls string }{
		"a file":  {"", "disable dnstm-a"},
		"a link":  {elsewhere, "disable dnstm-a, daemon-reload"},
		"masked":  {os.DevNull, "disable dnstm-a"},
		"missing": {"none", "disable dnstm-a"},
	} {
		t.Run(name, func(t *testing.T) {
			calls := fakeSystemctl(t, "enabled")
			path := GetServicePath("dnstm-a")
			var err error
			switch tt.link {
			case "none":
			case "":
				err = os.WriteFile(path, nil, 0644)
			default:
				err = os.Symlink(tt.link, path)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := DisableService("dnstm-a"); err != nil || calls() != tt.calls {
				t.Errorf("%v, called %q, want %q", err, calls(), tt.calls)
			}
			if target, err := os.Readlink(path); tt.link != "none" && target != tt.link {
				t.Errorf("the link is now %q, %v, want %q", target, err, tt.link)
			}
		})
	}
}

// systemctl calls a link to a file with another name an alias, whether it
// starts at boot or not.
func TestAliasEnabled(t *testing.T) {
	fakeSystemctl(t, "alias")
	const failed = "Names=dnstm-a.service\nActiveState=failed\nUnitFileState=alias"
	if IsServiceEnabled("dnstm-a") || parseStates(failed, 0)["dnstm-a"].Failing {
		t.Error("enabled without a link in multi-user.target.wants")
	}
	wants := filepath.Join(UnitDir, "multi-user.target.wants")
	if err := os.Mkdir(wants, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/srv/own.service", filepath.Join(wants, "dnstm-a.service")); err != nil {
		t.Fatal(err)
	}
	if !IsServiceEnabled("dnstm-a") || !parseStates(failed, 0)["dnstm-a"].Failing {
		t.Error("not enabled with a link in multi-user.target.wants")
	}
}

func TestParseStates(t *testing.T) {
	got := parseStates("ActiveState=active\nActiveEnterTimestampMonotonic=4000000\nNRestarts=0\nInvocationID=aa\nNames=one.service\n\n"+
		"NRestarts=12\nInvocationID=bb\nNames=admin.service alias.service\nActiveState=active\nActiveEnterTimestampMonotonic=9000000\n\n"+
		"Names=down.service\nNRestarts=3\nInvocationID=\nActiveState=activating\nActiveEnterTimestampMonotonic=10000000\n\n"+
		"Names=old-systemd.service\nActiveState=active\nActiveEnterTimestampMonotonic=10000000\n", 10*time.Second)
	linked := State{Active: true, Age: time.Second, Restarted: true, Run: "bb", Failing: true}
	want := map[string]State{"one": {Active: true, Age: 6 * time.Second, Run: "aa"}, "admin": linked, "alias": linked, "down": {Restarted: true, Failing: true}, "old-systemd": {Active: true}}
	if !maps.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestStateWord(t *testing.T) {
	const second = 1000000
	for name, tt := range map[string]struct{ show, want string }{
		"runs":                          {"ActiveState=active\nSubState=running\nNRestarts=0", "Running"},
		"crashed once, long ago":        {"ActiveState=active\nSubState=running\nNRestarts=3\nActiveEnterTimestampMonotonic=1", "Running"},
		"crashes, runs for a moment":    {"ActiveState=active\nSubState=running\nNRestarts=3\nActiveEnterTimestampMonotonic=" + strconv.Itoa(98*second), "Failing"},
		"crashed once, then stayed":     {"ActiveState=active\nSubState=running\nNRestarts=1\nActiveEnterTimestampMonotonic=" + strconv.Itoa(90*second), "Running"},
		"waits after its first crash":   {"ActiveState=activating\nSubState=auto-restart\nNRestarts=0", "Failing"},
		"waits, newer systemd":          {"ActiveState=activating\nSubState=auto-restart-queued\nNRestarts=0", "Failing"},
		"checks again before it starts": {"ActiveState=activating\nSubState=start-pre\nNRestarts=2", "Failing"},
		"checks before it starts":       {"ActiveState=activating\nSubState=start-pre\nNRestarts=0", "Stopped"},
		"systemd gave up":               {"ActiveState=failed\nUnitFileState=enabled", "Failing"},
		"gave up after crashes":         {"ActiveState=failed\nUnitFileState=enabled\nInactiveExitTimestampMonotonic=9\nActiveExitTimestampMonotonic=8\nExecMainExitTimestampMonotonic=7", "Failing"},
		"gave up when it was restarted": {"ActiveState=failed\nUnitFileState=enabled\nResult=start-limit-hit\nInactiveExitTimestampMonotonic=1\nActiveExitTimestampMonotonic=2\nExecMainExitTimestampMonotonic=3", "Failing"},
		"systemctl stop, ended badly":   {"ActiveState=failed\nUnitFileState=enabled\nInactiveExitTimestampMonotonic=1\nActiveExitTimestampMonotonic=2\nExecMainExitTimestampMonotonic=3", "Stopped"},
		"ended badly when stopped":      {"ActiveState=failed\nUnitFileState=disabled", "Stopped"},
		"stopped":                       {"ActiveState=inactive\nUnitFileState=disabled", "Stopped"},
		"unknown":                       {"ActiveState=inactive\nUnitFileState=", "Stopped"},
	} {
		if got := parseStates("Names=x.service\n"+tt.show, 100*time.Second)["x"].Word(); got != tt.want {
			t.Errorf("%s: %s, want %s", name, got, tt.want)
		}
	}
}

// A property that is not asked for would be read as empty, without an error.
func TestStatePropertiesAsked(t *testing.T) {
	src, err := os.ReadFile("systemd.go")
	if err != nil {
		t.Fatal(err)
	}
	read := regexp.MustCompile(`\bp\["(\w+)"\]`).FindAllStringSubmatch(string(src), -1)
	if len(read) == 0 {
		t.Fatal("no property found")
	}
	for _, m := range read {
		if !slices.Contains(strings.Split(stateProperties, ","), m[1]) {
			t.Errorf("%s is read, but not asked for", m[1])
		}
	}
}

// The menu asks for logs without this server's name. A journalctl that does not
// know the option gives them with it.
func TestServiceLogsWithoutHostname(t *testing.T) {
	for _, old := range []bool{false, true} {
		script := "#!/bin/sh\necho \"$*\"\n"
		if old {
			script += "case \"$*\" in *--no-hostname*) exit 1;; esac\n"
		}
		bin := t.TempDir()
		if err := os.WriteFile(filepath.Join(bin, "journalctl"), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
		const with, without = "-n 20 --no-pager -u a -u b\n", "-n 20 --no-pager -u a -u b --no-hostname\n"
		for hostname, want := range map[bool]string{true: with, false: without} {
			if old {
				want = with
			}
			if got, err := GetServiceLogs(20, hostname, "a", "b"); err != nil || got != want {
				t.Errorf("old %v, with the name %v: ran %q, %v, want %q", old, hostname, got, err, want)
			}
		}
	}
}
