package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveRejectsInvalidConfig(t *testing.T) {
	cfg := &Config{
		Route:    RouteConfig{Mode: "single"},
		Backends: []BackendConfig{{Tag: "socks", Type: BackendSOCKS, Address: "127.0.0.1:1080"}},
		Tunnels: []TunnelConfig{{
			Tag: "bad", Transport: TransportDNSTT, Backend: "socks", Domain: "t.example.com", Port: 5310,
			DNSTT: &DNSTTConfig{MTU: 100},
		}},
	}
	path := filepath.Join(t.TempDir(), "config.json")
	err := cfg.saveValidated(path)
	if err == nil || !strings.Contains(err.Error(), "invalid configuration") {
		t.Fatalf("saveValidated() = %v, want an invalid configuration error", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("an invalid config was written")
	}
}

func TestValidateKCPWindowAgainstDefaultQueue(t *testing.T) {
	newCfg := func(window, queue int) *Config {
		c := &Config{
			Route:    RouteConfig{Mode: "single"},
			Backends: []BackendConfig{{Tag: "socks", Type: BackendSOCKS, Address: "127.0.0.1:1080"}},
			Tunnels: []TunnelConfig{{
				Tag: "vay", Transport: TransportVayDNS, Backend: "socks", Domain: "v.example.com", Port: 5310,
				VayDNS: &VayDNSConfig{KCPWindowSize: window, QueueSize: queue},
			}},
		}
		c.ApplyDefaults()
		c.Tunnels[0].VayDNS.QueueSize = queue // keep "unset" when 0
		return c
	}
	if err := newCfg(DefaultVayDNSQueueSize+1, 0).Validate(); err == nil {
		t.Error("kcp_window_size above the default queue size was accepted")
	}
	if err := newCfg(DefaultVayDNSQueueSize, 0).Validate(); err != nil {
		t.Errorf("kcp_window_size equal to the default queue size: %v", err)
	}
	if err := newCfg(1000, 1024).Validate(); err != nil {
		t.Errorf("kcp_window_size within an explicit queue size: %v", err)
	}
}
