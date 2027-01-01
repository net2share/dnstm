package actions

import (
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/config"
)

func TestRemoveChecks(t *testing.T) {
	cfg := &config.Config{
		Backends: []config.BackendConfig{
			{Tag: "socks", Type: config.BackendSOCKS},
			{Tag: "ssh", Type: config.BackendSSH},
			{Tag: "socks2", Type: config.BackendSOCKS, Address: "127.0.0.1:1081"},
			{Tag: "web", Type: config.BackendCustom, Address: "127.0.0.1:8080"},
			{Tag: "spare", Type: config.BackendCustom, Address: "127.0.0.1:8081"},
			{Tag: "own", Type: config.BackendReverse, Address: "127.0.0.1:8082"},
			{Tag: "left", Type: config.BackendReverse, Address: "127.0.0.1:8083"},
		},
		Tunnels: []config.TunnelConfig{
			{Tag: "t1", Transport: config.TransportVayDNS, Backend: "web", Domain: "t1.example.com"},
			{Tag: "way-out", Transport: config.TransportVayDNS, Backend: "own", Domain: "r.example.com"},
		},
	}
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"unknown backend", CheckBackendRemovable(cfg, "nope"), "not found"},
		{"built-in backend", CheckBackendRemovable(cfg, "socks"), "built-in"},
		{"built-in ssh backend", CheckBackendRemovable(cfg, "ssh"), "built-in"},
		{"socks-type backend of the user's", CheckBackendRemovable(cfg, "socks2"), ""},
		{"backend in use", CheckBackendRemovable(cfg, "web"), "t1"},
		{"removable backend", CheckBackendRemovable(cfg, "spare"), ""},
		{"reverse tunnel's backend", CheckBackendRemovable(cfg, "own"), "dnstm reverse remove -t way-out --force'"},
		{"reverse backend without a tunnel", CheckBackendRemovable(cfg, "left"), ""},
		{"unknown tunnel", CheckTunnelExists(cfg, "nope"), "not found"},
		{"known tunnel", CheckTunnelExists(cfg, "t1"), ""},
	}
	for _, c := range cases {
		switch {
		case c.want == "" && c.err != nil:
			t.Errorf("%s: unexpected error %v", c.name, c.err)
		case c.want != "" && (c.err == nil || !strings.Contains(c.err.Error(), c.want)):
			t.Errorf("%s: got %v, want an error containing %q", c.name, c.err, c.want)
		}
	}
}
