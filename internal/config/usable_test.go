package config

import (
	"strings"
	"testing"
)

func TestCheckUsable(t *testing.T) {
	vay := func(idle, keep string) *Config {
		return &Config{Tunnels: []TunnelConfig{{Tag: "t", Transport: TransportVayDNS, VayDNS: &VayDNSConfig{IdleTimeout: idle, KeepAlive: keep}}}}
	}
	listen := func(mode, addr string) *Config {
		return &Config{Route: RouteConfig{Mode: mode}, Listen: ListenConfig{Address: addr}}
	}
	long := make([]byte, 201)
	for i := range long {
		long[i] = 'a'
	}
	for name, tt := range map[string]struct {
		cfg *Config
		ok  bool
	}{
		"defaults":         {vay("", ""), true},
		"durations":        {vay("1m", "10s"), true},
		"negative idle":    {vay("-1s", "-2s"), false},
		"zero keepalive":   {vay("10s", "0s"), false},
		"IPv4":             {listen("multi", "0.0.0.0:53"), true},
		"IPv6":             {listen("multi", "[::]:53"), true},
		"no host":          {listen("multi", ":53"), true},
		"no port":          {listen("multi", "garbage"), false},
		"port too high":    {listen("multi", "0.0.0.0:99999"), false},
		"port zero":        {listen("multi", "0.0.0.0:0"), false},
		"unused in single": {listen("single", "garbage"), true},
		"proxy port":       {&Config{Proxy: ProxyConfig{Port: 65535}}, true},
		"proxy port high":  {&Config{Proxy: ProxyConfig{Port: 99999}}, false},
		"negative proxy":   {&Config{Proxy: ProxyConfig{Port: -5}}, false},
		"tag of 200":       {&Config{Tunnels: []TunnelConfig{{Tag: string(long[:200])}}}, true},
		"tag of 201":       {&Config{Tunnels: []TunnelConfig{{Tag: string(long)}}}, false},
	} {
		if err := tt.cfg.CheckUsable(); (err == nil) != tt.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCheckUsableFallback(t *testing.T) {
	for fallback, ok := range map[string]bool{
		"":                 true,
		"127.0.0.1:5333":   false,
		"localhost:5333":   false,
		"127.0.0.1:5334":   true,
		"192.0.2.1:5333":   true,
		"example.com:5333": true,
	} {
		tun := TunnelConfig{Tag: "t", Transport: TransportVayDNS, Domain: "t.example.com", Port: 5333, VayDNS: &VayDNSConfig{Fallback: fallback}}
		cfg := &Config{Route: RouteConfig{Mode: "multi"}, Listen: ListenConfig{Address: "0.0.0.0:53"}, Tunnels: []TunnelConfig{tun}}
		if err := cfg.CheckUsable(); (err == nil) != ok {
			t.Errorf("%q: %v", fallback, err)
		}
		cfg.Route.Mode = "single" // the tunnel listens on the server's address and port 53
		if err := cfg.CheckUsable(); err != nil {
			t.Errorf("%q in single mode: %v", fallback, err)
		}
	}
}

// domain returns one of n characters.
func domain(n int) string { return strings.Repeat("abcdefghi.", 30)[:n-1] + "x" }

// The limits are where dnstt-client v1.20260501.0 and slipstream-client
// v2026.12.24.1 stop working.
func TestCheckClientDomain(t *testing.T) {
	for _, tt := range []struct {
		transport TransportType
		domain    string
		ok        bool
	}{
		{TransportDNSTT, domain(101), true}, {TransportDNSTT, domain(101) + ".", true}, {TransportDNSTT, domain(102), false},
		{TransportSlipstream, domain(33), true}, {TransportSlipstream, domain(33) + ".", true}, {TransportSlipstream, domain(34), false},
		{TransportVayDNS, domain(102), true},
	} {
		tun := TunnelConfig{Tag: "t", Transport: tt.transport, Domain: tt.domain}
		if err := tun.CheckClientDomain(); (err == nil) != tt.ok {
			t.Errorf("%s with %d characters: %v", tt.transport, len(tt.domain), err)
		}
	}
	// A server that has such a tunnel already can still be changed, and its
	// config loaded.
	cfg := &Config{Backends: []BackendConfig{{Tag: "b", Type: BackendCustom, Address: "127.0.0.1:80"}},
		Tunnels: []TunnelConfig{{Tag: "t", Transport: TransportDNSTT, Backend: "b", Domain: domain(102)}}}
	if err := cfg.Validate(); err != nil {
		t.Errorf("an existing tunnel: %v", err)
	}
	if err := cfg.CheckUsable(); err != nil {
		t.Errorf("a loaded config: %v", err)
	}
}

// The limits are where real vaydns v0.2.8 clients stop working.
func TestCheckUsableVayDNSLimits(t *testing.T) {
	const short = "t.example.com"
	const long = "a-rather-long-label-for-a-domain.and-another-quite-long-one.example.com"
	for name, tt := range map[string]struct {
		domain string
		vay    VayDNSConfig
		ok     bool
	}{
		"client ID fits":            {short, VayDNSConfig{ClientIDSize: 120}, true},
		"client ID too long":        {short, VayDNSConfig{ClientIDSize: 121}, false},
		"long domain, fits":         {long, VayDNSConfig{ClientIDSize: 85}, true},
		"long domain, too long":     {long, VayDNSConfig{ClientIDSize: 86}, false},
		"longest domain, no ID set": {domain(204), VayDNSConfig{}, true},
		"domain too long":           {domain(208), VayDNSConfig{}, false},
		"compat, fits":              {domain(190), VayDNSConfig{DnsttCompat: true}, true},
		"compat, domain too long":   {domain(192), VayDNSConfig{DnsttCompat: true}, false},
		"record type a, small MTU":  {short, VayDNSConfig{RecordType: "a", MTU: 729}, false},
		"record type a, MTU fits":   {short, VayDNSConfig{RecordType: "a", MTU: 730}, true},
		"record type a, no MTU set": {short, VayDNSConfig{RecordType: "a"}, true},
		"aaaa, smallest MTU":        {short, VayDNSConfig{RecordType: "aaaa", MTU: 512}, true},
		"cname, domain fits":        {domain(118), VayDNSConfig{RecordType: "cname"}, true},
		"cname, domain too long":    {domain(119), VayDNSConfig{RecordType: "cname"}, false},
		"ns, domain too long":       {domain(119), VayDNSConfig{RecordType: "ns"}, false},
		"mx, domain too long":       {domain(119), VayDNSConfig{RecordType: "mx"}, false},
		"srv, domain too long":      {domain(119), VayDNSConfig{RecordType: "srv"}, false},
		"txt, domain fits":          {domain(119), VayDNSConfig{RecordType: "txt"}, true},
		"largest window":            {short, VayDNSConfig{QueueSize: 65535, KCPWindowSize: 65535}, true},
		"window too large":          {short, VayDNSConfig{QueueSize: 70000, KCPWindowSize: 65536}, false},
		"queue over 65535":          {short, VayDNSConfig{QueueSize: 100000}, true},
		"largest default window":    {short, VayDNSConfig{QueueSize: 131071}, true},
		"default window too large":  {short, VayDNSConfig{QueueSize: 131072}, false},
		"large queue, small window": {short, VayDNSConfig{QueueSize: 1000000, KCPWindowSize: 100}, true},
	} {
		tun := TunnelConfig{Tag: "t", Transport: TransportVayDNS, Domain: tt.domain, VayDNS: &tt.vay}
		if err := tun.CheckUsable(); (err == nil) != tt.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}
