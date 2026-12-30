package handlers

import (
	"slices"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
)

// Each tunnel with a setting that goes away is named, and no other one.
func TestWarnDeprecated(t *testing.T) {
	one, two, plain := vaydnsTunnel("one"), vaydnsTunnel("two"), vaydnsTunnel("plain")
	one.VayDNS = &config.VayDNSConfig{DnsttCompat: true}
	two.VayDNS = &config.VayDNSConfig{ClientIDSize: 4}
	out := &recorder{}
	warnDeprecated(&actions.Context{Output: out}, &config.Config{Tunnels: []config.TunnelConfig{one, two, plain, dnsttTunnel("dnstt", "")}})
	want := []string{"warning: Tunnel 'one': The dnstt-compatible format", "warning: Tunnel 'two': The client ID size"}
	if !slices.EqualFunc(out.calls, want, strings.HasPrefix) {
		t.Errorf("got %q", out.calls)
	}
}
