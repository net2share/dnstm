package handlers

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/keys"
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

// vaydnsTunnel is a minimal tunnel of the one transport every platform has.
func vaydnsTunnel(tag string) config.TunnelConfig {
	return config.TunnelConfig{Tag: tag, Transport: config.TransportVayDNS, Backend: "socks", Domain: tag + ".example.com"}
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

func TestOrphanTunnelDirs(t *testing.T) {
	td := useTempTunnelsDir(t)
	mk := func(rel string) string {
		p := filepath.Join(td, rel)
		if err := os.MkdirAll(p, 0750); err != nil {
			t.Fatal(err)
		}
		if _, err := keys.GetOrCreateInDir(p); err != nil {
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
	if err := os.Mkdir(filepath.Join(td, "elsewhere"), 0750); err != nil { // its key is in another place
		t.Fatal(err)
	}
	if err := os.Symlink(shared, filepath.Join(td, "link")); err != nil {
		t.Fatal(err)
	}

	prev := &config.Config{Tunnels: []config.TunnelConfig{
		dnsttTunnel("kept", ""), dnsttTunnel("removed", ""), dnsttTunnel("shared", ""), dnsttTunnel("link", ""),
		dnsttTunnel("elsewhere", "/root/server.key"),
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
		t.Errorf("without a previous config, none is known: got %v", dirs)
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
	if err := transport.Available(config.TransportDNSTT); err != nil {
		t.Skip(err)
	}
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

// A loaded config must work, but a server that already has a value that does
// not must stay changeable: every save runs Validate.
func TestPrepareLoadedConfigRefusesUnusable(t *testing.T) {
	if err := transport.Available(config.TransportVayDNS); err != nil {
		t.Skip(err)
	}
	cfg := &config.Config{Tunnels: []config.TunnelConfig{{
		Tag: "t1", Transport: config.TransportVayDNS, Backend: config.BuiltinSocksTag, Domain: "t1.example.com",
		VayDNS: &config.VayDNSConfig{RecordType: "a", MTU: 600},
	}}}
	if err := prepareLoadedConfig(cfg, nil); err == nil || !strings.Contains(err.Error(), "at least 730") {
		t.Errorf("an MTU of 600 with the record type a: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("a server that has it can no longer save its config: %v", err)
	}
	cfg.Tunnels[0].VayDNS.MTU = 730
	if err := prepareLoadedConfig(cfg, nil); err != nil {
		t.Errorf("an MTU of 730: %v", err)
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
	got, err := generatedTunnelFiles(nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dir, "ss1", transport.GeneratedConfigFile)}
	if !slices.Equal(got, want) {
		t.Errorf("generatedTunnelFiles() = %v, want %v", got, want)
	}
}

// A config from another server may use a transport with no build here: it
// is refused before anything is stopped.
func TestPrepareLoadedConfigRefusesUnavailableTransports(t *testing.T) {
	if transport.Available(config.TransportDNSTT) == nil {
		t.Skip("DNSTT has a build here")
	}
	cfg := &config.Config{Tunnels: []config.TunnelConfig{dnsttTunnel("t1", "")}}
	if err := prepareLoadedConfig(cfg, nil); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Errorf("got %v, want a not-available error", err)
	}
}

func TestConfigLoadKeepsSocksCredentials(t *testing.T) {
	if err := transport.Available(config.TransportVayDNS); err != nil {
		t.Skip(err)
	}
	prev := &config.Config{Proxy: config.ProxyConfig{Port: 20962}, Backends: []config.BackendConfig{{
		Tag: "socks", Type: config.BackendSOCKS, Address: "127.0.0.1:20962",
		Socks: &config.SocksConfig{User: "dnstm", Password: "kept"},
	}}}

	cfg := &config.Config{Tunnels: []config.TunnelConfig{vaydnsTunnel("t1")}}
	if err := prepareLoadedConfig(cfg, prev); err != nil {
		t.Fatal(err)
	}
	b := cfg.GetBackendByTag("socks")
	if b == nil || !b.HasSocksAuth() || b.Socks.Password != "kept" || b.Address != "127.0.0.1:20962" {
		t.Errorf("a config without a socks backend did not keep the server's: %+v", b)
	}
	b.Socks.Password = "changed"
	if prev.Backends[0].Socks.Password != "kept" {
		t.Error("the loaded config shares credentials with the previous one")
	}

	// A file that defines the socks backend says what it wants.
	cfg = &config.Config{Backends: []config.BackendConfig{{Tag: "socks", Type: config.BackendSOCKS, Address: "127.0.0.1:20962"}}}
	if err := prepareLoadedConfig(cfg, prev); err != nil {
		t.Fatal(err)
	}
	if cfg.GetBackendByTag("socks").HasSocksAuth() {
		t.Error("credentials added to a socks backend defined without them")
	}
}

// tunnel remove keeps a directory when a remaining tunnel's configured key
// is in it, also through a symlink.
func TestKeysInDir(t *testing.T) {
	td := t.TempDir()
	dir := filepath.Join(td, "a")
	if err := os.MkdirAll(dir, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(td, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "server.key"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := func(keys ...string) *config.Config {
		c := &config.Config{}
		for i, k := range keys {
			c.Tunnels = append(c.Tunnels, dnsttTunnel(fmt.Sprintf("t%d", i), k))
		}
		return c
	}
	cases := []struct {
		cfg  *config.Config
		want bool
	}{
		{cfg(), false},
		{cfg(""), false}, // a managed key lives in its own directory
		{cfg(filepath.Join(td, "other", "server.key")), false},
		{cfg(filepath.Join(dir, "server.key")), true},
		{cfg(filepath.Join(td, "alias", "server.key")), true},
	}
	for i, c := range cases {
		if got := keysInDir(c.cfg, dir); got != c.want {
			t.Errorf("case %d: keysInDir = %v, want %v", i, got, c.want)
		}
	}
}
