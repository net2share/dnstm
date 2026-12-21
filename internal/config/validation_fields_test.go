package config

import (
	"strings"
	"testing"
)

func TestValidateDomain(t *testing.T) {
	ok := []string{"t.example.com", "T1.Example.COM", "a-b.c-d.io", "x." + strings.Repeat("a", 63) + ".com"}
	bad := []string{"localhost", "t.example.com.", ".example.com", "t..example.com", "-t.example.com",
		"t-.example.com", "t_x.example.com", "t example.com", "t.example.com\nX", strings.Repeat("a", 64) + ".com"}
	for _, d := range ok {
		if err := validateDomain(d); err != nil {
			t.Errorf("validateDomain(%q) = %v", d, err)
		}
	}
	for _, d := range bad {
		if err := validateDomain(d); err == nil {
			t.Errorf("validateDomain(%q) accepted", d)
		}
	}
}

func TestValidateHostPort(t *testing.T) {
	ok := []string{"127.0.0.1:22", "[::1]:1080", "localhost:8080", "backend.internal:443"}
	bad := []string{"127.0.0.1", "127.0.0.1:0", "127.0.0.1:65536", "127.0.0.1:ssh", ":22",
		"127.0.0.1:22\nExecStartPre=+/bin/sh", "bad host:22", "a_b:22"}
	for _, a := range ok {
		if err := validateHostPort(a); err != nil {
			t.Errorf("validateHostPort(%q) = %v", a, err)
		}
	}
	for _, a := range bad {
		if err := validateHostPort(a); err == nil {
			t.Errorf("validateHostPort(%q) accepted", a)
		}
	}
}

func TestValidate_RejectsUnitBreakingValues(t *testing.T) {
	base := func() *Config {
		return &Config{
			Backends: []BackendConfig{{Tag: "socks", Type: BackendSOCKS, Address: "127.0.0.1:1080"}},
			Tunnels: []TunnelConfig{{
				Tag: "t1", Transport: TransportDNSTT, Backend: "socks", Domain: "t.example.com",
			}},
		}
	}
	if err := base().Validate(); err != nil {
		t.Fatalf("base config rejected: %v", err)
	}
	cases := map[string]func(*Config){
		"address newline": func(c *Config) { c.Backends[0].Address = "127.0.0.1:22\nExecStartPre=+/bin/id" },
		"socks password control": func(c *Config) {
			c.Backends[0].Socks = &SocksConfig{User: "u", Password: "p\nq"}
		},
		"key path with space": func(c *Config) { c.Tunnels[0].DNSTT = &DNSTTConfig{PrivateKey: "/opt/my key"} },
		"relative key path":   func(c *Config) { c.Tunnels[0].DNSTT = &DNSTTConfig{PrivateKey: "k/server.key"} },
		"vaydns fallback": func(c *Config) {
			c.Tunnels[0].Transport = TransportVayDNS
			c.Tunnels[0].VayDNS = &VayDNSConfig{Fallback: "8.8.8.8"}
		},
		"domain": func(c *Config) { c.Tunnels[0].Domain = "bad domain" },
	}
	for name, mutate := range cases {
		c := base()
		mutate(c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	// Ordinary passwords with characters systemd treats specially are fine.
	c := base()
	c.Backends[0].Socks = &SocksConfig{User: "user", Password: `pa$$ %w0rd "x" \y`}
	if err := c.Validate(); err != nil {
		t.Errorf("password with special characters rejected: %v", err)
	}
}
