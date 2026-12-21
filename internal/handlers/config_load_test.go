package handlers

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/transport"
)

// useTempTunnelsDir points config.TunnelsDir at a temporary directory.
func useTempTunnelsDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	old := config.TunnelsDir
	config.TunnelsDir = dir
	t.Cleanup(func() { config.TunnelsDir = old })
	return dir
}

func dnsttTunnel(tag, key string) config.TunnelConfig {
	return config.TunnelConfig{
		Tag:       tag,
		Transport: config.TransportDNSTT,
		Backend:   "socks",
		Domain:    tag + ".example.com",
		DNSTT:     &config.DNSTTConfig{PrivateKey: key},
	}
}

func TestExternalKeyPaths(t *testing.T) {
	td := useTempTunnelsDir(t)
	cases := []struct {
		name     string
		tunnel   config.TunnelConfig
		external bool
	}{
		{"unset", dnsttTunnel("a", ""), false},
		{"canonical", dnsttTunnel("a", filepath.Join(td, "a", "server.key")), false},
		// A custom file name inside the tunnel's own directory is the user's.
		{"custom name in own dir", dnsttTunnel("a", filepath.Join(td, "a", "custom.key")), true},
		{"other tunnel's dir", dnsttTunnel("a", filepath.Join(td, "b", "server.key")), true},
		{"outside", dnsttTunnel("a", "/opt/k/server.key"), true},
		{"slipstream canonical", config.TunnelConfig{
			Tag: "s", Transport: config.TransportSlipstream,
			Slipstream: &config.SlipstreamConfig{Cert: filepath.Join(td, "s", "cert.pem"), Key: filepath.Join(td, "s", "key.pem")},
		}, false},
		{"slipstream half custom", config.TunnelConfig{
			Tag: "s", Transport: config.TransportSlipstream,
			Slipstream: &config.SlipstreamConfig{Cert: filepath.Join(td, "s", "cert.pem"), Key: "/opt/k.pem"},
		}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := externalKeyPaths(&tc.tunnel) != nil; got != tc.external {
				t.Errorf("external = %v, want %v", got, tc.external)
			}
		})
	}
}

func TestCheckKeyPathShape(t *testing.T) {
	cases := []struct {
		name    string
		tunnel  config.TunnelConfig
		wantErr bool
	}{
		{"dnstt unset", dnsttTunnel("t1", ""), false},
		{"dnstt absolute", dnsttTunnel("t1", "/opt/k/server.key"), false},
		{"dnstt relative", dnsttTunnel("t1", "keys/server.key"), true},
		{"slipstream cert only", config.TunnelConfig{
			Tag: "s1", Transport: config.TransportSlipstream,
			Slipstream: &config.SlipstreamConfig{Cert: "/opt/c.pem"},
		}, true},
		{"slipstream both", config.TunnelConfig{
			Tag: "s1", Transport: config.TransportSlipstream,
			Slipstream: &config.SlipstreamConfig{Cert: "/opt/c.pem", Key: "/opt/k.pem"},
		}, false},
		{"slipstream none", config.TunnelConfig{Tag: "s1", Transport: config.TransportSlipstream}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkKeyPathShape(&tc.tunnel); (err != nil) != tc.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestOrphanTunnelDirs(t *testing.T) {
	td := useTempTunnelsDir(t)
	mk := func(rel string) string {
		p := filepath.Join(td, rel)
		if err := os.MkdirAll(p, 0750); err != nil {
			t.Fatal(err)
		}
		return p
	}
	mk("kept")
	removed := mk("removed")
	shared := mk("shared")     // removed tunnel, but a kept tunnel reads a key in it
	mk("keys/b")               // never a tunnel: user's own directory
	notInPrev := mk("unknown") // not a tunnel of the previous config
	_ = notInPrev
	if err := os.Symlink(shared, filepath.Join(td, "link")); err != nil {
		t.Fatal(err)
	}

	prev := &config.Config{Tunnels: []config.TunnelConfig{
		dnsttTunnel("kept", ""), dnsttTunnel("removed", ""), dnsttTunnel("shared", ""), dnsttTunnel("link", ""),
	}}
	next := &config.Config{Tunnels: []config.TunnelConfig{
		dnsttTunnel("kept", ""),
		dnsttTunnel("legacy", filepath.Join(td, "shared", "server.key")),
		dnsttTunnel("nested", filepath.Join(td, "keys", "b", "server.key")),
	}}

	got := orphanTunnelDirs(prev, next)
	if len(got) != 1 || got[0] != removed {
		t.Errorf("orphanTunnelDirs = %v, want only %s", got, removed)
	}

	if dirs := orphanTunnelDirs(nil, next); dirs != nil {
		t.Errorf("without a previous config nothing may be removed, got %v", dirs)
	}
}

func TestResolveProxyPort(t *testing.T) {
	socks := func(addr string) *config.Config {
		return &config.Config{Backends: []config.BackendConfig{{Tag: "socks", Type: config.BackendSOCKS, Address: addr}}}
	}
	prev := &config.Config{Proxy: config.ProxyConfig{Port: 20962}}

	cfg := &config.Config{Proxy: config.ProxyConfig{Port: 1111}}
	resolveProxyPort(cfg, prev)
	if cfg.Proxy.Port != 1111 {
		t.Errorf("explicit port overridden: %d", cfg.Proxy.Port)
	}
	cfg = socks("127.0.0.1:3333")
	resolveProxyPort(cfg, prev)
	if cfg.Proxy.Port != 3333 {
		t.Errorf("socks backend port not used: %d", cfg.Proxy.Port)
	}
	cfg = socks("10.0.0.5:3333")
	resolveProxyPort(cfg, prev)
	if cfg.Proxy.Port != 20962 {
		t.Errorf("non-local socks address should fall back to previous port, got %d", cfg.Proxy.Port)
	}
	cfg = &config.Config{}
	resolveProxyPort(cfg, nil)
	if cfg.Proxy.Port != 0 {
		t.Errorf("no source should leave port unset, got %d", cfg.Proxy.Port)
	}
}

func TestPrepareLoadedConfig(t *testing.T) {
	cfg := &config.Config{Tunnels: []config.TunnelConfig{dnsttTunnel("t1", "")}}
	cfg.Tunnels[0].DNSTT = nil
	if err := prepareLoadedConfig(cfg, nil); err != nil {
		t.Fatalf("minimal config rejected: %v", err)
	}
	if cfg.Route.Mode == "" || cfg.Tunnels[0].Port == 0 || cfg.Tunnels[0].DNSTT == nil {
		t.Errorf("defaults not applied: %+v", cfg.Tunnels[0])
	}

	bad := &config.Config{Tunnels: []config.TunnelConfig{dnsttTunnel("t1", "relative.key")}}
	if err := prepareLoadedConfig(bad, nil); err == nil {
		t.Error("relative key path accepted")
	}
}

func TestServicesToRun(t *testing.T) {
	off := false
	cfg := &config.Config{Route: config.RouteConfig{Mode: "multi"}, Tunnels: []config.TunnelConfig{
		dnsttTunnel("a", ""), dnsttTunnel("b", ""),
	}}
	cfg.Tunnels[1].Enabled = &off
	got := servicesToRun(cfg)
	if len(got) != 2 || got[0] != "dnstm-a" || got[1] != "dnstm-dnsrouter" {
		t.Errorf("multi: %v", got)
	}

	cfg.Route = config.RouteConfig{Mode: "single", Active: "b"}
	if got := servicesToRun(cfg); len(got) != 1 || got[0] != "dnstm-b" {
		t.Errorf("single: %v", got)
	}
	cfg.Route.Active = ""
	if got := servicesToRun(cfg); len(got) != 0 {
		t.Errorf("single without active: %v", got)
	}
}

func TestIgnoreSignals(t *testing.T) {
	ignoreSignals(syscall.SIGHUP)
	// Ignored: the signal must not terminate the test process...
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	// ...nor a command it runs (the disposition is inherited).
	out, err := exec.Command("sh", "-c", "kill -HUP $$; echo alive").Output()
	if err != nil || strings.TrimSpace(string(out)) != "alive" {
		t.Errorf("child killed by SIGHUP: %q, %v", out, err)
	}
}

func TestMicrosocksInUse(t *testing.T) {
	cfg := &config.Config{
		Proxy: config.ProxyConfig{Port: 1080},
		Route: config.RouteConfig{Mode: "multi"},
		Backends: []config.BackendConfig{
			{Tag: "socks", Type: config.BackendSOCKS, Address: "127.0.0.1:1080"},
			{Tag: "ssh", Type: config.BackendSSH, Address: "127.0.0.1:22"},
		},
		Tunnels: []config.TunnelConfig{
			{Tag: "aaa", Transport: config.TransportDNSTT, Backend: "ssh", Domain: "a.example.com", Port: 5310},
		},
	}
	if microsocksInUse(cfg) {
		t.Error("no tunnel uses the socks backend")
	}
	off := false
	cfg.Tunnels = append(cfg.Tunnels, config.TunnelConfig{Tag: "bbb", Transport: config.TransportDNSTT, Backend: "socks", Domain: "b.example.com", Port: 5311, Enabled: &off})
	if microsocksInUse(cfg) {
		t.Error("the tunnel using socks is disabled")
	}
	cfg.Tunnels[1].Enabled = nil
	if !microsocksInUse(cfg) {
		t.Error("an enabled tunnel uses the built-in socks backend")
	}
	cfg.Backends[0].Address = "127.0.0.1:9050"
	if microsocksInUse(cfg) {
		t.Error("the socks backend points at another proxy")
	}
}

func TestGeneratedTunnelFiles(t *testing.T) {
	dir := useTempTunnelsDir(t)
	for _, tag := range []string{"ss1", "ss2"} {
		if err := os.MkdirAll(filepath.Join(dir, tag), 0750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "ss1", transport.GeneratedConfigFile), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ss2", "server.key"), []byte("k"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := generatedTunnelFiles()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dir, "ss1", transport.GeneratedConfigFile)}
	if !slices.Equal(got, want) {
		t.Errorf("generatedTunnelFiles() = %v, want %v", got, want)
	}
}
