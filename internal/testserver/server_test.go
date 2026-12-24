//go:build linux

package testserver

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/handlers"
	"github.com/net2share/dnstm/internal/keys"
	"github.com/net2share/dnstm/internal/network"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/syscmd"
	"github.com/net2share/dnstm/internal/transport"
)

func newWithDNSTT(t *testing.T) *Server {
	t.Helper()
	if err := transport.Available(config.TransportDNSTT); err != nil {
		t.Skip(err)
	}
	return New(t)
}

// must runs a handler that has to succeed without a warning.
func must(t *testing.T, s *Server, handler actions.Handler, values map[string]any, args ...string) *Output {
	t.Helper()
	out, err := s.Run(handler, values, args...)
	if err != nil {
		t.Fatalf("%v\noutput: %s\ncalls: %s", err, strings.Join(out.Lines, "\n"), strings.Join(s.Calls, "\n"))
	}
	if len(out.Warnings) > 0 {
		t.Fatalf("warnings: %q", out.Warnings)
	}
	return out
}

func wantUnit(t *testing.T, s *Server, name string, want Unit) {
	t.Helper()
	if got := s.Units[name]; got != want {
		t.Errorf("%s = %+v, want %+v", name, got, want)
	}
}

func wantText(t *testing.T, text, want string) {
	t.Helper()
	if !strings.Contains(text, want) {
		t.Errorf("no %q in:\n%s", want, text)
	}
}

// TestHandlersOnServer takes a server through a tunnel's life, to show that
// the hooks are enough to run the handlers away from the real system.
func TestHandlersOnServer(t *testing.T) {
	s := newWithDNSTT(t)
	if err := router.Initialize(); err != nil {
		t.Fatal(err)
	}
	if err := proxy.CreateService(); err != nil {
		t.Fatal(err)
	}
	if err := proxy.Start(); err != nil {
		t.Fatal(err)
	}
	running, stopped := Unit{Running: true, Enabled: true}, Unit{}

	add := func(tag string) {
		t.Helper()
		must(t, s, handlers.HandleTunnelAdd, map[string]any{
			"transport": "dnstt", "backend": "socks", "domain": tag + ".example.com", "tag": tag,
		})
	}
	add("one")
	wantUnit(t, s, "dnstm-one", running)
	wantText(t, s.Unit("dnstm-one"), `ExecStart="/usr/local/bin/dnstt-server" "-udp" "`+IP+`:53"`)
	if got, want := s.Owner("/etc/dnstm/tunnels/one/server.key"), (User{990, 990}); got != want {
		t.Errorf("key's owner = %v, want %v", got, want)
	}

	add("two")
	wantUnit(t, s, "dnstm-one", running)
	wantUnit(t, s, "dnstm-two", stopped)

	must(t, s, handlers.HandleRouterSwitch, map[string]any{"tag": "two"})
	wantUnit(t, s, "dnstm-one", stopped)
	wantUnit(t, s, "dnstm-two", running)
	wantText(t, s.Unit("dnstm-one"), `"-udp" "127.0.0.1:`)
	wantText(t, s.Unit("dnstm-two"), `"-udp" "`+IP+`:53"`)

	must(t, s, handlers.HandleRouterMode, nil, "multi")
	for _, name := range []string{"dnstm-one", "dnstm-two", "dnstm-dnsrouter"} {
		wantUnit(t, s, name, running)
		if s.Running(name) != s.Unit(name) {
			t.Errorf("%s does not run its current unit", name)
		}
	}
	wantText(t, s.Unit("dnstm-two"), `"-udp" "127.0.0.1:`)

	s.Calls = nil
	must(t, s, handlers.HandleBackendAuth, map[string]any{"tag": "socks", "user": "user1", "password": "password1"})
	wantText(t, s.ReadFile("/etc/dnstm/config.json"), `"password": "password1"`)
	if !slices.Contains(s.Calls, "systemctl restart dnstm-socks") {
		t.Errorf("the proxy was not restarted: %q", s.Calls)
	}
	if got, want := s.Owner("/etc/dnstm/config.json"), (User{0, 990}); got != want {
		t.Errorf("config's owner = %v, want %v", got, want)
	}
}

// TestFailedSwitchIsUndone has another program hold the port that the tunnel
// uses in multi mode.
func TestFailedSwitchIsUndone(t *testing.T) {
	s := install(t)
	must(t, s, handlers.HandleTunnelAdd, map[string]any{
		"transport": "slipstream", "backend": "shadow", "domain": "one.example.com", "tag": "one", "port": 5400,
	})
	before := s.Unit("dnstm-one")
	generated := s.ReadFile("/etc/dnstm/tunnels/one/config.json")

	s.UsedPorts[5400] = true
	if _, err := s.Run(handlers.HandleRouterMode, nil, "multi"); err == nil || !strings.Contains(err.Error(), "(previous state restored)") {
		t.Errorf("err = %v, want the previous state restored", err)
	}
	wantUnit(t, s, "dnstm-one", Unit{Running: true, Enabled: true})
	if after := s.Unit("dnstm-one"); after != before {
		t.Errorf("unit = %s\nwant %s", after, before)
	}
	if after := s.ReadFile("/etc/dnstm/tunnels/one/config.json"); after != generated {
		t.Errorf("config.json = %s\nwant %s", after, generated)
	}
	if got, want := s.Owner("/etc/dnstm/tunnels/one/config.json"), (User{990, 990}); got != want {
		t.Errorf("config.json's owner = %v, want %v", got, want)
	}
	wantText(t, s.ReadFile("/etc/dnstm/config.json"), `"mode": "single"`)
}

// install installs dnstm and adds the Shadowsocks backend "shadow", whose
// tunnels need the SOCKS proxy.
func install(t *testing.T) *Server {
	t.Helper()
	if err := transport.BackendAvailable(config.BackendShadowsocks); err != nil {
		t.Skip(err)
	}
	s := New(t)
	must(t, s, handlers.HandleInstall, nil)
	must(t, s, handlers.HandleBackendAdd, map[string]any{"type": "shadowsocks", "tag": "shadow"})
	return s
}

// TestInstalledServer covers what New's other hooks are for: a fresh copy of
// dnstm, services that restart together, an external key, upgrade steps, an
// update without network, and uninstall.
func TestInstalledServer(t *testing.T) {
	s := install(t)
	must(t, s, handlers.HandleTunnelAdd, map[string]any{
		"transport": "slipstream", "backend": "shadow", "domain": "one.example.com", "tag": "one",
	})

	s.Calls = nil
	must(t, s, handlers.HandleBackendAuth, map[string]any{"tag": "socks", "user": "user1", "password": "password1"})
	if !slices.Contains(s.Calls, "systemd: restart dnstm-one with dnstm-socks") {
		t.Errorf("the tunnel did not restart with the proxy: %q", s.Calls)
	}

	for _, dir := range []string{"/etc/keys", "/home/admin"} {
		if err := os.MkdirAll(s.Path(dir), 0755); err != nil {
			t.Fatal(err)
		}
		if _, err := keys.GenerateInDir(s.Path(dir)); err != nil {
			t.Fatal(err)
		}
	}
	load := func(dir string) error {
		cfg, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		cfg.Tunnels = append(cfg.Tunnels, config.TunnelConfig{
			Tag: "two", Transport: config.TransportDNSTT, Backend: "socks", Domain: "two.example.com", Port: 5401,
			DNSTT: &config.DNSTTConfig{MTU: config.DefaultMTU, PrivateKey: s.Path(dir + "/server.key")},
		})
		file := s.Path("/new.json")
		if err := cfg.SaveToPath(file); err != nil {
			t.Fatal(err)
		}
		_, err = s.Run(handlers.HandleConfigLoad, nil, file)
		return err
	}
	if err := load("/home/admin"); err == nil || !strings.Contains(err.Error(), "cannot see") {
		t.Errorf("load with a key in /home: %v", err)
	}
	if err := load("/etc/keys"); err != nil {
		t.Errorf("load with a key in /etc: %v", err)
	}
	wantText(t, s.Unit("dnstm-two"), "/etc/keys/server.key")

	if err := os.Remove(s.Path("/etc/dnstm/upgrade.json")); err != nil {
		t.Fatal(err)
	}
	s.Users["dnstm"], s.Groups = User{990, 100}, map[string]int{"users": 100}
	if err := s.own(s.Path("/etc/dnstm/tunnels/one"), 990, 100); err != nil {
		t.Fatal(err)
	}
	if err := handlers.RunPendingUpgrades(&Output{}); err != nil {
		t.Fatal(err)
	}
	wantText(t, s.ReadFile("/etc/dnstm/upgrade.json"), "applied")
	if u := s.Users["dnstm"]; u.GID != s.Groups["dnstm"] || s.Owner("/etc/dnstm/tunnels/one") != u {
		t.Errorf("dnstm = %v, groups = %v, tunnel directory's owner = %v", u, s.Groups, s.Owner("/etc/dnstm/tunnels/one"))
	}

	if out, err := s.Run(handlers.HandleUpdate, map[string]any{"force": true}); !strings.Contains(strings.Join(append(out.Lines, out.Warnings...), "\n"), errOffline.Error()) {
		t.Errorf("update did not say it is offline: %v, %q, %q", err, out.Lines, out.Warnings)
	}

	must(t, s, handlers.HandleUninstall, nil)
	if names, _ := service.InstalledServices(""); len(names) > 0 || len(s.processes) > 0 || len(s.Users) > 0 {
		t.Errorf("left: units %q, processes %v, users %v", names, s.processes, s.Users)
	}

	if err := os.Remove(binary.DnstmPath); err != nil {
		t.Fatal(err)
	}
	binary.DownloadHook = func(b binary.BinaryType, _ string) error { s.AddBinary(string(b)); return nil }
	must(t, s, handlers.HandleInstall, nil)
	if fi, err := os.Lstat(binary.DnstmPath); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("dnstm was not copied: %v, %v", fi, err)
	}
}

// TestSystemd checks what the pretended systemd does when dnstm gets it
// wrong.
func TestSystemd(t *testing.T) {
	s := New(t)
	write := func(name, command string) {
		t.Helper()
		if err := os.WriteFile(service.GetServicePath(name), []byte("[Service]\nExecStart="+command+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) string {
		out, _ := syscmd.Command("systemctl", args...).Output()
		return strings.TrimSpace(string(out))
	}

	const dnstm = `"/usr/local/bin/dnstm"`
	write("a", dnstm+` "-udp" "`+IP+`:53"`)
	run("start", "a")
	if network.CheckUDPPort(53) == nil {
		t.Error("port 53 is free while a unit uses it")
	}
	write("b", dnstm+` "-udp" "`+IP+`:53"`)
	run("start", "b")
	if got := run("is-active", "b"); got != "activating" {
		t.Errorf("a unit whose port is taken is %q", got)
	}
	run("stop", "a")
	if got := run("is-active", "b"); got != "activating" {
		t.Errorf("a failing unit is %q before systemd starts it again", got)
	}
	s.RetryFailing()
	if got := run("is-active", "b"); got != "active" {
		t.Errorf("a unit whose port became free is %q", got)
	}

	write("b", dnstm+" new")
	run("restart", "b")
	if strings.Contains(s.Running("b"), " new") {
		t.Error("a changed unit file counts without a daemon-reload")
	}
	run("daemon-reload")
	run("start", "b")
	if strings.Contains(s.Running("b"), " new") {
		t.Error("starting a running unit restarted it")
	}
	run("restart", "b")
	if !strings.Contains(s.Running("b"), " new") {
		t.Error("the unit does not run its new file")
	}

	write("c", dnstm+"\nExecStartPre=check")
	if err := syscmd.Command("systemctl", "start", "c").Run(); err == nil {
		t.Error("a unit started without the SOCKS proxy its start check needs")
	}
	write("d", dnstm+"\nGroup=missing")
	write("e", "/missing")
	for _, name := range []string{"d", "e"} {
		run("start", name)
		if got := run("is-active", name); got != "activating" {
			t.Errorf("%s, which cannot run, is %q", name, got)
		}
	}
	write("f", dnstm+` "-udp" "127.0.0.1:5310"`)
	s.Units["f"] = Unit{Running: true}
	if config.IsPortFree(5310) {
		t.Error("a unit set to Running does not use its port")
	}
}

// TestServerEnds checks that New leaves nothing behind.
func TestServerEnds(t *testing.T) {
	paths := func() []string {
		return []string{
			config.ConfigDir, config.TunnelsDir, config.LockPath, service.UnitDir, binary.DnstmPath,
			config.BackendTypeRegistry[config.BackendSOCKS].Binary,
		}
	}
	before := paths()
	t.Run("server", func(t *testing.T) {
		s := New(t)
		for _, p := range paths() {
			if !strings.HasPrefix(p, s.Root+"/") {
				t.Errorf("%s is not under the server's root", p)
			}
		}
	})
	if after := paths(); !slices.Equal(after, before) {
		t.Errorf("paths = %q, want %q", after, before)
	}
	if binary.DownloadHook != nil {
		t.Error("the DownloadHook is still set")
	}
	if err := syscmd.Command("true").Run(); err == nil {
		t.Error("a test without a server can run commands")
	}
}

// TestDownloads checks that nothing is downloaded unless the test says how.
func TestDownloads(t *testing.T) {
	s := newWithDNSTT(t)
	path := binary.NewDefaultManager().InstalledPath(binary.BinaryDNSTTServer)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := binary.NewDefaultManager().EnsureInstalled(binary.BinaryDNSTTServer); err == nil {
		t.Error("EnsureInstalled succeeded without a DownloadHook")
	}
	binary.DownloadHook = func(b binary.BinaryType, _ string) error { s.AddBinary(string(b)); return nil }
	if got, err := binary.NewDefaultManager().EnsureInstalled(binary.BinaryDNSTTServer); err != nil || got != path {
		t.Errorf("EnsureInstalled = %q, %v, want %q", got, err, path)
	}
}
