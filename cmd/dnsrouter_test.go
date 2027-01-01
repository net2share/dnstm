package cmd

import (
	"reflect"
	"testing"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
)

// Only vaydns-server speaks TCP.
func TestDNSRoutes(t *testing.T) {
	off := false
	cfg := &config.Config{Tunnels: []config.TunnelConfig{
		{Domain: "v.example.com", Port: 5310, Transport: config.TransportVayDNS},
		{Domain: "d.example.com", Port: 5311, Transport: config.TransportDNSTT},
		{Domain: "s.example.com", Port: 5312, Transport: config.TransportSlipstream},
		{Domain: "off.example.com", Port: 5313, Transport: config.TransportVayDNS, Enabled: &off},
	}}
	want := []dnsrouter.Route{
		{Domain: "v.example.com", Backend: "127.0.0.1:5310", TCP: true},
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
}
