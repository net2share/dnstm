package handlers

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/golden"
	"github.com/net2share/dnstm/internal/network"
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
