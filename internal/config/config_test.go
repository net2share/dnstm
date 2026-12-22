package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfig_LoadAndSave(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	// Create a config
	cfg := &Config{
		Listen: ListenConfig{Address: "127.0.0.1:5353"},
		Route:  RouteConfig{Mode: "single"},
		Backends: []BackendConfig{
			{Tag: "test-backend", Type: BackendSOCKS, Address: "127.0.0.1:1080"},
		},
		Tunnels: []TunnelConfig{
			{
				Tag:       "test-tunnel",
				Transport: TransportSlipstream,
				Backend:   "test-backend",
				Domain:    "test.example.com",
				Port:      5310,
			},
		},
	}

	// Save it
	if err := cfg.SaveToPath(configPath); err != nil {
		t.Fatalf("SaveToPath failed: %v", err)
	}

	// Load it back
	loaded, err := LoadFromPath(configPath)
	if err != nil {
		t.Fatalf("LoadFromPath failed: %v", err)
	}

	// Verify fields
	if loaded.Listen.Address != cfg.Listen.Address {
		t.Errorf("Listen.Address = %q, want %q", loaded.Listen.Address, cfg.Listen.Address)
	}
	if loaded.Route.Mode != cfg.Route.Mode {
		t.Errorf("Route.Mode = %q, want %q", loaded.Route.Mode, cfg.Route.Mode)
	}
	if len(loaded.Backends) != 1 {
		t.Errorf("len(Backends) = %d, want 1", len(loaded.Backends))
	}
	if len(loaded.Tunnels) != 1 {
		t.Errorf("len(Tunnels) = %d, want 1", len(loaded.Tunnels))
	}
}

func TestConfig_LoadNonexistent(t *testing.T) {
	_, err := LoadFromPath("/nonexistent/path/config.json")
	if err == nil {
		t.Error("expected error for nonexistent file")
	}
}

func TestConfig_LoadInvalidJSON(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	if err := os.WriteFile(configPath, []byte("{invalid json}"), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	_, err := LoadFromPath(configPath)
	if err == nil {
		t.Error("expected error for invalid JSON")
	}
}

func TestConfig_Default(t *testing.T) {
	cfg := Default()

	if cfg.Listen.Address != "0.0.0.0:53" {
		t.Errorf("Listen.Address = %q, want '0.0.0.0:53'", cfg.Listen.Address)
	}
	if cfg.Route.Mode != "single" {
		t.Errorf("Route.Mode = %q, want 'single'", cfg.Route.Mode)
	}
}

func TestConfig_ModeChecks(t *testing.T) {
	tests := []struct {
		mode       string
		wantSingle bool
		wantMulti  bool
	}{
		{"", true, false},
		{"single", true, false},
		{"multi", false, true},
	}

	for _, tt := range tests {
		cfg := &Config{Route: RouteConfig{Mode: tt.mode}}

		if got := cfg.IsSingleMode(); got != tt.wantSingle {
			t.Errorf("Mode %q: IsSingleMode() = %v, want %v", tt.mode, got, tt.wantSingle)
		}
		if got := cfg.IsMultiMode(); got != tt.wantMulti {
			t.Errorf("Mode %q: IsMultiMode() = %v, want %v", tt.mode, got, tt.wantMulti)
		}
	}
}

func TestConfig_GetBackendByTag(t *testing.T) {
	cfg := &Config{
		Backends: []BackendConfig{
			{Tag: "socks", Type: BackendSOCKS, Address: "127.0.0.1:1080"},
			{Tag: "ssh", Type: BackendSSH, Address: "127.0.0.1:22"},
		},
	}

	// Found
	backend := cfg.GetBackendByTag("socks")
	if backend == nil {
		t.Fatal("expected to find 'socks' backend")
	}
	if backend.Type != BackendSOCKS {
		t.Errorf("backend.Type = %v, want %v", backend.Type, BackendSOCKS)
	}

	// Not found
	if cfg.GetBackendByTag("nonexistent") != nil {
		t.Error("expected nil for nonexistent backend")
	}
}

func TestConfig_GetTunnelByTag(t *testing.T) {
	cfg := &Config{
		Tunnels: []TunnelConfig{
			{Tag: "tunnel-a", Domain: "a.example.com"},
			{Tag: "tunnel-b", Domain: "b.example.com"},
		},
	}

	// Found
	tunnel := cfg.GetTunnelByTag("tunnel-a")
	if tunnel == nil {
		t.Fatal("expected to find 'tunnel-a'")
	}
	if tunnel.Domain != "a.example.com" {
		t.Errorf("tunnel.Domain = %q, want 'a.example.com'", tunnel.Domain)
	}

	// Not found
	if cfg.GetTunnelByTag("nonexistent") != nil {
		t.Error("expected nil for nonexistent tunnel")
	}
}

func TestConfig_GetEnabledTunnels(t *testing.T) {
	enabled := true
	disabled := false

	cfg := &Config{
		Tunnels: []TunnelConfig{
			{Tag: "enabled-1", Enabled: &enabled},
			{Tag: "disabled", Enabled: &disabled},
			{Tag: "enabled-2", Enabled: nil}, // nil defaults to enabled
		},
	}

	tunnels := cfg.GetEnabledTunnels()
	if len(tunnels) != 2 {
		t.Errorf("len(EnabledTunnels) = %d, want 2", len(tunnels))
	}

	tags := map[string]bool{}
	for _, tunnel := range tunnels {
		tags[tunnel.Tag] = true
	}
	if !tags["enabled-1"] || !tags["enabled-2"] {
		t.Errorf("expected enabled-1 and enabled-2, got %v", tags)
	}
}

func TestConfig_GetTunnelsUsingBackend(t *testing.T) {
	cfg := &Config{
		Tunnels: []TunnelConfig{
			{Tag: "tunnel-1", Backend: "socks"},
			{Tag: "tunnel-2", Backend: "ssh"},
			{Tag: "tunnel-3", Backend: "socks"},
		},
	}

	tunnels := cfg.GetTunnelsUsingBackend("socks")
	if len(tunnels) != 2 {
		t.Errorf("len(TunnelsUsingBackend) = %d, want 2", len(tunnels))
	}
}

func TestConfig_SetActiveTunnel(t *testing.T) {
	cfg := &Config{
		Tunnels: []TunnelConfig{
			{Tag: "tunnel-a"},
			{Tag: "tunnel-b"},
		},
	}

	// Valid tunnel
	if err := cfg.SetActiveTunnel("tunnel-a"); err != nil {
		t.Errorf("SetActiveTunnel('tunnel-a') failed: %v", err)
	}
	if cfg.Route.Active != "tunnel-a" {
		t.Errorf("Route.Active = %q, want 'tunnel-a'", cfg.Route.Active)
	}

	// Invalid tunnel
	if err := cfg.SetActiveTunnel("nonexistent"); err == nil {
		t.Error("expected error for nonexistent tunnel")
	}

	// Empty (clear active)
	if err := cfg.SetActiveTunnel(""); err != nil {
		t.Errorf("SetActiveTunnel('') failed: %v", err)
	}
}

func TestTunnelConfig_KeyPaths(t *testing.T) {
	d := &TunnelConfig{Tag: "t1", Transport: TransportDNSTT}
	if got, want := d.PrivateKeyPath(), filepath.Join(TunnelsDir, "t1", "server.key"); got != want {
		t.Errorf("default PrivateKeyPath = %q, want %q", got, want)
	}
	d.DNSTT = &DNSTTConfig{PrivateKey: "/opt/k"}
	if got := d.PrivateKeyPath(); got != "/opt/k" {
		t.Errorf("configured PrivateKeyPath = %q", got)
	}
	v := &TunnelConfig{Tag: "v1", Transport: TransportVayDNS, VayDNS: &VayDNSConfig{PrivateKey: "/opt/v"}}
	if got := v.PrivateKeyPath(); got != "/opt/v" {
		t.Errorf("vaydns PrivateKeyPath = %q", got)
	}
	s := &TunnelConfig{Tag: "s1", Transport: TransportSlipstream}
	if got, want := s.CertPath(), filepath.Join(TunnelsDir, "s1", "cert.pem"); got != want {
		t.Errorf("default CertPath = %q, want %q", got, want)
	}
	s.Slipstream = &SlipstreamConfig{Cert: "/opt/c.pem"}
	if got := s.CertPath(); got != "/opt/c.pem" {
		t.Errorf("configured CertPath = %q", got)
	}
}

func TestBuiltinSocksGetsCredentials(t *testing.T) {
	c := &Config{}
	c.EnsureBuiltinBackends()
	b := c.GetBackendByTag(BuiltinSocksTag)
	if b == nil || !b.HasSocksAuth() {
		t.Fatalf("built-in socks backend %+v has no credentials", b)
	}
	if len(b.Socks.Password) < 20 || strings.ContainsAny(b.Socks.Password, "+/=:@") {
		t.Errorf("password %q is short or not URL-safe", b.Socks.Password)
	}
	c2 := &Config{}
	c2.EnsureBuiltinBackends()
	if c2.GetBackendByTag(BuiltinSocksTag).Socks.Password == b.Socks.Password {
		t.Error("two configs got the same password")
	}
}

func TestReservedTunnelTags(t *testing.T) {
	for _, tag := range []string{"dnsrouter", "socks", "Socks"} {
		c := &Config{}
		c.ApplyDefaults()
		c.EnsureBuiltinBackends()
		c.Tunnels = []TunnelConfig{{Tag: tag, Transport: TransportDNSTT, Backend: BuiltinSocksTag, Domain: "t.example.com", Port: 5310}}
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "reserved") {
			t.Errorf("tunnel tag %q: got %v, want a reserved-tag error", tag, err)
		}
	}
}

func TestConfigFileIsNotWorldReadable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := (&Config{}).SaveToPath(path); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0640 {
		t.Errorf("mode %v, want 0640", fi.Mode().Perm())
	}
}

func TestBuiltinSocksMustBeLoopback(t *testing.T) {
	for addr, ok := range map[string]bool{"127.0.0.1:1080": true, "[::1]:1080": true, "0.0.0.0:1080": false, "203.0.113.5:1080": false, "localhost:1080": false} {
		c := &Config{}
		c.ApplyDefaults()
		c.EnsureBuiltinBackends()
		c.GetBackendByTag(BuiltinSocksTag).Address = addr
		if err := c.Validate(); (err == nil) != ok {
			t.Errorf("address %s: Validate() = %v, want ok=%v", addr, err, ok)
		}
	}
}

func TestBuiltinSocksCredentials(t *testing.T) {
	long := strings.Repeat("x", 256)
	for name, c := range map[string]struct {
		auth *SocksConfig
		ok   bool
	}{
		"none":              {nil, true},
		"both":              {&SocksConfig{User: "u", Password: "p"}, true},
		"user only":         {&SocksConfig{User: "u"}, false},
		"password only":     {&SocksConfig{Password: "p"}, false},
		"user too long":     {&SocksConfig{User: long, Password: "p"}, false},
		"password too long": {&SocksConfig{User: "u", Password: long}, false},
		"255 bytes":         {&SocksConfig{User: long[:255], Password: long[:255]}, true},
	} {
		b := &BackendConfig{Tag: BuiltinSocksTag, Type: BackendSOCKS, Address: "127.0.0.1:1080", Socks: c.auth}
		if err := b.CheckBuiltinSocks(); (err == nil) != c.ok {
			t.Errorf("%s: CheckBuiltinSocks() = %v, want ok=%v", name, err, c.ok)
		}
	}
}

func TestResolveTunnelTag(t *testing.T) {
	cfg := &Config{Tunnels: []TunnelConfig{{Tag: "MyTunnel"}, {Tag: "other"}, {Tag: "Dup"}, {Tag: "dup"}}}
	for _, c := range []struct{ in, want, err string }{
		{"MyTunnel", "MyTunnel", ""},
		{"mytunnel", "MyTunnel", ""},
		{"OTHER", "other", ""},
		{"dup", "dup", ""}, // an exact match wins
		{"DUP", "", "tunnel tag 'DUP' matches 'Dup', 'dup'; use the exact tag"},
		{"missing", "missing", ""}, // left for the caller to report
	} {
		got, err := cfg.ResolveTunnelTag(c.in)
		if got != c.want || (err == nil) != (c.err == "") || (err != nil && err.Error() != c.err) {
			t.Errorf("ResolveTunnelTag(%q) = %q, %v; want %q, %q", c.in, got, err, c.want, c.err)
		}
	}
	if got := cfg.TunnelTagTaken("mytunnel"); got != "MyTunnel" {
		t.Errorf("TunnelTagTaken(mytunnel) = %q", got)
	}
	if got := cfg.TunnelTagTaken("dup"); got != "dup" {
		t.Errorf("TunnelTagTaken(dup) = %q, want the exact tag", got)
	}
	if got := cfg.TunnelTagTaken("new"); got != "" {
		t.Errorf("TunnelTagTaken(new) = %q", got)
	}
}
