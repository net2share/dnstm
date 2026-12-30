package config

import (
	"strings"
	"testing"
)

func TestValidateDomain(t *testing.T) {
	ok := []string{"t.example.com", "T1.Example.COM", "a-b.c-d.io", "t_1.example.com", "x." + strings.Repeat("a", 63) + ".com"}
	bad := []string{"localhost", "t.example.com.", ".example.com", "t..example.com", "-t.example.com",
		"t-.example.com", "t example.com", "t.example.com\nX", strings.Repeat("a", 64) + ".com"}
	for _, d := range ok {
		if err := ValidateDomain(d); err != nil {
			t.Errorf("ValidateDomain(%q) = %v", d, err)
		}
	}
	for _, d := range bad {
		if err := ValidateDomain(d); err == nil {
			t.Errorf("ValidateDomain(%q) accepted", d)
		}
	}
}

func TestValidateHostPort(t *testing.T) {
	ok := []string{"127.0.0.1:22", "[::1]:1080", "localhost:8080", "backend.internal:443",
		"my_ssh:22", "[fe80::1%eth0]:22", "[fe80::1%enp1s0.100]:22", "host.example.com.:22"}
	bad := []string{"127.0.0.1", "127.0.0.1:0", "127.0.0.1:65536", "127.0.0.1:ssh", "127.0.0.1:+22", ":22",
		"127.0.0.1:22\nExecStartPre=+/bin/sh", "bad host:22",
		"[fe80::1%\nExecStartPre=+/bin/sh -c id]:22", "[fe80::1%a b]:22", "[::1%]:22", "127.0.0.1%eth0:22"}
	for _, a := range ok {
		if err := ValidateHostPort(a); err != nil {
			t.Errorf("ValidateHostPort(%q) = %v", a, err)
		}
	}
	for _, a := range bad {
		if err := ValidateHostPort(a); err == nil {
			t.Errorf("ValidateHostPort(%q) accepted", a)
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
		"domain":                 func(c *Config) { c.Tunnels[0].Domain = "bad domain" },
		"socks password latin1":  func(c *Config) { c.Backends[0].Socks = &SocksConfig{User: "u", Password: "p\xe4ss"} },
		"socks password nonchar": func(c *Config) { c.Backends[0].Socks = &SocksConfig{User: "u", Password: "p\ufffeq"} },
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

func TestNormalize(t *testing.T) {
	c := &Config{
		Backends: []BackendConfig{{Tag: "b", Address: " 127.0.0.1:22 "}},
		Tunnels:  []TunnelConfig{{Tag: "t", Domain: " t.example.com. ", VayDNS: &VayDNSConfig{Fallback: " 8.8.8.8:53"}}},
		Exits:    []ExitConfig{{Tag: "e", Domain: " r.example.com. "}},
	}
	c.Normalize()
	if c.Exits[0].Domain != "r.example.com" {
		t.Errorf("not normalized: %q", c.Exits[0].Domain)
	}
	if c.Tunnels[0].Domain != "t.example.com" || c.Backends[0].Address != "127.0.0.1:22" || c.Tunnels[0].VayDNS.Fallback != "8.8.8.8:53" {
		t.Errorf("not normalized: %q %q %q", c.Tunnels[0].Domain, c.Backends[0].Address, c.Tunnels[0].VayDNS.Fallback)
	}
}

func TestValidateSlipstreamKeyPair(t *testing.T) {
	for name, sc := range map[string]*SlipstreamConfig{
		"cert only": {Cert: "/opt/c.pem"},
		"key only":  {Key: "/opt/k.pem"},
	} {
		cfg := &Config{
			Route:    RouteConfig{Mode: "single"},
			Backends: []BackendConfig{{Tag: "socks", Type: BackendSOCKS, Address: "127.0.0.1:1080"}},
			Tunnels:  []TunnelConfig{{Tag: "s1", Transport: TransportSlipstream, Backend: "socks", Domain: "s.example.com", Port: 5310, Slipstream: sc}},
		}
		if err := cfg.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
		cfg.Tunnels[0].Slipstream = &SlipstreamConfig{Cert: "/opt/c.pem", Key: "/opt/k.pem"}
		if err := cfg.Validate(); err != nil {
			t.Errorf("both set: %v", err)
		}
	}
}

func TestCheckNewDomain(t *testing.T) {
	cfg := &Config{Route: RouteConfig{Mode: "multi"}, Tunnels: []TunnelConfig{{Tag: "one", Domain: "T.example.com"}}}
	for domain, want := range map[string]string{
		"other.example.com": "",
		"not a domain":      "at least two labels",
		"T.example.com":     "already used by one",
		"t.example.com":     "as 'T.example.com' (DNS names ignore case)",
	} {
		if err := cfg.CheckNewDomain(domain); (err != nil) != (want != "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", domain, err, want)
		}
	}
	cfg.Route.Mode = "single"
	if err := cfg.CheckNewDomain("t.example.com"); err != nil {
		t.Errorf("single mode allows a domain twice: %v", err)
	}
}
