package router

import (
	"testing"

	"github.com/net2share/dnstm/internal/config"
)

func TestSingleModeTunnel(t *testing.T) {
	on, off := true, false
	tunnels := []config.TunnelConfig{{Tag: "one", Enabled: &off}, {Tag: "two", Enabled: &on}, {Tag: "three", Enabled: &on}}
	for _, tt := range []struct {
		active  string
		tunnels []config.TunnelConfig
		want    string
	}{
		{"three", tunnels, "three"},
		{"one", tunnels, "one"}, // also when it is stopped
		{"gone", tunnels, "two"},
		{"", tunnels, "two"},
		{"", tunnels[:1], "one"},
		{"", nil, ""},
	} {
		if got := SingleModeTunnel(&config.Config{Route: config.RouteConfig{Active: tt.active}, Tunnels: tt.tunnels}); got != tt.want {
			t.Errorf("active %q of %d: got %q, want %q", tt.active, len(tt.tunnels), got, tt.want)
		}
	}
}
