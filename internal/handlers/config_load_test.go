package handlers

import (
	"path/filepath"
	"testing"

	"github.com/net2share/dnstm/internal/config"
)

func dnsttTunnel(tag, key string) *config.TunnelConfig {
	return &config.TunnelConfig{
		Tag:       tag,
		Transport: config.TransportDNSTT,
		DNSTT:     &config.DNSTTConfig{PrivateKey: key},
	}
}

func TestIsManagedPath(t *testing.T) {
	dir := filepath.Join(config.TunnelsDir, "t1")
	cases := map[string]bool{
		filepath.Join(dir, "server.key"):                true,
		filepath.Join(dir, "..", "t1", "server.key"):    true,
		filepath.Join(dir, "sub", "server.key"):         false,
		filepath.Join(config.TunnelsDir, "t2", "x.key"): false,
		"/opt/keys/server.key":                          false,
	}
	for p, want := range cases {
		if got := isManagedPath(dir, p); got != want {
			t.Errorf("isManagedPath(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestCheckKeyPathShape(t *testing.T) {
	cases := []struct {
		name    string
		tunnel  *config.TunnelConfig
		wantErr bool
	}{
		{"dnstt unset", dnsttTunnel("t1", ""), false},
		{"dnstt managed", dnsttTunnel("t1", filepath.Join(config.TunnelsDir, "t1", "server.key")), false},
		{"dnstt absolute external", dnsttTunnel("t1", "/opt/k/server.key"), false},
		{"dnstt relative", dnsttTunnel("t1", "keys/server.key"), true},
		{"slipstream cert only", &config.TunnelConfig{
			Tag: "s1", Transport: config.TransportSlipstream,
			Slipstream: &config.SlipstreamConfig{Cert: "/opt/c.pem"},
		}, true},
		{"slipstream both external", &config.TunnelConfig{
			Tag: "s1", Transport: config.TransportSlipstream,
			Slipstream: &config.SlipstreamConfig{Cert: "/opt/c.pem", Key: "/opt/k.pem"},
		}, false},
		{"slipstream none", &config.TunnelConfig{Tag: "s1", Transport: config.TransportSlipstream}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkKeyPathShape(tc.tunnel)
			if (err != nil) != tc.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestExternalKeyPaths(t *testing.T) {
	managed := dnsttTunnel("t1", filepath.Join(config.TunnelsDir, "t1", "server.key"))
	if got := externalKeyPaths(managed, managed.Dir()); len(got) != 0 {
		t.Errorf("managed key reported as external: %v", got)
	}
	// An exported config from another server points at that server's managed
	// path; on this server it is still treated as managed (and generated).
	unset := dnsttTunnel("t1", "")
	if got := externalKeyPaths(unset, unset.Dir()); len(got) != 0 {
		t.Errorf("unset key reported as external: %v", got)
	}
	// Another tunnel's managed directory is external to this tunnel.
	other := dnsttTunnel("t1", filepath.Join(config.TunnelsDir, "t2", "server.key"))
	if got := externalKeyPaths(other, other.Dir()); len(got) != 1 {
		t.Errorf("key in another tunnel's dir not reported as external: %v", got)
	}
	ss := &config.TunnelConfig{
		Tag: "s1", Transport: config.TransportSlipstream,
		Slipstream: &config.SlipstreamConfig{
			Cert: filepath.Join(config.TunnelsDir, "s1", "cert.pem"),
			Key:  "/opt/k.pem",
		},
	}
	if got := externalKeyPaths(ss, ss.Dir()); len(got) != 2 {
		t.Errorf("half-external slipstream pair should be external, got %v", got)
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

func TestPrepareLoadedConfig_DefaultsBeforeValidation(t *testing.T) {
	// A minimal config relying on defaults (mode, port, MTU) must validate.
	cfg := &config.Config{
		Tunnels: []config.TunnelConfig{{
			Tag: "t1", Transport: config.TransportDNSTT, Backend: "socks", Domain: "t.example.com",
		}},
	}
	if err := prepareLoadedConfig(cfg, nil); err != nil {
		t.Fatalf("minimal config rejected: %v", err)
	}
	if cfg.Route.Mode == "" || cfg.Tunnels[0].Port == 0 || cfg.Tunnels[0].DNSTT == nil {
		t.Errorf("defaults not applied: %+v", cfg.Tunnels[0])
	}

	bad := &config.Config{
		Tunnels: []config.TunnelConfig{*dnsttTunnel("t1", "relative.key")},
	}
	bad.Tunnels[0].Backend, bad.Tunnels[0].Domain = "socks", "t.example.com"
	if err := prepareLoadedConfig(bad, nil); err == nil {
		t.Error("relative key path accepted")
	}
}
