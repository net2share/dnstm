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
	"time"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/testutil"
	"github.com/net2share/dnstm/internal/transport"
	"github.com/net2share/dnstm/internal/ui"
	"github.com/net2share/dnstm/internal/updater"
	"github.com/net2share/go-corelib/tui"
)

// The tests of this file run commands against a fake systemd.

// reverseServer sets up a server with cfg and the units of units.
func reverseServer(t *testing.T, cfg *config.Config, units, active, broken []string) (calls func() []string) {
	t.Helper()
	calls = testutil.FakeServer(t, active, broken)
	useTempTunnelsDir(t)
	if err := cfg.SaveToPath(config.GetConfigPath()); err != nil {
		t.Fatal(err)
	}
	for _, name := range units {
		if err := os.WriteFile(service.GetServicePath(name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	defer func(old time.Duration) { t.Cleanup(func() { healthCheckDelay = old }) }(healthCheckDelay)
	healthCheckDelay = 0
	return calls
}

func reverseCommand(tag string) (*actions.Context, *recorder) {
	out := &recorder{}
	return &actions.Context{Output: out, Values: map[string]any{"tag": tag}}, out
}

// A service without an entry in the config: it is listed and can be removed,
// and nothing else.
func TestReverseStray(t *testing.T) {
	calls := reverseServer(t, reverseConfig("multi"), []string{"dnstm-reverse@home", "dnstm-reverse@old", "dnstm-reverse@way-out"}, []string{"dnstm-reverse@old"}, nil)
	ctx, out := reverseCommand("old")
	if err := HandleReverseList(ctx); err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, call := range out.calls {
		if strings.Contains(call, "not in the config") {
			lines = append(lines, strings.Join(strings.Fields(call), " "))
		}
	}
	if !slices.Equal(lines, []string{"old not in the config - Running"}) {
		t.Errorf("listed: %q", lines)
	}
	for name, handler := range map[string]actions.Handler{"status": HandleReverseStatus, "logs": HandleReverseLogs, "start": HandleReverseStart, "stop": HandleReverseStop, "share": HandleReverseShare} {
		if err := handler(ctx); err == nil || !strings.Contains(err.Error(), "'dnstm reverse remove -t old --force'") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got := calls(); len(got) != 0 {
		t.Errorf("these changed something: %q", got)
	}

	if err := HandleReverseRemove(ctx); err != nil {
		t.Fatal(err)
	}
	if service.IsServiceInstalled("dnstm-reverse@old") || !service.IsServiceInstalled("dnstm-reverse@home") {
		t.Error("wrong units are left")
	}
	if got := calls(); !slices.Equal(got, []string{"stop dnstm-reverse@old", "disable dnstm-reverse@old", "daemon-reload"}) {
		t.Errorf("%q", got)
	}
	if cfg, err := config.Load(); err != nil || len(cfg.Exits) != 1 || len(cfg.Tunnels) != 2 {
		t.Errorf("the config changed: %+v, %v", cfg, err)
	}
	if err := HandleReverseRemove(ctx); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("again: %v", err)
	}
}

// A typo in the config can hide a reverse tunnel. Its service is not one that
// was left.
func TestReverseStrayInvalidConfig(t *testing.T) {
	cfg := reverseConfig("multi")
	calls := reverseServer(t, cfg, []string{"dnstm-reverse@way-out"}, nil, nil)
	cfg.Tunnels[1].Backend = "owm"
	if err := cfg.SaveToPath(config.GetConfigPath()); err != nil {
		t.Fatal(err)
	}
	ctx, out := reverseCommand("way-out")
	if err := HandleReverseList(ctx); err != nil || strings.Contains(strings.Join(out.calls, "\n"), "not in the config") {
		t.Errorf("list: %q, %v", out.calls, err)
	}
	if err := HandleReverseRemove(ctx); err == nil || !strings.Contains(err.Error(), "backend 'owm' not found") {
		t.Errorf("remove: %v", err)
	}
	if got := calls(); len(got) != 0 || !service.IsServiceInstalled("dnstm-reverse@way-out") {
		t.Errorf("something changed: %q", got)
	}
}

// Its file cannot be deleted: the error says how to go on, and that works.
func TestReverseRemoveFails(t *testing.T) {
	for tag, wantErr := range map[string]bool{"home": true, "way-out": false} {
		reverseServer(t, reverseConfig("single"), nil, nil, nil)
		path := service.GetServicePath("dnstm-reverse@" + tag)
		if err := os.MkdirAll(filepath.Join(path, "x"), 0755); err != nil { // root can delete any file
			t.Fatal(err)
		}
		ctx, out := reverseCommand(tag)
		err := HandleReverseRemove(ctx)
		text := strings.Join(out.calls, "\n")
		if wantErr {
			text = errors.Join(err).Error()
		}
		if (err != nil) != wantErr || !strings.Contains(text, "dnstm-reverse@"+tag+" is still installed") || !strings.Contains(text, "'dnstm reverse remove -t "+tag+" --force' again") {
			t.Errorf("%s: %v, %s", tag, err, text)
		}
		if err := os.Remove(filepath.Join(path, "x")); err != nil {
			t.Fatal(err)
		}
		if ctx, _ = reverseCommand(tag); HandleReverseRemove(ctx) != nil || service.IsServiceInstalled("dnstm-reverse@"+tag) {
			t.Errorf("%s: not removed the second time", tag)
		}
	}
}

// What belongs to a reverse tunnel is called one, also by the shared handlers.
func TestReverseRemoveInside(t *testing.T) {
	calls := reverseServer(t, reverseConfig("single"), []string{"dnstm-way-out", "dnstm-reverse@way-out"}, []string{"dnstm-way-out", "dnstm-reverse@way-out"}, nil)
	ctx, out := reverseCommand("way-out")
	if err := HandleReverseRemove(ctx); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(out.calls, "success: Reverse tunnel 'way-out' removed!") {
		t.Errorf("%q", out.calls)
	}
	if service.IsServiceInstalled("dnstm-way-out") || service.IsServiceInstalled("dnstm-reverse@way-out") || !slices.Contains(calls(), "stop dnstm-reverse@way-out") {
		t.Errorf("services are left: %q", calls())
	}
}

func TestTunnelNames(t *testing.T) {
	if title, name := tunnelNames(false); title != "Tunnel" || name != "Tunnel" {
		t.Errorf("%s, %s", title, name)
	}
	if title, name := tunnelNames(true); title != "Reverse Tunnel" || name != "Reverse tunnel" {
		t.Errorf("%s, %s", title, name)
	}
}

// Start and stop of an exit change the config and its service. With a config
// that cannot be saved, they say how to repair it.
func TestReverseStartStop(t *testing.T) {
	defer func(old func(binary.BinaryType, transport.StatusFunc) (bool, error)) { ensureUsable = old }(ensureUsable)
	ensureUsable = func(binary.BinaryType, transport.StatusFunc) (bool, error) { return false, nil }
	defer func(old time.Duration) { exitWait = old }(exitWait)
	exitWait = 0
	const name = "dnstm-reverse@home"
	var broken []string
	run := func(handler actions.Handler, cfg *config.Config) (calls []string, enabled bool, err error) {
		t.Helper()
		asked := reverseServer(t, cfg, []string{name}, []string{name}, broken)
		fakeReverse(t, map[string]service.State{name: {Active: true}}, map[string]*reversesvc.State{"home": {}})
		ctx, _ := reverseCommand("home")
		err = handler(ctx)
		saved, loadErr := config.Load()
		if loadErr != nil {
			t.Fatal(loadErr)
		}
		return asked(), saved.Exits[0].IsEnabled(), err
	}

	cfg, off := reverseConfig("multi"), false
	cfg.Exits[0].Enabled = &off
	if calls, enabled, err := run(HandleReverseStart, cfg); err != nil || !enabled || !slices.Contains(calls, "restart "+name) || !slices.Contains(calls, "enable "+name) {
		t.Errorf("start: %q, enabled %v, %v", calls, enabled, err)
	}
	if calls, enabled, err := run(HandleReverseStop, reverseConfig("multi")); err != nil || enabled || !slices.Equal(calls, []string{"stop " + name, "disable " + name}) {
		t.Errorf("stop: %q, enabled %v, %v", calls, enabled, err)
	}
	// If the service cannot be started or stopped, the config stays as it was.
	broken = []string{name}
	if _, enabled, err := run(HandleReverseStart, cfg); err == nil || enabled {
		t.Errorf("start fails: enabled %v, %v", enabled, err)
	}
	if _, enabled, err := run(HandleReverseStop, reverseConfig("multi")); err == nil || !enabled {
		t.Errorf("stop fails: enabled %v, %v", enabled, err)
	}
	broken = nil
	for what, handler := range map[string]actions.Handler{"start": HandleReverseStart, "stop": HandleReverseStop} {
		cfg := reverseConfig("multi")
		cfg.Exits[0].Secret = "x"
		if calls, _, err := run(handler, cfg); err == nil || !strings.Contains(err.Error(), "dnstm config validate") || len(calls) != 0 {
			t.Errorf("%s with an invalid config: %q, %v", what, calls, err)
		}
	}
}

// joinServer sets up a server on which join finds all it needs.
func joinServer(t *testing.T) (calls func() []string) {
	t.Helper()
	calls = reverseServer(t, reverseConfig("multi"), nil, []string{"dnstm-reverse@new"}, nil)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, def := range binary.ServerBinaries() {
		t.Setenv(def.EnvVar, self)
	}
	fakeReverse(t, map[string]service.State{"dnstm-reverse@new": {Active: true}}, map[string]*reversesvc.State{"new": {}})
	old := ensureUsable
	t.Cleanup(func() { ensureUsable = old })
	ensureUsable = func(binary.BinaryType, transport.StatusFunc) (bool, error) { return false, nil }
	return calls
}

func TestReverseJoin(t *testing.T) {
	if !binary.CPUSupported() {
		t.Skip("no binaries for this CPU")
	}
	calls := joinServer(t)
	newKey := strings.Repeat("0b", 32)
	join := func(domain string) error {
		return HandleReverseJoin(&actions.Context{Output: &recorder{}, Values: map[string]any{},
			Args: []string{"sudo dnstm reverse join 'dnst://" + domain + "/vaydns/reverse?pubkey=" + newKey + "&secret=" + newKey + "#new'"}})
	}
	if err := join("H.example.com"); err == nil || !strings.Contains(err.Error(), "already joined") || len(calls()) != 0 {
		t.Errorf("a second time for one domain: %v, %q", err, calls())
	}
	if err := join("n.example.com"); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load()
	if err != nil || len(cfg.Exits) != 2 || cfg.Exits[1].Tag != "new" || cfg.Exits[1].Domain != "n.example.com" || !cfg.Exits[1].IsEnabled() {
		t.Errorf("%+v, %v", cfg, err)
	}
	if !service.IsServiceInstalled("dnstm-reverse@new") || !slices.Contains(calls(), "restart dnstm-reverse@new") {
		t.Errorf("its service: %q", calls())
	}
}

// A newer link of the same tunnel gives the way out its domains, and leaves the
// name and the resolvers. What does not stay running is undone.
func TestReverseJoinUpdates(t *testing.T) {
	if !binary.CPUSupported() {
		t.Skip("no binaries for this CPU")
	}
	off := false
	start := reverseConfig("multi")
	start.Exits[0].Resolvers, start.Exits[0].MaxQnameLen, start.Exits[0].Enabled = []string{"9.9.9.9"}, 120, &off
	start.Exits[0].RecordType, start.Exits[0].IdleTimeout, start.Exits[0].KeepAlive = "txt", "10s", "2s" // as by hand
	link := "dnst://n.example.net/vaydns/reverse?domains=H.example.com&pubkey=" + hexKey + "&secret=" + hexKey + "#other"
	same := strings.Replace(link, "n.example.net/vaydns/reverse?domains=H.example.com&", "h.example.com/vaydns/reverse?", 1)
	for name, tt := range map[string]struct {
		link      string
		values    map[string]any
		runs      bool
		want      string // the error
		resolvers []string
	}{
		"domains":          {link, map[string]any{}, true, "", []string{"9.9.9.9"}},
		"new resolvers":    {link, map[string]any{"tag": "HOME", "resolver": "1.1.1.1"}, true, "", []string{"1.1.1.1"}},
		"another name":     {link, map[string]any{"tag": "new"}, true, "as 'home'", nil},
		"does not run":     {link, map[string]any{}, false, "(previous state restored)", nil},
		"the same link":    {same, map[string]any{}, true, "already joined h.example.com, as 'home'\nThe link has nothing new.", nil},
		"its resolvers":    {same, map[string]any{"resolver": "1.1.1.1"}, true, "already joined h.example.com, as 'home'\nFor a new link, remove the old one first", nil},
		"a name below one": {strings.Replace(link, "H.example.com", "a.n.example.net", 1), map[string]any{}, true, "the domain a.n.example.net is below n.example.net", nil},
	} {
		joinServer(t)
		fakeReverse(t, map[string]service.State{"dnstm-reverse@home": {Active: tt.runs}}, map[string]*reversesvc.State{"home": {}})
		if err := start.SaveToPath(config.GetConfigPath()); err != nil {
			t.Fatal(err)
		}
		before, _ := os.ReadFile(config.GetConfigPath())
		err := HandleReverseJoin(&actions.Context{Output: &recorder{}, Values: tt.values, Args: []string{tt.link}})
		after, _ := os.ReadFile(config.GetConfigPath())
		if tt.want != "" {
			if err == nil || !strings.Contains(err.Error(), tt.want) || string(after) != string(before) {
				t.Errorf("%s: %v, %s", name, err, after)
			}
			continue
		}
		cfg, loadErr := config.Load()
		if err != nil || loadErr != nil || len(cfg.Exits) != 1 {
			t.Fatalf("%s: %v, %v, %s", name, err, loadErr, after)
		}
		e := cfg.Exits[0]
		if e.Tag != "home" || !e.IsEnabled() || e.MaxQnameLen != 120 || !slices.Equal(e.AllDomains(), []string{"n.example.net", "H.example.com"}) || !slices.Equal(e.Resolvers, tt.resolvers) {
			t.Errorf("%s: %+v", name, e)
		}
	}
}

// Ctrl-C does not come between the download of vaydns-client and its entry in
// the manifest, without which nothing would update or uninstall it. Then the
// command ends.
func TestInstallOnDemandInterrupted(t *testing.T) {
	testutil.FakeServer(t, nil, nil)
	defer func(old func(binary.BinaryType, transport.StatusFunc) (bool, error)) { ensureUsable = old }(ensureUsable)
	ensureUsable = func(binary.BinaryType, transport.StatusFunc) (bool, error) {
		err := syscall.Kill(os.Getpid(), syscall.SIGTERM)
		for end := time.Now().Add(10 * time.Second); !signalHeld() && time.Now().Before(end); { // it takes a moment
			time.Sleep(time.Millisecond)
		}
		return true, err
	}
	defer func() {
		held.Lock()
		held.sig = nil
		held.Unlock()
	}()
	ctx, _ := reverseCommand("")
	err := installOnDemand(ctx, reverseConfig("multi"))
	manifest, loadErr := updater.LoadManifest()
	if err == nil || err.Error() != "interrupted" || loadErr != nil || manifest.GetVersion("vaydns-client") == "" {
		t.Errorf("%v; manifest %+v, %v", err, manifest, loadErr)
	}
}

// What config load and router start check at the end includes the services of
// reverse tunnels.
func TestStartLoadedConfigReverse(t *testing.T) {
	inside := []string{"dnstm-way-out", "dnstm-reverse@way-out"}
	for _, tt := range []struct {
		name, active string
		running      []string
		down         string
	}{
		{"all run", "way-out", append([]string{"dnstm-reverse@home"}, inside...), ""},
		{"the exit is down", "way-out", inside, "dnstm-reverse@home"},
		{"the inside is down", "way-out", []string{"dnstm-way-out", "dnstm-reverse@home"}, "dnstm-reverse@way-out"},
		{"no active tunnel, the exit is down", "", nil, "dnstm-reverse@home"},
		{"no active tunnel", "", []string{"dnstm-reverse@home"}, ""},
	} {
		cfg := reverseConfig("single")
		cfg.Route.Active = tt.active
		reverseServer(t, cfg, inside, tt.running, nil)
		fakeStates(t, func(name string) service.State { return service.State{Active: slices.Contains(tt.running, name)} })
		ctx, _ := reverseCommand("")
		if err := startLoadedConfig(ctx, cfg, false); (err != nil) != (tt.down != "") || err != nil && !strings.Contains(err.Error(), "did not stay running: "+tt.down+" ") {
			t.Errorf("%s: %v", tt.name, err)
		}
		if tt.active != "" {
			if err := checkTunnels(cfg, []string{"dnstm-way-out"}); (err != nil) != (tt.down == "dnstm-reverse@way-out") {
				t.Errorf("%s: checkTunnels: %v", tt.name, err)
			}
		}
	}
}

// Its tunnel has two units, which name each other.
func TestWriteTunnelUnitReverse(t *testing.T) {
	cfg := reverseConfig("single")
	calls := reverseServer(t, cfg, nil, nil, nil)
	t.Setenv(binary.DefaultBinaries[binary.BinaryVayDNSServer].EnvVar, "/bin/true")
	tunnel := cfg.GetTunnelByTag("way-out")
	tunnel.VayDNS = &config.VayDNSConfig{MTU: config.DefaultMTU, PrivateKey: "/key"}
	t.Setenv("DNSTM_TEST_ENABLED", "dnstm-reverse@way-out") // left from before
	if err := createTunnelService(cfg, tunnel, cfg.GetBackendByTag("own"), router.ServiceModeMulti); err != nil {
		t.Fatal(err)
	}
	for name, other := range map[string]string{"dnstm-way-out": "dnstm-reverse@way-out", "dnstm-reverse@way-out": "dnstm-way-out"} {
		if data, err := os.ReadFile(service.GetServicePath(name)); err != nil || !strings.Contains(string(data), "\nPartOf="+other+".service\n") {
			t.Errorf("%s: %v\n%s", name, err, data)
		}
	}
	// Only the tunnel's unit starts at boot.
	if got := calls(); !slices.Contains(got, "disable dnstm-reverse@way-out") || slices.Contains(got, "disable dnstm-way-out") {
		t.Errorf("%q", got)
	}
}

// Of a tunnel that was stopped, the other service may still run: stop ends it.
func TestReverseStopInside(t *testing.T) {
	const name = "dnstm-reverse@way-out"
	cfg, off := reverseConfig("single"), false
	cfg.Tunnels[1].Enabled = &off
	for running, want := range map[string]string{name: "success: Reverse tunnel 'way-out' stopped", "": "info: Reverse tunnel 'way-out' is not running"} {
		calls := reverseServer(t, cfg, []string{"dnstm-way-out", name}, []string{running}, nil)
		ctx, out := reverseCommand("way-out")
		if err := HandleReverseStop(ctx); err != nil || slices.Contains(calls(), "stop dnstm-way-out") != (running != "") || !slices.Contains(out.calls, want) {
			t.Errorf("running %q: %v, %q, %q", running, err, calls(), out.calls)
		}
	}
}

func TestReverseStatusOfOthers(t *testing.T) {
	reverseServer(t, reverseConfig("single"), nil, []string{"dnstm-way-out"}, nil)
	ctx, _ := reverseCommand("plain")
	if err := HandleReverseStatus(ctx); err == nil || !strings.Contains(err.Error(), "'plain' not found") {
		t.Errorf("an ordinary tunnel: %v", err)
	}
	ctx, out := reverseCommand("way-out")
	if err := HandleTunnelStatus(ctx); err != nil || !strings.Contains(strings.Join(out.calls, "\n"), "Failing") {
		t.Errorf("one of two services runs: %v, %q", err, out.calls)
	}
}

func TestStartExits(t *testing.T) {
	cfg, off := reverseConfig("multi"), false
	cfg.Exits = append(cfg.Exits, config.ExitConfig{Tag: "off", Enabled: &off})
	calls := reverseServer(t, cfg, nil, nil, nil)
	names, err := startExits(cfg)
	if err != nil || !slices.Equal(names, []string{"dnstm-reverse@home"}) || !slices.Equal(calls(), []string{"enable dnstm-reverse@home", "restart dnstm-reverse@home"}) {
		t.Errorf("%q, %q, %v", names, calls(), err)
	}
}

// Before a change, services that run although their unit was deleted get it
// back, so that a rollback can start them again.
func TestCreateMissingUnits(t *testing.T) {
	running := []string{"dnstm-dnsrouter", "dnstm-reverse@home", "dnstm-reverse@way-out", "dnstm-socks", "dnstm-way-out"}
	cfg := reverseConfig("multi")
	cfg.GetTunnelByTag("way-out").VayDNS = &config.VayDNSConfig{PrivateKey: "/keys/way-out"}
	calls := reverseServer(t, cfg, nil, append(slices.Clone(running), "dnstm-lost", "dnstm-reverse@lost"), nil)
	server := filepath.Join(t.TempDir(), "vaydns-server")
	if err := os.WriteFile(server, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DNSTM_VAYDNS_SERVER_PATH", server)
	createMissingUnits()
	names, err := service.InstalledServices("dnstm-")
	slices.Sort(names)
	if err != nil || !slices.Equal(names, running) {
		t.Errorf("units of %q, want %q, %v", names, running, err)
	}
	for _, call := range calls() {
		if strings.HasPrefix(call, "stop") || strings.Contains(call, "start") {
			t.Errorf("it must not touch what runs: %s", call)
		}
	}
}

// config load removes what the new config does not have, and stops what runs
// although its unit was deleted. A unit that the admin masked stays masked.
func TestApplyLoadedConfigReverse(t *testing.T) {
	cfg := reverseConfig("multi")
	cfg.Tunnels, cfg.Exits = nil, append(cfg.Exits, config.ExitConfig{Tag: "masked", Domain: "m.example.com", PubKey: hexKey, Secret: hexKey})
	calls := reverseServer(t, reverseConfig("multi"), []string{"dnstm-reverse@home", "dnstm-reverse@old", "dnstm-old", "dnstm-reverse@way-out"}, []string{"dnstm-lost", "dnstm-reverse@lost", "dnstm-dnsrouter"}, nil)
	masked := service.GetServicePath("dnstm-reverse@masked")
	if err := os.Symlink("/dev/null", masked); err != nil {
		t.Fatal(err)
	}
	ctx, _ := reverseCommand("")
	if err := applyLoadedConfig(ctx, cfg, nil, false); err != nil {
		t.Fatal(err)
	}
	if names, _ := reversesvc.Installed(); !slices.Equal(names, []string{"dnstm-reverse@home", "dnstm-reverse@masked"}) {
		t.Errorf("installed: %q", names)
	}
	if target, err := os.Readlink(masked); err != nil || target != "/dev/null" {
		t.Errorf("not masked any more: %v", err)
	}
	if data, err := os.ReadFile(service.GetServicePath("dnstm-reverse@home")); err != nil || !strings.Contains(string(data), `"serve" "home"`) {
		t.Errorf("%q, %v", data, err)
	}
	for _, want := range []string{"stop dnstm-reverse@home", "disable dnstm-reverse@home", "stop dnstm-reverse@old", "disable dnstm-reverse@old", "stop dnstm-lost", "stop dnstm-reverse@lost", "stop dnstm-dnsrouter"} {
		if !slices.Contains(calls(), want) {
			t.Errorf("not done: %s", want)
		}
	}
}

func TestBackendAuthRefusesReverse(t *testing.T) {
	calls := reverseServer(t, reverseConfig("multi"), nil, nil, nil)
	ctx, _ := reverseCommand("own")
	ctx.Values["user"], ctx.Values["password"] = "a", "b"
	if err := HandleBackendAuth(ctx); err == nil || !strings.Contains(err.Error(), "belongs to a reverse tunnel") || len(calls()) != 0 {
		t.Errorf("%v, %q", err, calls())
	}
}

// The tunnel's start check fails while the other service does not listen.
// systemd goes on trying, and the checks after a start report it.
func TestStartTunnelReverse(t *testing.T) {
	cfg := reverseConfig("single")
	for name, tt := range map[string]struct {
		tag     string
		active  []string
		wantErr bool
	}{
		"systemd tries again": {"way-out", []string{"dnstm-way-out"}, false},
		"it does not run":     {"way-out", nil, true},
		"an ordinary tunnel":  {"plain", []string{"dnstm-plain"}, true},
	} {
		reverseServer(t, cfg, []string{"dnstm-" + tt.tag}, tt.active, []string{"dnstm-" + tt.tag})
		if err := startTunnel(cfg, router.NewTunnel(cfg.GetTunnelByTag(tt.tag))); (err != nil) != tt.wantErr {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// An update of dnstm restarts the reverse service, and systemd the tunnel with
// it: both are checked.
func TestCheckRestartedReverse(t *testing.T) {
	reverseServer(t, reverseConfig("single"), nil, nil, nil)
	fakeStates(t, func(name string) service.State { return service.State{Active: name != "dnstm-way-out"} })
	if err := checkRestarted([]string{"dnstm-reverse@way-out"}); err == nil || !strings.Contains(err.Error(), "dnstm-way-out") {
		t.Errorf("the tunnel is down: %v", err)
	}
	if err := checkRestarted([]string{"dnstm-reverse@home"}); err != nil {
		t.Errorf("another reverse tunnel: %v", err)
	}
}

// What 'reverse add' says at the end. The menu shows the long lines on a page
// of their own, where they do not break.
func TestShowNewReverse(t *testing.T) {
	testutil.FakeServer(t, nil, nil)
	cfg := reverseConfig("single")
	cfg.Route.Active = "plain"
	useTempTunnelsDir(t)
	tunnel := cfg.GetTunnelByTag("way-out")
	if err := os.MkdirAll(tunnel.Dir(), 0755); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(tunnel.Dir(), "server.key")
	tunnel.VayDNS = &config.VayDNSConfig{MTU: config.DefaultMTU, PrivateKey: key}
	if err := os.WriteFile(key, []byte(hexKey), 0600); err != nil {
		t.Fatal(err)
	}
	const proxy, try = "socks5h://me:pw1@127.0.0.1:2003", "ALL_PROXY=socks5h://me:pw1@127.0.0.1:2003 curl https://example.com"

	out := &recorder{}
	if err := showNewReverse(&actions.Context{Output: out}, cfg, tunnel, cfg.GetBackendByTag("own")); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(out.calls, func(s string) bool { return strings.HasPrefix(s, "dnst://") })
	if i < 0 {
		t.Fatalf("no link: %q", out.calls)
	}
	link := out.calls[i]
	for _, want := range []string{proxy, try, "sudo dnstm reverse join '" + link + "'", "To see the link again: dnstm reverse share -t way-out"} {
		if !slices.Contains(out.calls, want) {
			t.Errorf("not shown: %s", want)
		}
	}
	text := strings.Join(out.calls, "\n")
	for _, want := range []string{"warning: 'way-out' does not run yet", "Reverse tunnels → This server is the way out", "like a password", "one is in use, the others stand", "ns.example.com.  A  ", "If ns.example.com already leads to another server", "way-out.example.com.  NS  ns.example.com."} {
		if !strings.Contains(text, want) {
			t.Errorf("not shown: %s", want)
		}
	}
	if exit, err := actions.ParseReverseLink(text); err != nil || exit.Tag != "way-out" || exit.Secret != hexKey {
		t.Errorf("the link: %+v, %v", exit, err)
	}

	listens := *cfg
	listens.Route.Mode, listens.Listen.Address = "multi", "203.0.113.9:53"
	out = &recorder{}
	if err := showNewReverse(&actions.Context{Output: out}, &listens, tunnel, cfg.GetBackendByTag("own")); err != nil || !strings.Contains(strings.Join(out.calls, "\n"), "ns.example.com.  A  203.0.113.9\n") {
		t.Errorf("the address of the DNS router: %v, %q", err, out.calls)
	}

	out = &recorder{}
	page := printed(t, func() {
		if err := showNewReverse(&actions.Context{Output: out, IsInteractive: true}, cfg, tunnel, cfg.GetBackendByTag("own")); err != nil {
			t.Error(err)
		}
	})
	for _, want := range append(joinHelp(link), "Reverse tunnel: way-out (way-out.example.com)", link, proxy, try, "It stays in this terminal's history.") {
		if !strings.Contains(page, "\n"+want+"\n") {
			t.Errorf("not on the page: %s", want)
		}
	}
	if box := strings.Join(out.calls, "\n"); strings.Contains(box, "socks5h://") || strings.Contains(box, link) || out.calls[len(out.calls)-1] != "end" {
		t.Errorf("in the box: %s", box)
	}

	// Later, the page is only about the other server.
	ctx, _ := reverseCommand("way-out")
	ctx.IsInteractive, ctx.Config = true, cfg
	if err := cfg.SaveToPath(config.GetConfigPath()); err != nil {
		t.Fatal(err)
	}
	page = printed(t, func() {
		if err := HandleReverseShare(ctx); err != nil {
			t.Error(err)
		}
	})
	if !strings.Contains(page, "\nsudo dnstm reverse join '"+link+"'\n") || strings.Contains(page, "socks5h://") {
		t.Errorf("share: %s", page)
	}
	ctx.Values["tag"] = "home"
	if err := HandleReverseShare(ctx); err == nil || !strings.Contains(err.Error(), "does not make the link") {
		t.Errorf("share on the way out: %v", err)
	}
}

// printed returns what f prints on the normal screen before it waits for Enter.
func printed(t *testing.T, f func()) string {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	stdout, wait := os.Stdout, ui.WaitForEnter
	defer func() { os.Stdout, ui.WaitForEnter = stdout, wait }()
	os.Stdout = file
	waited := false
	ui.WaitForEnter = func() { waited = true }
	f()
	tui.EndSession()
	if !waited {
		t.Error("the page does not wait")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
