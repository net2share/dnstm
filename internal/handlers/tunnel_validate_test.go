package handlers

import (
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/config"
)

func testConfig(mode string) *config.Config {
	cfg := &config.Config{
		Route:    config.RouteConfig{Mode: mode},
		Backends: []config.BackendConfig{{Tag: "socks", Type: config.BackendSOCKS, Address: "127.0.0.1:1080"}},
		Tunnels: []config.TunnelConfig{
			{Tag: "aaa", Transport: config.TransportDNSTT, Backend: "socks", Domain: "a.example.com", Port: 5310},
			{Tag: "bbb", Transport: config.TransportDNSTT, Backend: "socks", Domain: "b.example.com", Port: 5311},
		},
	}
	if mode == "single" {
		cfg.Route.Active = "aaa"
	} else {
		cfg.Route.Default = "aaa"
	}
	return cfg
}

func TestValidateWithTunnel(t *testing.T) {
	newTunnel := func(port int) *config.TunnelConfig {
		return &config.TunnelConfig{Tag: "ccc", Transport: config.TransportDNSTT, Backend: "socks", Domain: "c.example.com", Port: port}
	}

	cfg := testConfig("multi")
	if err := validateWithTunnel(cfg, newTunnel(5312)); err != nil {
		t.Fatalf("valid tunnel rejected: %v", err)
	}
	if len(cfg.Tunnels) != 2 || cfg.Tunnels[0].Enabled != nil {
		t.Fatal("validateWithTunnel modified cfg")
	}

	err := validateWithTunnel(cfg, newTunnel(5311))
	if err == nil || !strings.Contains(err.Error(), "invalid tunnel") {
		t.Errorf("duplicate port: got %v, want an invalid tunnel error", err)
	}

	broken := testConfig("multi")
	broken.Tunnels[1].DNSTT = &config.DNSTTConfig{MTU: 100}
	err = validateWithTunnel(broken, newTunnel(5312))
	if err == nil || !strings.Contains(err.Error(), "current configuration is invalid") {
		t.Errorf("invalid existing config: got %v, want it reported as the current configuration", err)
	}
}

func TestWithoutTunnel(t *testing.T) {
	single := testConfig("single")
	got := withoutTunnel(single, "aaa")
	if len(got.Tunnels) != 1 || got.Tunnels[0].Tag != "bbb" || got.Route.Active != "" {
		t.Errorf("single mode: tunnels=%v active=%q", got.Tunnels, got.Route.Active)
	}
	if len(single.Tunnels) != 2 || single.Route.Active != "aaa" {
		t.Error("withoutTunnel modified cfg")
	}

	multi := testConfig("multi")
	if got := withoutTunnel(multi, "aaa"); got.Route.Default != "bbb" {
		t.Errorf("multi mode: default = %q, want bbb", got.Route.Default)
	}
	if got := withoutTunnel(multi, "bbb"); got.Route.Default != "aaa" {
		t.Errorf("multi mode: removing a non-default tunnel changed default to %q", got.Route.Default)
	}

	// Removing the offending tunnel makes an invalid config valid again.
	broken := testConfig("multi")
	broken.Tunnels[1].DNSTT = &config.DNSTTConfig{MTU: 100}
	if err := withoutTunnel(broken, "bbb").Validate(); err != nil {
		t.Errorf("config without the invalid tunnel: %v", err)
	}
	if err := withoutTunnel(broken, "aaa").Validate(); err == nil {
		t.Error("config still holding the invalid tunnel was accepted")
	}
}
