package router

import (
	"errors"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
)

// A switch with a tunnel that cannot be built is refused while planning,
// before any service is touched (this test runs no systemctl).
func TestSwitchRefusedBeforeStopping(t *testing.T) {
	cfg := &config.Config{
		Route:    config.RouteConfig{Mode: "single", Active: "nokey"},
		Backends: []config.BackendConfig{{Tag: "socks", Type: config.BackendSOCKS, Address: "127.0.0.1:1080"}},
		Tunnels: []config.TunnelConfig{
			{Tag: "nokey", Transport: config.TransportDNSTT, Backend: "socks", Domain: "a.example.com", Port: 5310, DNSTT: &config.DNSTTConfig{}},
		},
	}
	r := &Router{config: cfg, dnsrouter: dnsrouter.NewService()}
	err := r.SwitchMode("multi")
	if !errors.Is(err, ErrNotApplied) || !strings.Contains(err.Error(), "private key path not set") {
		t.Fatalf("got %v, want a refusal that changed nothing", err)
	}
	if cfg.Route.Mode != "single" {
		t.Errorf("mode changed to %s", cfg.Route.Mode)
	}
}
