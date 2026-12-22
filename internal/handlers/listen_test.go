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
		cfg       *config.Config
		tag, want string
		row       string
	}{
		{single, "a", "port 53", "53 (5310 in multi mode)"},
		{single, "b", "not active", "5310 in multi mode (not active)"},
		{unset, "a", "port 53", "53 (5310 in multi mode)"},
		{none, "a", "not active", "5310 in multi mode (not active)"},
		{multi, "a", "127.0.0.1:5310", "5310"},
	} {
		if got := TunnelListen(c.cfg, c.tag, 5310); got != c.want {
			t.Errorf("%s %s: TunnelListen = %q, want %q", c.cfg.Route.Mode, c.tag, got, c.want)
		}
		if got := tunnelPortRow(c.cfg, &config.TunnelConfig{Tag: c.tag, Port: 5310}); got != c.row {
			t.Errorf("%s %s: Port row = %q, want %q", c.cfg.Route.Mode, c.tag, got, c.row)
		}
	}
}
