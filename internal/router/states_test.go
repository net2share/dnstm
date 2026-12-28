package router

import (
	"testing"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/service"
)

func TestTunnelStates(t *testing.T) {
	defer func(old func([]string) map[string]service.State) { serviceStates = old }(serviceStates)
	serviceStates = func(names []string) map[string]service.State {
		states := map[string]service.State{}
		for _, name := range names {
			states[name] = service.State{Run: name, Failing: name == "dnstm-b"}
		}
		return states
	}
	cfg := &config.Config{Tunnels: []config.TunnelConfig{{Tag: "a"}, {Tag: "b"}}}
	got := TunnelStates(cfg)
	if len(got) != 2 || got["a"].Run != "dnstm-a" || got["b"].Run != "dnstm-b" {
		t.Errorf("got %+v", got)
	}
	if s := NewTunnel(&cfg.Tunnels[1]).StatusString(); s != "Failing" {
		t.Errorf("status %q", s)
	}
}
