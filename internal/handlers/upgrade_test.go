package handlers

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/golden"
	"github.com/net2share/dnstm/internal/network"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/updater"
)

func TestUpgradeState(t *testing.T) {
	upgradeStatePath = filepath.Join(t.TempDir(), "upgrade.json")
	t.Cleanup(func() { upgradeStatePath = filepath.Join(config.ConfigDir, "upgrade.json") })

	if n, err := upgradesApplied(); err != nil || n != 0 {
		t.Fatalf("no state file: %d, %v; want 0 (set up before upgrade steps)", n, err)
	}
	if err := MarkUpgradesApplied(); err != nil {
		t.Fatal(err)
	}
	if n, err := upgradesApplied(); err != nil || n != len(upgradeSteps) {
		t.Fatalf("after a new install: %d, %v; want %d", n, err, len(upgradeSteps))
	}
	os.WriteFile(upgradeStatePath, []byte("{"), 0644)
	if _, err := upgradesApplied(); err == nil {
		t.Error("a corrupt state file was read as valid")
	}
}

// Servers record only how many steps they have run, so steps are appended and
// never moved or removed.
func TestUpgradeStepList(t *testing.T) {
	var names strings.Builder
	for _, s := range upgradeSteps {
		names.WriteString(s.name + "\n")
	}
	golden.Check(t, "upgrade-steps.txt", names.String())

	upgradeStatePath = filepath.Join(t.TempDir(), "upgrade.json")
	t.Cleanup(func() { upgradeStatePath = filepath.Join(config.ConfigDir, "upgrade.json") })
	if err := saveUpgradesApplied(3); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(upgradeStatePath); err != nil || string(data) != "{\"applied\":3}\n" {
		t.Errorf("upgrade.json holds %q, %v", data, err)
	}
}

func TestRetagTunnel(t *testing.T) {
	td := useTempTunnelsDir(t)
	tun := dnsttTunnel("socks", filepath.Join(td, "socks", "server.key"))
	retagTunnel(&tun, "socks-tunnel")
	if want := filepath.Join(td, "socks-tunnel", "server.key"); tun.Tag != "socks-tunnel" || tun.DNSTT.PrivateKey != want {
		t.Errorf("retagged: %s, key %s; want key %s", tun.Tag, tun.DNSTT.PrivateKey, want)
	}

	external := dnsttTunnel("socks", "/srv/keys/socks/server.key")
	retagTunnel(&external, "socks-tunnel")
	if external.DNSTT.PrivateKey != "/srv/keys/socks/server.key" {
		t.Errorf("a key outside the tunnel's directory moved: %s", external.DNSTT.PrivateKey)
	}

	slip := config.TunnelConfig{Tag: "socks", Transport: config.TransportSlipstream, Slipstream: &config.SlipstreamConfig{
		Cert: filepath.Join(td, "socks", "cert.pem"), Key: filepath.Join(td, "socks", "key.pem")}}
	retagTunnel(&slip, "s2")
	if slip.Slipstream.Cert != filepath.Join(td, "s2", "cert.pem") || slip.Slipstream.Key != filepath.Join(td, "s2", "key.pem") {
		t.Errorf("slipstream paths: %+v", slip.Slipstream)
	}
}

func TestFreeTunnelTag(t *testing.T) {
	td := useTempTunnelsDir(t)
	cfg := &config.Config{Tunnels: []config.TunnelConfig{dnsttTunnel("socks", ""), dnsttTunnel("socks-tunnel", "")}}
	taken := func(tag string) bool { return cfg.GetTunnelByTag(tag) != nil }
	os.MkdirAll(filepath.Join(td, "socks-tunnel-2"), 0750) // an orphaned directory
	if got := freeTunnelTag("socks-tunnel", taken); got != "socks-tunnel-3" {
		t.Errorf("got %s, want socks-tunnel-3", got)
	}
}

func TestPlanRenamesSurvivesARetry(t *testing.T) {
	useTempTunnelsDir(t)
	renamePlanPath = filepath.Join(t.TempDir(), "upgrade-renames.json")
	oldState := unitRunState
	unitRunState = func(string) (bool, bool) { return false, false }
	t.Cleanup(func() {
		renamePlanPath = filepath.Join(config.ConfigDir, "upgrade-renames.json")
		unitRunState = oldState
	})

	cfg := &config.Config{Tunnels: []config.TunnelConfig{dnsttTunnel("socks", ""), dnsttTunnel("dnsrouter", ""), dnsttTunnel("t1", "")}}
	plan := planRenames(cfg)
	if len(plan) != 2 || plan[0].New != "socks-tunnel" || plan[1].New != "dnsrouter-tunnel" {
		t.Fatalf("plan: %+v", plan)
	}
	// A retry reads the plan saved before anything changed, not a new one.
	plan[0].Running, plan[0].Enabled = true, true
	if err := writeJSON(renamePlanPath, plan); err != nil {
		t.Fatal(err)
	}
	var again []tunnelRename
	if found, err := readJSON(renamePlanPath, &again); err != nil || !found || again[0] != plan[0] {
		t.Errorf("saved plan: %+v, %v, %v", again, found, err)
	}
}

func TestRetagConfigSkipsWhatIsDone(t *testing.T) {
	useTempTunnelsDir(t)
	plan := []tunnelRename{{Old: "socks", New: "socks-tunnel"}}
	cfg := &config.Config{Route: config.RouteConfig{Active: "socks"}, Tunnels: []config.TunnelConfig{dnsttTunnel("socks", "")}}
	if !retagConfig(cfg, plan) || cfg.Tunnels[0].Tag != "socks-tunnel" || cfg.Route.Active != "socks-tunnel" {
		t.Fatalf("first pass: %+v", cfg)
	}
	if retagConfig(cfg, plan) {
		t.Error("a second pass changed the config again")
	}
}

func TestRunsInMode(t *testing.T) {
	single := &config.Config{Route: config.RouteConfig{Mode: "single", Active: "aaa"}}
	multi := &config.Config{Route: config.RouteConfig{Mode: "multi", Active: "aaa"}}
	none := &config.Config{Route: config.RouteConfig{Mode: "single"}}
	for _, c := range []struct {
		cfg  *config.Config
		name string
		want bool
	}{
		{single, "dnstm-aaa", true},
		{single, "dnstm-bbb", false},
		{single, "dnstm-dnsrouter", false},
		{single, "dnstm-socks", true},
		{multi, "dnstm-bbb", true},
		{multi, "dnstm-dnsrouter", true},
		{none, "dnstm-aaa", false},
		{none, "dnstm-socks", true},
	} {
		if got := runsInMode(c.cfg, c.name); got != c.want {
			t.Errorf("runsInMode(%s, active %q, %s) = %v, want %v", c.cfg.Route.Mode, c.cfg.Route.Active, c.name, got, c.want)
		}
	}
}

func TestShadowsocksTunnels(t *testing.T) {
	cfg := &config.Config{
		Backends: []config.BackendConfig{
			{Tag: "old", Type: config.BackendShadowsocks, Shadowsocks: &config.ShadowsocksConfig{}},
			{Tag: "new", Type: config.BackendShadowsocks, Shadowsocks: &config.ShadowsocksConfig{BlockPrivate: true}},
			{Tag: "ssh", Type: config.BackendSSH},
		},
		Tunnels: []config.TunnelConfig{{Tag: "a", Backend: "ssh"}, {Tag: "b", Backend: "old"}, {Tag: "c", Backend: "gone"}, {Tag: "d", Backend: "new"}},
	}
	got := shadowsocksTunnels(cfg)
	if len(got) != 2 || got[0] != &cfg.Tunnels[1] || got[1] != &cfg.Tunnels[3] {
		t.Errorf("got %d tunnels, want b and d", len(got))
	}
}

// A server that manages its firewall otherwise still gets the later steps.
func TestOpenPort53TCP(t *testing.T) {
	t.Cleanup(func() { allowPort53 = network.AllowPort53 })
	calls := 0
	for _, fail := range []error{nil, errors.New("no firewall")} {
		allowPort53 = func() error { calls++; return fail }
		var out strings.Builder
		if err := openPort53TCP(&NoteWriter{W: &out}); err != nil {
			t.Errorf("step failed: %v", err)
		}
		if strings.Contains(out.String(), "no firewall") != (fail != nil) {
			t.Errorf("output %q after %v", out.String(), fail)
		}
	}
	if calls != 2 {
		t.Errorf("firewall opened %d times, want 2", calls)
	}
}

// Units have had quotes since v0.8.0. Only a size of 2 goes, and only from the
// command.
func TestClientIDSize2(t *testing.T) {
	for _, c := range []struct{ unit, want string }{
		{`ExecStart="/b/vaydns-server" "-mtu" "1232" "-clientid-size" "2"`, `ExecStart="/b/vaydns-server" "-mtu" "1232"`},
		{`ExecStart="/b/vaydns-server" "-clientid-size" "2" "-queue-size" "64"`, `ExecStart="/b/vaydns-server" "-queue-size" "64"`},
		{`ExecStart=/b/vaydns-server -clientid-size 2 -queue-size 64`, `ExecStart=/b/vaydns-server -queue-size 64`},
		{`ExecStart=/b/vaydns-server -mtu 1232 -clientid-size 2`, `ExecStart=/b/vaydns-server -mtu 1232`},
		{`ExecStart="/b/vaydns-server" "-clientid-size" "4"`, ""},
		{`ExecStart="/b/vaydns-server" "-clientid-size" "20"`, ""},
		{`ExecStart="/b/vaydns-server" "-dnstt-compat" "-queue-size" "2"`, ""},
		{`# ExecStart=/b/vaydns-server -clientid-size 2`, ""},
	} {
		if c.want == "" {
			c.want = c.unit
		}
		const before, after = "[Service]\nUser=dnstm\n", "\nRestart=always\n"
		if got := clientIDSize2.ReplaceAllString(before+c.unit+after, "$1$2"); got != before+c.want+after {
			t.Errorf("%s\n got %q\nwant %q", c.unit, got, before+c.want+after)
		}
	}
}

func TestDropClientIDSize2(t *testing.T) {
	dir := t.TempDir()
	path := func(unit string) string { return filepath.Join(dir, unit) }
	const with, without = "ExecStart=\"/b/s\" \"-clientid-size\" \"2\"\n", "ExecStart=\"/b/s\"\n"
	vay := func(tag string, v *config.VayDNSConfig) config.TunnelConfig {
		return config.TunnelConfig{Tag: tag, Transport: config.TransportVayDNS, VayDNS: v}
	}
	cfg := &config.Config{Tunnels: []config.TunnelConfig{
		vay("broken", &config.VayDNSConfig{}),
		vay("two", &config.VayDNSConfig{ClientIDSize: 2}),
		vay("none", &config.VayDNSConfig{}),
		vay("done", &config.VayDNSConfig{}),
		vay("gone", &config.VayDNSConfig{}),
		vay("four", &config.VayDNSConfig{ClientIDSize: 4}),
		vay("compat", &config.VayDNSConfig{DnsttCompat: true}),
		{Tag: "dnstt", Transport: config.TransportDNSTT},
	}}
	for _, tag := range []string{"two", "none", "four", "compat", "dnstt"} {
		if err := os.WriteFile(path("dnstm-"+tag), []byte(with), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path("dnstm-done"), []byte(without), 0644); err != nil {
		t.Fatal(err)
	}
	// A unit in a directory that is a file cannot be read, not even by root.
	units, err := dropClientIDSize2(cfg, func(unit string) string {
		if unit == "dnstm-broken" {
			return path("dnstm-two/x")
		}
		return path(unit)
	})
	if err == nil || !strings.Contains(err.Error(), "tunnel broken") {
		t.Errorf("error = %v", err)
	}
	if got, want := strings.Join(units, " "), "dnstm-broken dnstm-two dnstm-none dnstm-done dnstm-gone"; got != want {
		t.Errorf("units %s, want %s", got, want)
	}
	for tag, want := range map[string]string{"two": without, "none": without, "done": without, "four": with, "compat": with, "dnstt": with} {
		if got, _ := os.ReadFile(path("dnstm-" + tag)); string(got) != want {
			t.Errorf("%s: %q", tag, got)
		}
	}
	if _, err := os.Stat(path("dnstm-gone")); err == nil {
		t.Error("made a unit for a tunnel without one")
	}
}

// tunnelServer has running tunnels with the units of an older version, and
// returns the config and a func that reads a unit. A tunnel in bad does not run
// while its unit has the settings; "late" fails only after a first look, and
// systemd has given up on "gave-up"; "broken" never runs.
func tunnelServer(t *testing.T, bad []string, tags ...string) (cfg *config.Config, calls func() []string, unit func(tag string) string) {
	t.Helper()
	cfg = reverseConfig("multi") // with an exit, home, and a reverse tunnel, way-out
	for _, tag := range tags {
		cfg.Tunnels = append(cfg.Tunnels, dnsttTunnel(tag, "/srv/keys/"+tag+".key"))
	}
	var names []string
	for _, tunnel := range cfg.Tunnels {
		names = append(names, "dnstm-"+tunnel.Tag)
	}
	running := slices.DeleteFunc(slices.Clone(names), func(name string) bool { return name == "dnstm-stopped" || name == "dnstm-gave-up" })
	calls = reverseServer(t, cfg, nil, running, nil)
	for _, name := range append(names, "dnstm-socks", "dnstm-dnsrouter", "dnstm-reverse@home", "dnstm-reverse@way-out") {
		if err := os.WriteFile(service.GetServicePath(name), []byte(oldUnit), 0644); err != nil {
			t.Fatal(err)
		}
	}
	unit = func(tag string) string {
		data, err := os.ReadFile(service.GetServicePath("dnstm-" + tag))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	binDir, statePath := updater.BinDir, upgradeStatePath
	t.Cleanup(func() { updater.BinDir, upgradeStatePath = binDir, statePath })
	updater.BinDir, upgradeStatePath = t.TempDir(), filepath.Join(t.TempDir(), "upgrade.json")
	loaded := map[string]string{} // the units that the services run with
	seen, looks := 0, 0
	fakeStates(t, func(name string) service.State {
		all := calls()
		for _, call := range all[seen:] {
			if n, ok := strings.CutPrefix(call, "restart "); ok {
				loaded[n] = unit(strings.TrimPrefix(n, "dnstm-"))
				if n == "dnstm-late" {
					looks = 0
				}
			}
		}
		seen = len(all)
		down := slices.Contains(bad, strings.TrimPrefix(name, "dnstm-")) && strings.Contains(loaded[name], "TemporaryFileSystem=")
		if name == "dnstm-late" {
			looks++
			down = down && looks > 1
		}
		down = down || name == "dnstm-broken"
		return service.State{Active: !down && name != "dnstm-stopped", Failing: down}
	})
	return cfg, calls, unit
}

const oldUnit = "[Service]\nPrivateTmp=yes\nProtectHome=yes\n"

func restarts(calls []string, tag string) (n int) {
	for _, call := range calls {
		if call == "restart dnstm-"+tag {
			n++
		}
	}
	return n
}

// The units of the tunnels get the settings, and those that run restart. One
// that does not run then gets its old unit back.
func TestSeparateTunnels(t *testing.T) {
	cfg, calls, unit := tunnelServer(t, []string{"hook", "late"}, "stopped", "hook", "late")
	var out strings.Builder
	if err := separateTunnels(&NoteWriter{W: &out}); err != nil {
		t.Fatal(err)
	}
	for _, tag := range []string{"socks", "dnsrouter", "reverse@home", "reverse@way-out", "hook", "late"} {
		if unit(tag) != oldUnit {
			t.Errorf("%s:\n%s", tag, unit(tag))
		}
	}
	for tag, n := range map[string]int{"plain": 1, "way-out": 1, "stopped": 0, "hook": 2, "late": 2, "socks": 0, "dnsrouter": 0, "reverse@home": 0} {
		if got := restarts(calls(), tag); got != n {
			t.Errorf("%s restarted %d times, want %d", tag, got, n)
		}
	}
	for _, tag := range []string{"plain", "way-out", "stopped"} {
		if want := "\nTemporaryFileSystem=" + config.ConfigDir + ":ro\nBindReadOnlyPaths=-" + cfg.GetTunnelByTag(tag).Dir() + "\n"; !strings.Contains(unit(tag), want) {
			t.Errorf("%s:\n%s", tag, unit(tag))
		}
	}
	if !strings.Contains(out.String(), "run only if they see all files in "+config.ConfigDir+": dnstm-hook, dnstm-late.") || strings.Contains(out.String(), "did not stay running") {
		t.Errorf("it says %q", out.String())
	}
}

// A tunnel that failed before this fails for another reason.
func TestSeparateTunnelsFailingBefore(t *testing.T) {
	_, _, unit := tunnelServer(t, []string{"hook"}, "broken", "hook")
	var out strings.Builder
	if err := separateTunnels(&NoteWriter{W: &out}); err != nil || unit("broken") != oldUnit || !strings.Contains(out.String(), config.ConfigDir+": dnstm-hook. If") || !strings.Contains(out.String(), "did not stay running: dnstm-broken ") {
		t.Errorf("%v, %q\n%s", err, out.String(), unit("broken"))
	}
}

// A tunnel can run although its program is gone. It would not start again.
func TestSeparateTunnelsMissingProgram(t *testing.T) {
	_, calls, unit := tunnelServer(t, nil)
	const gone = oldUnit + "ExecStart=\"/missing/program\" \"-v\"\n"
	if err := os.WriteFile(service.GetServicePath("dnstm-plain"), []byte(gone), 0644); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := separateTunnels(&NoteWriter{W: &out}); err != nil || unit("plain") != gone || restarts(calls(), "plain") != 0 || restarts(calls(), "way-out") != 1 || !strings.Contains(out.String(), "/missing/program") {
		t.Errorf("%v, %q, %q\n%s", err, out.String(), calls(), unit("plain"))
	}
}

// The programs get their mode also where systemd cannot hide files.
func TestSeparateTunnelsNotAllowed(t *testing.T) {
	_, calls, unit := tunnelServer(t, nil)
	service.CanSeparate = func() bool { return false }
	program := filepath.Join(updater.BinDir, "vaydns-server")
	m := updater.NewManifest()
	m.SetVersion("vaydns-server", "v0.1.0")
	if err := errors.Join(m.Save(), os.WriteFile(program, []byte("\x7fELF"), 0755)); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := separateTunnels(&NoteWriter{W: &out}); err != nil || !strings.Contains(out.String(), "does not allow") || unit("plain") != oldUnit || restarts(calls(), "plain") != 1 {
		t.Errorf("%v, %q, %q\n%s", err, out.String(), calls(), unit("plain"))
	}
	if fi, err := os.Stat(program); err != nil || fi.Mode().Perm() != binary.RunOnly {
		t.Errorf("mode %v, %v", fi.Mode(), err)
	}
}

// On a full disk, it would restart the tunnels with each command.
func TestSeparateTunnelsNotRecorded(t *testing.T) {
	_, calls, unit := tunnelServer(t, nil)
	upgradeStatePath = filepath.Join(t.TempDir(), "missing", "upgrade.json")
	if err := separateTunnels(&NoteWriter{W: io.Discard}); err == nil || len(calls()) != 0 || unit("plain") != oldUnit {
		t.Errorf("%v, %q\n%s", err, calls(), unit("plain"))
	}
}

// Wherever the step was cut off, the next try ends with all tunnels running.
func TestSeparateTunnelsCutOff(t *testing.T) {
	for _, last := range []string{"restart dnstm-gave-up", "restart dnstm-plain", "restart dnstm-hook", "restart dnstm-last"} {
		t.Run(last, func(t *testing.T) {
			cfg, calls, unit := tunnelServer(t, []string{"hook", "gave-up"}, "hook", "last", "gave-up")
			for i := range cfg.Tunnels {
				tunnel := &cfg.Tunnels[i]
				if err := service.Separate(&service.ServiceConfig{Name: "dnstm-" + tunnel.Tag, HiddenDir: config.ConfigDir, VisiblePaths: []string{tunnel.Dir()}}); err != nil {
					t.Fatal(err)
				}
			}
			for _, call := range []string{"restart dnstm-gave-up", "daemon-reload", "restart dnstm-plain", "restart dnstm-way-out", "restart dnstm-hook", "restart dnstm-last"} {
				if err := exec.Command("systemctl", strings.Fields(call)...).Run(); err != nil {
					t.Fatal(err)
				}
				if call == last {
					break
				}
			}
			serviceStates([]string{"dnstm-plain"}) // sees these restarts
			before := len(calls())
			if err := separateTunnels(&NoteWriter{W: io.Discard}); err != nil {
				t.Fatal(err)
			}
			if unit("hook") != oldUnit || unit("gave-up") != oldUnit || unit("plain") == oldUnit || unit("last") == oldUnit {
				t.Errorf("hook:\n%s\nplain:\n%s", unit("hook"), unit("plain"))
			}
			for name, s := range serviceStates([]string{"dnstm-plain", "dnstm-way-out", "dnstm-hook", "dnstm-last", "dnstm-gave-up"}) {
				if !s.Active {
					t.Errorf("%s is down", name)
				}
			}
			for _, tag := range []string{"plain", "way-out", "last"} { // nobody knows whether they run with their unit
				if n := restarts(calls()[before:], tag); n != 1 {
					t.Errorf("%s restarted %d times", tag, n)
				}
			}
		})
	}
}

// An earlier step writes units as they were, so that a later one can go back.
func TestRewriteShadowsocksUnitsNotSeparated(t *testing.T) {
	if !binary.IsSupported(binary.BinarySSServer) {
		t.Skip("no build for this platform")
	}
	cfg := reverseConfig("multi")
	cfg.Backends = append(cfg.Backends, config.BackendConfig{Tag: "sss", Type: config.BackendShadowsocks, Shadowsocks: &config.ShadowsocksConfig{Method: "aes-256-gcm", Password: "pw"}})
	cfg.Tunnels = append(cfg.Tunnels, config.TunnelConfig{Tag: "s", Transport: config.TransportSlipstream, Backend: "sss", Domain: "s.example.com", Port: 5312,
		Slipstream: &config.SlipstreamConfig{Cert: "/srv/keys/cert.pem", Key: "/srv/keys/key.pem"}})
	reverseServer(t, cfg, []string{"dnstm-s"}, []string{"dnstm-s"}, nil)
	fakeStates(t, func(string) service.State { return service.State{Active: true} })
	program := filepath.Join(t.TempDir(), "program")
	if err := os.WriteFile(program, nil, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DNSTM_SSSERVER_PATH", program)
	t.Setenv("DNSTM_SLIPSTREAM_SERVER_PATH", program)
	if err := rewriteShadowsocksUnits(&NoteWriter{W: io.Discard}); err != nil {
		t.Fatal(err)
	}
	if unit, err := os.ReadFile(service.GetServicePath("dnstm-s")); err != nil || !strings.Contains(string(unit), program) || strings.Contains(string(unit), "TemporaryFileSystem=") {
		t.Errorf("%v\n%s", err, unit)
	}
}
