package config

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestUnknownKeys(t *testing.T) {
	data := []byte(`{
		"listen": {"address": "0.0.0.0:53", "adress": "x"},
		"backends": [{"tag": "socks", "type": "socks", "address": "127.0.0.1:1080", "socks": {"user": "u", "pasword": "p"}}],
		"tunnels": [
			{"tag": "d1", "transport": "dnstt", "backend": "socks", "domain": "d.example.com", "dnstt": {"mtu": 1232, "keep_alive": "5s"}},
			{"Tag": "s1", "transport": "slipstream", "backend": "socks", "domain": "s.example.com"}
		],
		"route": {"mode": "multi"},
		"extra": true
	}`)
	got, err := UnknownKeys(data)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"backends[0].socks.pasword", "extra", "listen.adress", "tunnels[0].dnstt.keep_alive"}
	if !slices.Equal(got, want) {
		t.Errorf("UnknownKeys = %v, want %v", got, want)
	}
}

func TestUnknownKeysNoneInAFullConfig(t *testing.T) {
	cfg := Default()
	cfg.EnsureBuiltinBackends()
	cfg.Tunnels = []TunnelConfig{{Tag: "v1", Transport: TransportVayDNS, Backend: "socks", Domain: "v.example.com", Port: 5310, VayDNS: &VayDNSConfig{MTU: 1232}}}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := UnknownKeys(data); len(got) > 0 {
		t.Errorf("a marshalled config has unknown keys: %v", got)
	}
}
