package config

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

func TestVayDNSConfig_ResolvedVayDNSIdleTimeout(t *testing.T) {
	tests := []struct {
		name string
		v    *VayDNSConfig
		want string
	}{
		{"nil", nil, "10s"},
		{"default native", &VayDNSConfig{}, "10s"},
		{"default compat", &VayDNSConfig{DnsttCompat: true}, "2m"},
		{"explicit overrides compat default", &VayDNSConfig{DnsttCompat: true, IdleTimeout: "90s"}, "90s"},
		{"explicit native", &VayDNSConfig{IdleTimeout: "30s"}, "30s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if g := tt.v.ResolvedVayDNSIdleTimeout(); g != tt.want {
				t.Errorf("ResolvedVayDNSIdleTimeout() = %q, want %q", g, tt.want)
			}
		})
	}
}

func TestVayDNSConfig_ResolvedVayDNSKeepAlive(t *testing.T) {
	tests := []struct {
		name string
		v    *VayDNSConfig
		want string
	}{
		{"nil", nil, "2s"},
		{"default native", &VayDNSConfig{}, "2s"},
		{"default compat", &VayDNSConfig{DnsttCompat: true}, "10s"},
		{"explicit", &VayDNSConfig{KeepAlive: "3s"}, "3s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if g := tt.v.ResolvedVayDNSKeepAlive(); g != tt.want {
				t.Errorf("ResolvedVayDNSKeepAlive() = %q, want %q", g, tt.want)
			}
		})
	}
}

func TestVayDNSConfig_VayDNSClientIDSizeForFlag(t *testing.T) {
	tests := []struct {
		name string
		v    *VayDNSConfig
		want int
	}{
		{"nil", nil, 0},
		{"native default", &VayDNSConfig{}, 0},
		{"2 bytes allow 4 too", &VayDNSConfig{ClientIDSize: 2}, 0},
		{"other size", &VayDNSConfig{ClientIDSize: 3}, 3},
		{"native explicit", &VayDNSConfig{ClientIDSize: 4}, 4},
		{"compat omits flag", &VayDNSConfig{DnsttCompat: true}, 0},
		{"compat ignores clientid", &VayDNSConfig{DnsttCompat: true, ClientIDSize: 4}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if g := tt.v.VayDNSClientIDSizeForFlag(); g != tt.want {
				t.Errorf("VayDNSClientIDSizeForFlag() = %d, want %d", g, tt.want)
			}
		})
	}
}

// The settings that go away are named, and only those that have an effect: a
// size of 2, which older versions of dnstm saved, has none.
func TestVayDNSConfigDeprecated(t *testing.T) {
	for name, tt := range map[string]struct {
		v    *VayDNSConfig
		want string
	}{
		"nil":     {nil, ""},
		"default": {&VayDNSConfig{MTU: 1232, RecordType: "cname"}, ""},
		"size 2":  {&VayDNSConfig{ClientIDSize: 2}, ""},
		"size 4":  {&VayDNSConfig{ClientIDSize: 4}, "clientid_size"},
		"compat":  {&VayDNSConfig{DnsttCompat: true}, "dnstt_compat"},
	} {
		got := tt.v.Deprecated()
		if tt.want == "" && len(got) != 0 || tt.want != "" && (len(got) != 1 || !strings.Contains(got[0], "("+tt.want+")")) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// Settings of the queue are named if they are not the default, which older
// versions of dnstm saved. A small window can come from its own setting or from
// the queue.
func TestVayDNSConfigQueueAdvice(t *testing.T) {
	const gone, slow = "deprecated.* Remove %s from .*best$", "^The KCP window of %d packets .* Remove %s from"
	for name, tt := range map[string]struct {
		v    *VayDNSConfig
		want string
	}{
		"nil":                      {nil, ""},
		"none":                     {&VayDNSConfig{}, ""},
		"defaults":                 {&VayDNSConfig{QueueSize: 512, QueueOverflow: "drop"}, ""},
		"large queue":              {&VayDNSConfig{QueueSize: 1024}, fmt.Sprintf(gone, "queue_size")},
		"queue 256":                {&VayDNSConfig{QueueSize: 256}, fmt.Sprintf(gone, "queue_size")},
		"block":                    {&VayDNSConfig{QueueOverflow: "block"}, fmt.Sprintf(gone, "queue_overflow")},
		"128":                      {&VayDNSConfig{QueueSize: 512, KCPWindowSize: 128}, fmt.Sprintf(gone, "kcp_window_size")},
		"small queue, good window": {&VayDNSConfig{QueueSize: 200, KCPWindowSize: 200}, fmt.Sprintf(gone, "queue_size and kcp_window_size")},
		"127":                      {&VayDNSConfig{QueueSize: 512, KCPWindowSize: 127}, fmt.Sprintf(slow, 127, "kcp_window_size")},
		"queue 100":                {&VayDNSConfig{QueueSize: 100}, fmt.Sprintf(slow, 50, "queue_size")},
		"all":                      {&VayDNSConfig{QueueSize: 1024, KCPWindowSize: 64, QueueOverflow: "block"}, fmt.Sprintf(slow, 64, "queue_size and kcp_window_size and queue_overflow")},
	} {
		if got := tt.v.QueueAdvice(); tt.want == "" && got != "" || !regexp.MustCompile(tt.want).MatchString(got) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestValidate_VayDNSSessionTiming(t *testing.T) {
	base := Config{
		Backends: []BackendConfig{
			{Tag: "socks", Type: BackendSOCKS, Address: "127.0.0.1:1080"},
		},
	}

	t.Run("keepalive must be less than idle", func(t *testing.T) {
		cfg := base
		cfg.Tunnels = []TunnelConfig{{
			Tag:       "t",
			Transport: TransportVayDNS,
			Backend:   "socks",
			Domain:    "d.example.com",
			VayDNS:    &VayDNSConfig{IdleTimeout: "5s", KeepAlive: "5s"},
		}}
		err := cfg.Validate()
		if err == nil || !strings.Contains(err.Error(), "keep_alive must be less") {
			t.Fatalf("Validate() = %v, want keep_alive error", err)
		}
	})

	t.Run("invalid idle_timeout", func(t *testing.T) {
		cfg := base
		cfg.Tunnels = []TunnelConfig{{
			Tag:       "t",
			Transport: TransportVayDNS,
			Backend:   "socks",
			Domain:    "d.example.com",
			VayDNS:    &VayDNSConfig{IdleTimeout: "bogus", KeepAlive: "1s"},
		}}
		err := cfg.Validate()
		if err == nil || !strings.Contains(err.Error(), "invalid vaydns.idle_timeout") {
			t.Fatalf("Validate() = %v, want parse error", err)
		}
	})

	t.Run("clientid_size with dnstt_compat", func(t *testing.T) {
		cfg := base
		cfg.Tunnels = []TunnelConfig{{
			Tag:       "t",
			Transport: TransportVayDNS,
			Backend:   "socks",
			Domain:    "d.example.com",
			VayDNS:    &VayDNSConfig{DnsttCompat: true, ClientIDSize: 4},
		}}
		err := cfg.Validate()
		if err == nil || !strings.Contains(err.Error(), "clientid_size cannot be set with dnstt_compat") {
			t.Fatalf("Validate() = %v, want compat conflict error", err)
		}
	})

	t.Run("negative clientid_size", func(t *testing.T) {
		cfg := base
		cfg.Tunnels = []TunnelConfig{{
			Tag:       "t",
			Transport: TransportVayDNS,
			Backend:   "socks",
			Domain:    "d.example.com",
			VayDNS:    &VayDNSConfig{ClientIDSize: -1},
		}}
		err := cfg.Validate()
		if err == nil || !strings.Contains(err.Error(), "clientid_size must not be negative") {
			t.Fatalf("Validate() = %v, want clientid error", err)
		}
	})
}
