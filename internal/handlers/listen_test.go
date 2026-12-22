package handlers

import (
	"testing"

	"github.com/net2share/dnstm/internal/config"
)

func TestTunnelListen(t *testing.T) {
	single := &config.Config{Route: config.RouteConfig{Mode: "single", Active: "a"}}
	unset := &config.Config{Route: config.RouteConfig{Active: "a"}} // an empty mode is single
	none := &config.Config{Route: config.RouteConfig{Mode: "single"}}
	multi := &config.Config{Route: config.RouteConfig{Mode: "multi"}}
	for _, c := range []struct {
		name      string
		cfg       *config.Config
		tag, want string
		row       string
	}{
		{"single, active", single, "a", "port 53", "53 (5310 in multi mode)"},
		{"single, other", single, "b", "not active", "5310 in multi mode (not active)"},
		{"empty mode, active", unset, "a", "port 53", "53 (5310 in multi mode)"},
		{"empty mode, other", unset, "b", "not active", "5310 in multi mode (not active)"},
		{"single, none active", none, "a", "not active", "5310 in multi mode (not active)"},
		{"multi", multi, "a", "127.0.0.1:5310", "5310"},
	} {
		if got := TunnelListen(c.cfg, c.tag, 5310); got != c.want {
			t.Errorf("%s: TunnelListen = %q, want %q", c.name, got, c.want)
		}
		if got := tunnelPortRow(c.cfg, &config.TunnelConfig{Tag: c.tag, Port: 5310}); got != c.row {
			t.Errorf("%s: Port row = %q, want %q", c.name, got, c.row)
		}
	}
	if got := tunnelPortRow(nil, &config.TunnelConfig{Tag: "a", Port: 5310}); got != "5310" {
		t.Errorf("no config: Port row = %q, want %q", got, "5310")
	}
}
