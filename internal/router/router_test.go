package router

import (
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/config"
)

func TestGenerateName(t *testing.T) {
	names := make(map[string]bool)

	for i := 0; i < 100; i++ {
		name := GenerateName()

		// Should be adjective-noun format
		parts := strings.Split(name, "-")
		if len(parts) != 2 {
			t.Errorf("GenerateName() = %q, expected adjective-noun format", name)
		}

		names[name] = true
	}

	// Should generate variety (at least 10 unique in 100 attempts)
	if len(names) < 10 {
		t.Errorf("GenerateName() only produced %d unique names in 100 attempts", len(names))
	}
}

func TestValidateTag(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
		errText string
	}{
		{name: "swift-tunnel", wantErr: false},
		{name: "my-tunnel-123", wantErr: false},
		{name: "abc", wantErr: false},
		{name: "", wantErr: true, errText: "cannot be empty"},
		{name: "ab", wantErr: true, errText: "at least 3"},
		{name: strings.Repeat("a", 64), wantErr: true, errText: "at most 63"},
		{name: "123-tunnel", wantErr: true, errText: "start with a lowercase letter"},
		{name: "Tunnel", wantErr: true, errText: "lowercase"},
		{name: "tunnel_name", wantErr: true, errText: "lowercase"},
		{name: "tunnel.name", wantErr: true, errText: "lowercase"},
		{name: "dnsrouter", wantErr: true, errText: "reserved"},
		{name: "socks", wantErr: true, errText: "reserved"},
		{name: "router", wantErr: true, errText: "reserved"},
		{name: "default", wantErr: true, errText: "reserved"},
		{name: "all", wantErr: true, errText: "reserved"},
		{name: "none", wantErr: true, errText: "reserved"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateTag(tt.name)
			if tt.wantErr {
				if err == nil {
					t.Errorf("ValidateTag(%q) expected error", tt.name)
				} else if !strings.Contains(err.Error(), tt.errText) {
					t.Errorf("ValidateTag(%q) error = %q, want containing %q", tt.name, err.Error(), tt.errText)
				}
			} else {
				if err != nil {
					t.Errorf("ValidateTag(%q) unexpected error: %v", tt.name, err)
				}
			}
		})
	}
}

func TestNormalizeTag(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{input: "MyTunnel", expected: "mytunnel"},
		{input: "my_tunnel", expected: "my-tunnel"},
		{input: "my tunnel", expected: "my-tunnel"},
		{input: "My_Tunnel Name", expected: "my-tunnel-name"},
		{input: "already-normalized", expected: "already-normalized"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			result := NormalizeTag(tt.input)
			if result != tt.expected {
				t.Errorf("NormalizeTag(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestGetServiceName(t *testing.T) {
	tests := []struct {
		tag      string
		expected string
	}{
		{tag: "swift-tunnel", expected: "dnstm-swift-tunnel"},
		{tag: "my-tunnel", expected: "dnstm-my-tunnel"},
	}

	for _, tt := range tests {
		t.Run(tt.tag, func(t *testing.T) {
			result := GetServiceName(tt.tag)
			if result != tt.expected {
				t.Errorf("GetServiceName(%q) = %q, want %q", tt.tag, result, tt.expected)
			}
		})
	}
}

func TestGenerateUniqueTunnelTag(t *testing.T) {
	tunnels := []config.TunnelConfig{
		{Tag: "swift-tunnel"},
		{Tag: "quick-stream"},
	}

	tag := GenerateUniqueTunnelTag(tunnels)
	if tag == "" {
		t.Error("GenerateUniqueTunnelTag returned empty string")
	}

	// Should not be an existing tag
	for _, tunnel := range tunnels {
		if tunnel.Tag == tag {
			t.Errorf("GenerateUniqueTunnelTag returned existing tag: %s", tag)
		}
	}
}

func TestServiceMode(t *testing.T) {
	if ServiceModeSingle != "single" {
		t.Errorf("ServiceModeSingle = %q, want 'single'", ServiceModeSingle)
	}
	if ServiceModeMulti != "multi" {
		t.Errorf("ServiceModeMulti = %q, want 'multi'", ServiceModeMulti)
	}
}

func TestServiceGenerator_GetBindOptions_Multi(t *testing.T) {
	sg := NewServiceGenerator()

	cfg := &config.TunnelConfig{
		Tag:    "test-tunnel",
		Port:   5320,
		Domain: "test.example.com",
	}

	opts, err := sg.GetBindOptions(&config.Config{}, cfg, ServiceModeMulti)
	if err != nil {
		t.Fatalf("GetBindOptions failed: %v", err)
	}

	if opts.BindHost != "127.0.0.1" {
		t.Errorf("BindHost = %q, want '127.0.0.1'", opts.BindHost)
	}
	if opts.BindPort != 5320 {
		t.Errorf("BindPort = %d, want 5320", opts.BindPort)
	}
}

// The router keeps its tunnels, which start, stop and status go through, in
// config order.
func TestTunnelsKeepConfigOrder(t *testing.T) {
	cfg := config.Default()
	cfg.Route.Mode = "multi"
	cfg.Backends = []config.BackendConfig{{Tag: "socks", Type: config.BackendSOCKS, Address: "127.0.0.1:1080"}}
	tags := []string{"zeta", "alpha", "mid", "beta", "omega", "kappa"}
	for i, tag := range tags {
		cfg.Tunnels = append(cfg.Tunnels, config.TunnelConfig{
			Tag: tag, Transport: config.TransportDNSTT, Backend: "socks",
			Domain: tag + ".example.com", Port: 5310 + i,
		})
	}
	cfg.ApplyDefaults()
	r, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, tn := range r.Tunnels() {
		got = append(got, tn.Tag)
	}
	if strings.Join(got, ",") != strings.Join(tags, ",") {
		t.Fatalf("Tunnels() = %v, want config order %v", got, tags)
	}
	if r.GetTunnel("mid") == nil || r.GetTunnel("nope") != nil {
		t.Fatal("GetTunnel lookup is wrong")
	}
}

// Generated tags are saved without validation, so every name the generators
// can produce must be a valid tag.
func TestGeneratedNamesAreValidTags(t *testing.T) {
	for _, adj := range adjectives {
		for _, noun := range nouns {
			if name := adj + "-" + noun; ValidateTag(name) != nil {
				t.Errorf("generated name %q is not a valid tag: %v", name, ValidateTag(name))
			}
		}
	}
}

func TestNoActiveTunnel(t *testing.T) {
	cfg := &config.Config{}
	if err := noActiveTunnel(cfg); !strings.Contains(err.Error(), "tunnel add") {
		t.Errorf("no tunnels: %v", err)
	}
	cfg.Tunnels = []config.TunnelConfig{{Tag: "a"}}
	if err := noActiveTunnel(cfg); !strings.Contains(err.Error(), "router switch") {
		t.Errorf("one tunnel: %v", err)
	}
}
