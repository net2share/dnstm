package cmd

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/testutil"
)

// Only vaydns-server speaks TCP.
func TestDNSRoutes(t *testing.T) {
	off := false
	cfg := &config.Config{Tunnels: []config.TunnelConfig{
		{Domain: "v.example.com", Domains: []string{"v.example.net"}, Port: 5310, Transport: config.TransportVayDNS},
		{Domain: "d.example.com", Port: 5311, Transport: config.TransportDNSTT},
		{Domain: "s.example.com", Port: 5312, Transport: config.TransportSlipstream},
		{Domain: "off.example.com", Port: 5313, Transport: config.TransportVayDNS, Enabled: &off},
	}}
	want := []dnsrouter.Route{
		{Domain: "v.example.com", Backend: "127.0.0.1:5310", TCP: true},
		{Domain: "v.example.net", Backend: "127.0.0.1:5310", TCP: true},
		{Domain: "d.example.com", Backend: "127.0.0.1:5311"},
		{Domain: "s.example.com", Backend: "127.0.0.1:5312"},
	}
	got := dnsRoutes(cfg)
	for i := range got {
		if (got[i].TellsApart != nil) != got[i].TCP {
			t.Errorf("%s: only VayDNS can tell resolvers apart", got[i].Domain)
		}
		got[i].TellsApart = nil
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	for _, tr := range testutil.Transports(t) {
		if !slices.ContainsFunc(cfg.Tunnels, func(c config.TunnelConfig) bool { return c.Transport == tr }) {
			t.Errorf("this test does not know %s: does its server speak TCP, as dnsRoutes must say?", tr)
		}
	}
}

// The router moves only from an address that is not the server's own, and only
// once there is another one.
func TestLaterAddress(t *testing.T) {
	uplink, resolve, wait := isUplink, resolveListen, addressCheck
	t.Cleanup(func() { isUplink, resolveListen, addressCheck = uplink, resolve, wait })
	addressCheck = time.Millisecond
	const bridge, own = "172.17.0.1:53", "203.0.113.7:53"
	// steps are the addresses that the server has, one after the other.
	type state struct {
		addr   string
		uplink bool
	}
	for name, tt := range map[string]struct {
		configured, used string
		steps            []state
		want             string
	}{
		"own address from the start":  {"0.0.0.0:53", own, []state{{own, true}}, ""},
		"comes late":                  {"0.0.0.0:53", bridge, []state{{bridge, false}, {bridge, false}, {own, true}}, own},
		"comes before the first look": {"0.0.0.0:53", bridge, []state{{own, true}}, own},
		"never comes":                 {"0.0.0.0:53", bridge, []state{{bridge, false}}, ""},
		"another bridge":              {"0.0.0.0:53", bridge, []state{{bridge, false}, {"172.18.0.1:53", false}}, ""},
		"only the route comes late":   {"0.0.0.0:53", own, []state{{own, false}, {own, true}}, ""},
		"set by the admin":            {bridge, bridge, []state{{bridge, false}, {own, true}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			step := 0
			isUplink = func() bool {
				now := tt.steps[min(step, len(tt.steps)-1)]
				step++
				return now.uplink
			}
			resolveListen = func(string) string { return tt.steps[min(step-1, len(tt.steps)-1)].addr }
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer cancel()
			if got := laterAddress(ctx, tt.configured, tt.used); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
