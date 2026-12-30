package config

import (
	"fmt"
	"net"
	"strings"
	"testing"
)

// reverseConfig has one reverse tunnel on each side and one ordinary tunnel.
func reverseConfig() *Config {
	return &Config{
		Backends: []BackendConfig{
			{Tag: BuiltinSocksTag, Type: BackendSOCKS, Address: "127.0.0.1:2001"},
			{Tag: "own", Type: BackendReverse, Address: "127.0.0.1:2002", Reverse: &ReverseConfig{Secret: testKey, Proxy: "127.0.0.1:2003"}},
		},
		Tunnels: []TunnelConfig{
			{Tag: "plain", Transport: TransportVayDNS, Backend: BuiltinSocksTag, Domain: "p.example.com", Port: 5310},
			{Tag: "way-out", Transport: TransportVayDNS, Backend: "own", Domain: "r.example.com", Port: 5311},
		},
		Exits: []ExitConfig{{Tag: "home", Domain: "h.example.com", PubKey: testKey, Secret: testKey}},
	}
}

// One tag names one reverse tunnel, on either side.
func TestReverseTagRules(t *testing.T) {
	for name, tt := range map[string]struct {
		change  func(c *Config)
		wantErr string
	}{
		"valid":                         {func(*Config) {}, ""},
		"exit named as a reverse one":   {func(c *Config) { c.Exits[0].Tag = "way-out" }, "exit 'way-out': the tag is already used by a reverse tunnel"},
		"exit named as an ordinary one": {func(c *Config) { c.Exits[0].Tag = "plain" }, ""},
		"reserved":                      {func(c *Config) { c.Exits[0].Tag = "Router" }, "exit 'Router': tag is reserved"},
		"two tunnels, one backend": {func(c *Config) { c.Tunnels[0].Backend = "own" },
			"tunnel 'way-out': the reverse backend 'own' belongs to 'plain' already"},
		"client ID size": {func(c *Config) { c.Tunnels[1].VayDNS = &VayDNSConfig{ClientIDSize: 4} }, "clientid_size cannot be set with a reverse backend"},
	} {
		cfg := reverseConfig()
		tt.change(cfg)
		err := cfg.Validate()
		if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
			t.Errorf("%s: got %v, want %q", name, err, tt.wantErr)
		}
	}
	cfg := reverseConfig()
	cfg.Exits[0].Tag = strings.Repeat("a", 201)
	if err := cfg.CheckUsable(); err == nil {
		t.Error("an exit's tag of 201 characters is accepted, but no unit file can have its name")
	}
}

func TestReverseTags(t *testing.T) {
	cfg := reverseConfig()
	if got := strings.Join(cfg.ReverseTags(), " "); got != "way-out home" {
		t.Errorf("tags: %s", got)
	}
	for in, want := range map[string]string{"HOME": "home", "Way-Out": "way-out", "plain": "plain", "gone": "gone"} {
		if got, err := cfg.ResolveReverseTag(in); err != nil || got != want {
			t.Errorf("%s: %s, %v", in, got, err)
		}
	}
	cfg.Exits = append(cfg.Exits, ExitConfig{Tag: "Home"})
	if _, err := cfg.ResolveReverseTag("HOME"); err == nil || !strings.Contains(err.Error(), "reverse tunnel tag") {
		t.Errorf("two tags match: %v", err)
	}
	for tag, want := range map[string]string{"way-out": "way-out", "HOME": "home", "PLAIN": "plain", "own": "own", "free": ""} {
		if got := reverseConfig().ReverseTagTaken(tag); got != want {
			t.Errorf("%s is taken by %q, want %q", tag, got, want)
		}
	}
	if cfg.GetExitByTag("home") != &cfg.Exits[0] || cfg.GetExitByTag("way-out") != nil {
		t.Error("GetExitByTag")
	}
}

// 'reverse serve' runs with a config that may have been edited by hand.
func TestCheckReverse(t *testing.T) {
	for name, tt := range map[string]struct {
		tag    string
		change func(c *Config)
		ok     bool
	}{
		"inside":           {"way-out", func(*Config) {}, true},
		"outside":          {"home", func(*Config) {}, true},
		"ordinary tunnel":  {"plain", func(*Config) {}, false},
		"unknown":          {"gone", func(*Config) {}, false},
		"open proxy":       {"way-out", func(c *Config) { c.Backends[1].Reverse.Proxy = "0.0.0.0:1080" }, false},
		"no secret":        {"way-out", func(c *Config) { c.Backends[1].Reverse.Secret = "" }, false},
		"no secret, exit":  {"home", func(c *Config) { c.Exits[0].Secret = "" }, false},
		"another's defect": {"home", func(c *Config) { c.Backends[1].Reverse = nil }, true},
	} {
		cfg := reverseConfig()
		tt.change(cfg)
		if err := cfg.CheckReverse(tt.tag); (err == nil) != tt.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestProxyPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	busy := ln.Addr().(*net.TCPAddr).Port
	cfg := reverseConfig()
	for port, wantErr := range map[int]string{
		1023: "between 1024 and 65535", 65536: "between 1024 and 65535",
		busy: "in use", 2001: "in use", 2002: "in use", 2003: "in use", 5310: "in use",
	} {
		if err := cfg.CheckProxyPort(port); err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("port %d: %v, want %q", port, err, wantErr)
		}
	}
	port := cfg.FreeProxyPort()
	if err := cfg.CheckProxyPort(port); err != nil || port < 1080 {
		t.Errorf("free port %d: %v", port, err)
	}
	// Taken in the config only: the next one, though nothing listens.
	cfg.Backends[1].Reverse.Proxy = fmt.Sprintf("127.0.0.1:%d", port)
	if next := cfg.FreeProxyPort(); next <= port {
		t.Errorf("port %d is offered again: %d", port, next)
	}
}
