package handlers

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/reverse"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/updater"
)

// updateBox has programs in a temporary folder, and a systemctl that logs what
// it restarts. A service runs if runs says so for the content of its program.
type updateBox struct {
	t   *testing.T
	log string
}

func newUpdateBox(t *testing.T, runs func(name, program string) bool) *updateBox {
	t.Helper()
	bin, oldBin, oldConfig, oldDelay, oldDownload := t.TempDir(), updater.BinDir, config.ConfigDir, healthCheckDelay, downloadBinaries
	t.Cleanup(func() {
		updater.BinDir, config.ConfigDir, healthCheckDelay, downloadBinaries = oldBin, oldConfig, oldDelay, oldDownload
	})
	updater.BinDir, config.ConfigDir, healthCheckDelay = t.TempDir(), t.TempDir(), 0
	downloadBinaries = func(updates []updater.BinaryUpdate, _ updater.StatusFunc) ([]updater.BinaryUpdate, error) {
		return updates, nil
	}
	b := &updateBox{t, filepath.Join(bin, "calls")}
	b.write(filepath.Join(bin, "systemctl"), `#!/bin/sh
case "$1" in
is-active) echo activating;;
restart) echo "$2" >> '`+b.log+`';;
show) [ "$3" = DropInPaths ] || echo "{ path=x ; argv[]=`+updater.BinDir+`/vaydns-server -domain $5 ; pid=0 }";;
esac
`)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	fakeStates(t, func(name string) service.State {
		program := "dnstt-server"
		if strings.HasPrefix(name, "dnstm-v") {
			program = "vaydns-server"
		}
		return service.State{Active: runs(name, b.program(program))}
	})
	return b
}

func (b *updateBox) write(path, content string) {
	b.t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0755), os.WriteFile(path, []byte(content), 0755)); err != nil {
		b.t.Fatal(err)
	}
}

// update returns an update of the program, which is in place, and downloaded.
func (b *updateBox) update(name string, services ...string) updater.BinaryUpdate {
	b.write(filepath.Join(updater.BinDir, name), "#!/bin/sh\n# old")
	b.write(filepath.Join(updater.BinDir, ".dnstm-update/new", name), "#!/bin/sh\n# new\ncase \"$*\" in -check*refused) echo no such setting >&2; exit 78;; esac")
	return updater.BinaryUpdate{Binary: binary.BinaryType(name), CurrentVersion: "v1", LatestVersion: "v2", AffectedServices: services}
}

// program returns "old" or "new".
func (b *updateBox) program(name string) string {
	data, _ := os.ReadFile(filepath.Join(updater.BinDir, name))
	if strings.Contains(string(data), "# new") {
		return "new"
	}
	return "old"
}

func (b *updateBox) restarts() string {
	data, _ := os.ReadFile(b.log)
	return strings.Join(strings.Fields(string(data)), " ")
}

func TestUpdateBinaries(t *testing.T) {
	always := func(string, string) bool { return true }
	onlyOld := func(names ...string) func(name, program string) bool {
		return func(name, program string) bool { return program == "old" || !slices.Contains(names, name) }
	}
	for name, tt := range map[string]struct {
		runs           func(name, program string) bool
		vaydns, dnstt  []string // the services that use them
		vay, dns       string   // the programs afterwards
		restarts, want string
	}{
		"all runs":  {always, []string{"dnstm-v1", "dnstm-v2"}, []string{"dnstm-d"}, "new", "new", "dnstm-v1 dnstm-v2 dnstm-d", ""},
		"no tunnel": {always, nil, nil, "new", "new", "", ""},
		// The others with that program go back too, those with another do not.
		"one does not run": {onlyOld("dnstm-v2"), []string{"dnstm-v1", "dnstm-v2"}, []string{"dnstm-d"}, "old", "new", "dnstm-v1 dnstm-v2 dnstm-d dnstm-v1 dnstm-v2",
			"vaydns-server is back at v1, because dnstm-v2 did not run with v2\nlook for the cause with 'journalctl -u dnstm-v2' before you update again"},
		// As a Shadowsocks tunnel: either program can be the reason.
		"it uses both": {onlyOld("dnstm-v1"), []string{"dnstm-v1"}, []string{"dnstm-v1", "dnstm-d"}, "old", "old", "dnstm-v1 dnstm-d dnstm-v1 dnstm-d",
			"vaydns-server is back at v1, because dnstm-v1 did not run with v2\ndnstt-server is back at v1, because dnstm-v1 did not run with v2\nlook for"},
		"one did not run before": {func(name, _ string) bool { return name != "dnstm-v2" }, []string{"dnstm-v1", "dnstm-v2"}, nil, "new", "new", "dnstm-v1 dnstm-v2",
			"services did not stay running: dnstm-v2"},
		"settings refused": {always, []string{"dnstm-v1", "dnstm-v-refused"}, []string{"dnstm-d"}, "old", "new", "dnstm-d",
			"vaydns-server stays at v1, as v2 does not start with the settings of tunnel 'v-refused': no such setting\nits tunnels still run;"},
		"refused, but did not run before": {func(name, _ string) bool { return name != "dnstm-v-refused" }, []string{"dnstm-v1", "dnstm-v-refused"}, nil, "new", "new",
			"dnstm-v1 dnstm-v-refused", "services did not stay running: dnstm-v-refused"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newUpdateBox(t, tt.runs)
			installed, err := updateBinaries([]updater.BinaryUpdate{b.update("vaydns-server", tt.vaydns...), b.update("dnstt-server", tt.dnstt...)}, func(string) {})
			if got := errorText(err); !strings.HasPrefix(got, tt.want) || (tt.want == "") != (got == "") {
				t.Errorf("got %q, want %q", got, tt.want)
			}
			if b.program("vaydns-server") != tt.vay || b.program("dnstt-server") != tt.dns {
				t.Errorf("in place: %s, %s", b.program("vaydns-server"), b.program("dnstt-server"))
			}
			if b.restarts() != tt.restarts {
				t.Errorf("restarted %q, want %q", b.restarts(), tt.restarts)
			}
			manifest, err := updater.LoadManifest()
			if err != nil {
				t.Fatal(err)
			}
			for program, now := range map[string]string{"vaydns-server": tt.vay, "dnstt-server": tt.dns} {
				if isNew := slices.ContainsFunc(installed, func(u updater.BinaryUpdate) bool { return string(u.Binary) == program }); isNew != (now == "new") || (manifest.GetVersion(program) == "v2") != isNew {
					t.Errorf("%s: installed %v, recorded %q", program, isNew, manifest.GetVersion(program))
				}
				if tried := manifest.GetVersion(program + " (did not work)"); (tried == "v2") != (now == "old") {
					t.Errorf("%s: tried in vain: %q", program, tried)
				}
			}
			if updater.CutOff() {
				t.Error("something is left behind")
			}
		})
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// The admin's connection may end during the download, which goes on.
func TestUpdateHangup(t *testing.T) {
	newUpdateBox(t, func(string, string) bool { return true }).write(config.GetConfigPath(), "{}")
	t.Cleanup(func() { held.sig = nil })
	downloads := 0
	downloadBinaries = func([]updater.BinaryUpdate, updater.StatusFunc) ([]updater.BinaryUpdate, error) {
		downloads++
		return nil, syscall.Kill(os.Getpid(), syscall.SIGHUP) // without a hold, it ends this test
	}
	ctx := &actions.Context{Values: map[string]any{"binaries": true, "force": true}, Output: &updateOutput{}}
	if err := HandleUpdate(ctx); err != nil || downloads != 1 {
		t.Errorf("%v, %d downloads", err, downloads)
	}
}

// The program comes back also if the tunnel does not run with either of them.
func TestUpdateBinariesStillDown(t *testing.T) {
	looks := 0
	b := newUpdateBox(t, func(string, string) bool { looks++; return looks == 1 || looks == 2 })
	_, err := updateBinaries([]updater.BinaryUpdate{b.update("vaydns-server", "dnstm-v1")}, func(string) {})
	if got := errorText(err); !strings.Contains(got, "is back at v1") || !strings.HasSuffix(got, "services did not stay running: dnstm-v1 (see journalctl -u dnstm-v1)") {
		t.Errorf("got %q", got)
	}
}

// Without an old program, there is nothing to put back.
func TestUpdateBinariesNoOld(t *testing.T) {
	b := newUpdateBox(t, func(_, program string) bool { return program == "old" })
	u := b.update("vaydns-server", "dnstm-v1")
	if err := os.Rename(filepath.Join(updater.BinDir, "vaydns-server"), filepath.Join(t.TempDir(), "x")); err != nil {
		t.Fatal(err)
	}
	if _, err := updateBinaries([]updater.BinaryUpdate{u}, func(string) {}); !strings.HasPrefix(errorText(err), "services did not stay running: dnstm-v1") || b.program("vaydns-server") != "new" {
		t.Errorf("got %v, %s", err, b.program("vaydns-server"))
	}
}

// The service of a way out runs on when its vaydns-client does not.
func TestUpdateBinariesWayOut(t *testing.T) {
	b := newUpdateBox(t, func(string, string) bool { return true })
	old := readReverseState
	t.Cleanup(func() { readReverseState = old })
	readReverseState = func(tag string) (*reversesvc.State, error) {
		if tag == "a" && b.program("vaydns-client") == "new" {
			return &reversesvc.State{Problem: reverse.ClientEnded + " (exit status 78), see its messages in the log"}, nil
		}
		return &reversesvc.State{Problem: "no answer from the other server"}, nil
	}
	_, err := updateBinaries([]updater.BinaryUpdate{b.update("vaydns-client", "dnstm-reverse@a", "dnstm-reverse@b")}, func(string) {})
	if !strings.HasPrefix(errorText(err), "vaydns-client is back at v1, because dnstm-reverse@a did not run with v2") || b.program("vaydns-client") != "old" {
		t.Errorf("got %v, %s", err, b.program("vaydns-client"))
	}
}

// Any command puts back the programs of an update that was cut off, unless it
// is still at work.
func TestUndoCutOffUpdate(t *testing.T) {
	b := newUpdateBox(t, func(name, _ string) bool { return name != "dnstm-v1" })
	oldLock := config.LockPath
	t.Cleanup(func() { config.LockPath = oldLock })
	config.LockPath = filepath.Join(t.TempDir(), "lock")
	u := b.update("vaydns-server")
	if err := u.Install(); err != nil {
		t.Fatal(err)
	}
	b.write(filepath.Join(config.ConfigDir, config.ConfigFile), `{"tunnels":[{"tag":"v1","transport":"vaydns"},{"tag":"v2","transport":"vaydns"},{"tag":"d","transport":"dnstt"}]}`)
	unlock, err := config.Lock(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	notes := &NoteWriter{W: io.Discard}
	if err := undoCutOffUpdate(notes); err != nil || b.program("vaydns-server") != "new" || notes.Wrote {
		t.Errorf("an update is at work: %v, %s", err, b.program("vaydns-server"))
	}
	unlock()
	var out strings.Builder
	if err := undoCutOffUpdate(&NoteWriter{W: &out}); err != nil || b.program("vaydns-server") != "old" || b.restarts() != "dnstm-v1" || !strings.Contains(out.String(), "was cut off") {
		t.Errorf("cut off: %v, %s, restarted %q, said %q", err, b.program("vaydns-server"), b.restarts(), out.String())
	}
	out.Reset()
	if err := undoCutOffUpdate(&NoteWriter{W: &out}); err != nil || out.Len() != 0 {
		t.Errorf("once more: %v, said %q", err, out.String())
	}
}
