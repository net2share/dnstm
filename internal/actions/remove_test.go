package actions

import (
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/config"
)

// Every command that removes something needs --force, and says first what that
// means.
func TestRemoveNeedsForce(t *testing.T) {
	for _, a := range registry {
		if name, _, _ := strings.Cut(a.Use, " "); name == "remove" && (a.Confirm == nil || a.Confirm.ForceFlag != "force") {
			t.Errorf("%s does not need --force", a.ID)
		}
	}
	question := Get(ActionTunnelDomainRemove).Confirm
	cfg := &config.Config{
		Backends: []config.BackendConfig{{Tag: "web", Type: config.BackendCustom, Address: "127.0.0.1:8080"}},
		Tunnels:  []config.TunnelConfig{{Tag: "main", Transport: config.TransportVayDNS, Backend: "web", Domain: "m.example.com", Domains: []string{"m.example.net"}}},
	}
	for domain, want := range map[string]string{
		"m.example.net":  "Clients whose link has only m.example.net stop working. So do older clients and apps if their link begins with m.example.net, as they use only the first domain.",
		"m.example.com.": "Clients whose link has only m.example.com stop working. So do older clients and apps if their link begins with m.example.com, as they use only the first domain.",
	} {
		ctx := &Context{Config: cfg, Values: map[string]any{"tag": "main", "domain": domain}}
		if err := question.Check(ctx); err != nil || question.Describe(ctx) != want {
			t.Errorf("%s: %v, %s", domain, err, question.Describe(ctx))
		}
	}
	if err := question.Check(&Context{Config: cfg, Values: map[string]any{"tag": "main"}}); err == nil || !strings.Contains(err.Error(), "--domain/-d is required") {
		t.Errorf("without a domain: %v", err)
	}
}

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
