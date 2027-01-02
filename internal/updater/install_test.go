package updater

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
)

const server = binary.BinaryVayDNSServer

// useBinDir has programs and the manifest in temporary folders, with an old
// vaydns-server in place, and returns an update of it that is downloaded.
func useBinDir(t *testing.T) BinaryUpdate {
	t.Helper()
	oldBin, oldConfig := BinDir, config.ConfigDir
	t.Cleanup(func() { BinDir, config.ConfigDir = oldBin, oldConfig })
	BinDir, config.ConfigDir = t.TempDir(), t.TempDir()
	u := BinaryUpdate{Binary: server, CurrentVersion: "v0.1.0", LatestVersion: binary.DefaultBinaries[server].PinnedVersion}
	writeProgram(t, u.path(), "old")
	writeProgram(t, u.newPath(), "new")
	return u
}

func writeProgram(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0755); err != nil {
		t.Fatal(err)
	}
}

func content(path string) string {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "missing"
	}
	return string(data)
}

func TestInstallAndPutBack(t *testing.T) {
	u := useBinDir(t)
	if err := os.Chmod(u.newPath(), binary.RunOnly); err != nil {
		t.Fatal(err)
	}
	if u.Replaced() {
		t.Error("replaced before Install")
	}
	if err := u.Install(); err != nil || content(u.path()) != "new" || !u.Replaced() {
		t.Fatalf("installed: %v, %s", err, content(u.path()))
	}
	if fi, _ := os.Stat(u.path()); fi.Mode().Perm() != binary.RunOnly {
		t.Errorf("the mode is now %v", fi.Mode())
	}
	if err := u.PutBack(); err != nil || content(u.path()) != "old" || u.Replaced() {
		t.Errorf("put back: %v, %s", err, content(u.path()))
	}

	// A program that was missing has no way back.
	missing := BinaryUpdate{Binary: binary.BinaryDNSTTServer}
	writeProgram(t, missing.newPath(), "new")
	if err := missing.Install(); err != nil || content(missing.path()) != "new" || missing.Replaced() {
		t.Errorf("missing: %v, %s", err, content(missing.path()))
	}
}

// Only what dnstm has installed for its services gets the mode.
func TestMakeRunOnly(t *testing.T) {
	useBinDir(t)
	m := NewManifest()
	for _, name := range []string{"dnstt-server", "vaydns-server", "ssserver", "sshtun-user"} {
		m.SetVersion(name, "v1.2.3")
	}
	if err := m.Save(); err != nil {
		t.Fatal(err)
	}
	want := map[string]os.FileMode{"dnstt-server": binary.RunOnly, "vaydns-server": binary.RunOnly, "sshtun-user": 0755, "slipstream-server": 0755, "own": 0755} // ssserver is missing
	for name := range want {
		writeProgram(t, filepath.Join(BinDir, name), "\x7fELF")
	}
	if err := MakeRunOnly(); err != nil {
		t.Error(err)
	}
	for name, mode := range want {
		if !binary.IsSupported(binary.BinaryType(name)) {
			continue
		}
		if fi, err := os.Stat(filepath.Join(BinDir, name)); err != nil || fi.Mode().Perm() != mode {
			t.Errorf("%s: %v, %v; want %o", name, fi.Mode(), err, mode)
		}
	}
}

// A download replaces nothing, and one that fails does not keep the others.
func TestDownloadBinaryUpdates(t *testing.T) {
	u := useBinDir(t)
	defer func(d func(string, BinaryUpdate) error, load func() (*config.Config, error), active, up func(string) bool) {
		download, loadConfig, isServiceRunning, gaveUp = d, load, active, up
	}(download, loadConfig, isServiceRunning, gaveUp)
	loadConfig = func() (*config.Config, error) {
		return &config.Config{Tunnels: []config.TunnelConfig{
			{Tag: "runs", Transport: config.TransportVayDNS}, {Tag: "stopped", Transport: config.TransportVayDNS}, {Tag: "gave-up", Transport: config.TransportVayDNS}, {Tag: "other", Transport: config.TransportDNSTT},
		}}, nil
	}
	isServiceRunning = func(name string) bool { return name != "dnstm-stopped" && name != "dnstm-gave-up" }
	gaveUp = func(name string) bool { return name == "dnstm-gave-up" }
	download = func(dir string, u BinaryUpdate) error {
		if u.Binary == binary.BinaryDNSTTServer {
			return errors.New("no network")
		}
		writeProgram(t, filepath.Join(dir, string(u.Binary)), "downloaded")
		return nil
	}
	u.AffectedServices = []string{"dnstm-stopped"} // as it was before the question
	ready, err := DownloadBinaryUpdates([]BinaryUpdate{{Binary: binary.BinaryDNSTTServer}, u}, nil)
	if err == nil || err.Error() != "dnstt-server: no network" {
		t.Errorf("got %v", err)
	}
	if len(ready) != 1 || ready[0].Binary != server || !slices.Equal(ready[0].AffectedServices, []string{"dnstm-runs", "dnstm-gave-up"}) {
		t.Errorf("ready: %+v", ready)
	}
	if content(u.path()) != "old" || content(u.newPath()) != "downloaded" {
		t.Errorf("in place: %s, beside it: %s", content(u.path()), content(u.newPath()))
	}

	// Without a config there is no tunnel. With a broken one, nobody knows.
	loadConfig = config.Load
	if ready, err := DownloadBinaryUpdates([]BinaryUpdate{u}, nil); len(ready) != 1 || err != nil {
		t.Errorf("no config: %+v, %v", ready, err)
	}
	writeProgram(t, config.GetConfigPath(), "{,")
	if ready, err := DownloadBinaryUpdates([]BinaryUpdate{u}, nil); len(ready) != 0 || err == nil {
		t.Errorf("a broken config: %+v, %v", ready, err)
	}
}

// A new program can be the cure for a service that keeps crashing or that
// systemd gave up on. One that the admin stopped stays stopped, also if it
// ended with an error.
func TestRestartRunning(t *testing.T) {
	bin := t.TempDir()
	writeProgram(t, filepath.Join(bin, "systemctl"), `#!/bin/sh
case "$1 ${2#dnstm-}" in
"is-active runs") echo active;;
"is-active crashes") echo activating;;
"is-active gave-up"|"is-active ended-badly"|"is-active stop-failed") echo failed;;
show*) case "$4" in
	dnstm-gave-up*) printf "Names=$4\nActiveState=failed\nUnitFileState=enabled\n";;
	dnstm-stop-failed*) printf "Names=$4\nActiveState=failed\nUnitFileState=enabled\nInactiveExitTimestampMonotonic=1\nActiveExitTimestampMonotonic=2\nExecMainExitTimestampMonotonic=3\n";;
	esac;;
is-active*) echo inactive;;
"is-enabled ended-badly") echo disabled;;
is-enabled*) echo enabled;;
esac
`)
	t.Setenv("PATH", bin)
	var all []string
	cfg := &config.Config{}
	for _, tag := range []string{"runs", "crashes", "gave-up", "ended-badly", "stop-failed", "stopped"} {
		cfg.Tunnels = append(cfg.Tunnels, config.TunnelConfig{Tag: tag, Transport: config.TransportVayDNS})
		all = append(all, "dnstm-"+tag)
	}
	defer func(old func() (*config.Config, error)) { loadConfig = old }(loadConfig)
	loadConfig = func() (*config.Config, error) { return cfg, nil }
	want := []string{"dnstm-runs", "dnstm-crashes", "dnstm-gave-up"}
	if got := GetActiveServicesForBinary(server); !slices.Equal(got, want) {
		t.Errorf("an update of their program affects %q; want %q", got, want)
	}
	if got, err := RestartRunning(all, nil); err != nil || !slices.Equal(got, want) {
		t.Errorf("restarted %q, %v; want %q", got, err, want)
	}
}

func TestCheckSettings(t *testing.T) {
	u := useBinDir(t)
	defer func(old func(string) []string, wait time.Duration) { execStart, checkTimeout = old, wait }(execStart, checkTimeout)
	checkTimeout = time.Second
	for name, tt := range map[string]struct {
		binary       binary.BinaryType
		path, script string
		want         string
	}{
		"takes them":      {server, u.path(), `[ "$*" = "-check -udp 127.0.0.1:5310 -mtu 700" ]`, ""},
		"refuses, logged": {server, u.path(), `echo 'time="2027-01-01 10:00:00" level=fatal msg="-mtu must be \"730\""' >&2; exit 78`, `-mtu must be "730"`},
		"refuses, usage":  {server, u.path(), `echo; echo "flag provided but not defined: -mtu" >&2; echo Usage: >&2; exit 78`, "flag provided but not defined: -mtu"},
		"says nothing":    {server, u.path(), `exit 3`, "exit status 3"},
		"own program":     {server, "/opt/vaydns-server", `exit 78`, ""},
		"unknown command": {server, "", `exit 78`, ""},
		"too slow":        {server, u.path(), `exec sleep 5`, ""},
		"cannot tell":     {binary.BinaryDNSTTServer, filepath.Join(BinDir, "dnstt-server"), `exit 78`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			u := u
			u.Binary = tt.binary
			writeProgram(t, u.newPath(), "#!/bin/sh\n"+tt.script+"\n")
			execStart = func(string) []string {
				if tt.path == "" {
					return nil
				}
				return []string{tt.path, "-udp", "127.0.0.1:5310", "-mtu", "700"}
			}
			got := ""
			if err := u.CheckSettings("dnstm-a"); err != nil {
				got = err.Error()
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
	// If the old program is gone, none could stay.
	writeProgram(t, u.newPath(), "#!/bin/sh\nexit 78\n")
	execStart = func(string) []string { return []string{u.path()} }
	if err := os.Remove(u.path()); err != nil {
		t.Fatal(err)
	}
	if err := u.CheckSettings("dnstm-a"); err != nil {
		t.Errorf("without an old program: %v", err)
	}
}

// The command line comes from systemd. What an admin has changed may look
// different there.
func TestExecStart(t *testing.T) {
	bin := t.TempDir()
	show := "{ path=/usr/local/bin/vaydns-server ; argv[]=/usr/local/bin/vaydns-server -udp 127.0.0.1:53 -mtu 700 ; ignore_errors=no ; start_time=[n/a] ; pid=0 }"
	writeProgram(t, filepath.Join(bin, "systemctl"), `#!/bin/sh
case "$3 $5" in
"DropInPaths dnstm-a") echo '`+filepath.Join(bin, "limit.conf")+`';;
"DropInPaths dnstm-changed") echo '`+filepath.Join(bin, "limit.conf")+" "+filepath.Join(bin, "command.conf")+`';;
"DropInPaths dnstm-gone") echo /gone.conf;;
"DropInPaths dnstm-broken") exit 1;;
"ExecStart dnstm-a"|"ExecStart dnstm-changed"|"ExecStart dnstm-gone"|"ExecStart dnstm-broken") echo '`+show+`';;
"ExecStart dnstm-edited") echo '`+strings.Replace(show, "700", "${MTU}", 1)+`';;
esac
`)
	t.Setenv("PATH", bin)
	writeProgram(t, filepath.Join(bin, "limit.conf"), "[Service]\nLimitNOFILE=4096\n") // some systems have one for all services
	writeProgram(t, filepath.Join(bin, "command.conf"), "[Service]\nExecStart=\nExecStart=/usr/local/bin/vaydns-server -mtu 800\n")
	for _, name := range []string{"dnstm-changed", "dnstm-gone", "dnstm-broken", "dnstm-edited"} {
		if got := execStart(name); got != nil {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := strings.Join(execStart("dnstm-a"), "|"); got != "/usr/local/bin/vaydns-server|-udp|127.0.0.1:53|-mtu|700" {
		t.Errorf("got %q", got)
	}
	if got := execStart("dnstm-b"); len(got) != 0 {
		t.Errorf("an unknown service: %q", got)
	}
}

// What was tried in vain is offered again, with a note.
func TestFinishBinaryUpdates(t *testing.T) {
	u := useBinDir(t)
	offered := func() (undone, offered bool) {
		for _, o := range checkBinaryUpdates(must(LoadManifest())) {
			if o.Binary == server {
				return o.Undone, true
			}
		}
		return false, false
	}
	m := NewManifest()
	m.SetVersion(string(server), u.CurrentVersion)
	if err := m.Save(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DNSTM_VAYDNS_SERVER_PATH", u.path()) // where checkBinaryUpdates finds it
	if undone, ok := offered(); undone || !ok {
		t.Errorf("before: undone %v, offered %v", undone, ok)
	}
	if err := FinishBinaryUpdates(nil, []BinaryUpdate{u}); err != nil || CutOff() {
		t.Fatalf("undone: %v, left behind: %v", err, CutOff())
	}
	if undone, ok := offered(); !undone || !ok {
		t.Errorf("undone: undone %v, offered %v", undone, ok)
	}
	if v := must(LoadManifest()).GetVersion(string(server)); v != u.CurrentVersion {
		t.Errorf("undone: version %s", v)
	}

	writeProgram(t, u.newPath(), "new")
	if err := u.Install(); err != nil {
		t.Fatal(err)
	}
	if err := FinishBinaryUpdates([]BinaryUpdate{u}, nil); err != nil || CutOff() || content(u.path()) != "new" {
		t.Errorf("installed: %v, left behind: %v, %s", err, CutOff(), content(u.path()))
	}
	if undone, ok := offered(); undone || ok {
		t.Errorf("installed: undone %v, offered %v", undone, ok)
	}
	if m := must(LoadManifest()); len(m.m.Versions) != 1 {
		t.Errorf("installed: %v", m.m.Versions)
	}
}

func must(m *VersionManifest, err error) *VersionManifest {
	if err != nil {
		panic(err)
	}
	return m
}

func TestUndoCutOffUpdate(t *testing.T) {
	u := useBinDir(t)
	// During the download, nothing has changed yet.
	if back, err := UndoCutOffUpdate(); err != nil || len(back) != 0 || CutOff() || content(u.path()) != "old" {
		t.Errorf("only downloaded: %v, %v, left behind: %v, %s", back, err, CutOff(), content(u.path()))
	}
	writeProgram(t, u.newPath(), "new")
	if err := u.Install(); err != nil {
		t.Fatal(err)
	}
	if back, err := UndoCutOffUpdate(); err != nil || !slices.Equal(back, []binary.BinaryType{server}) || CutOff() || content(u.path()) != "old" {
		t.Errorf("installed: %v, %v, left behind: %v, %s", back, err, CutOff(), content(u.path()))
	}
	// An older dnstm has recorded the new version in between: the next update
	// must offer it again.
	pinned := binary.DefaultBinaries[server].PinnedVersion
	for recorded, want := range map[string]string{"v0.0.1": "v0.0.1", pinned: "unknown"} {
		writeProgram(t, u.newPath(), "new")
		if err := errors.Join(u.Install(), record(func(m *VersionManifest) { m.SetVersion(string(server), recorded) })); err != nil {
			t.Fatal(err)
		}
		if _, err := UndoCutOffUpdate(); err != nil {
			t.Fatal(err)
		}
		if got := must(LoadManifest()).GetVersion(string(server)); got != want || !IsNewer(got, pinned) {
			t.Errorf("recorded %s: now %s, want %s", recorded, got, want)
		}
	}
}
