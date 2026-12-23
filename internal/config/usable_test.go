package config

import "testing"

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
