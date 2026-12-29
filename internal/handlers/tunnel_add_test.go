package handlers

import (
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/router"
)

func TestIntBetween(t *testing.T) {
	check := intBetween("MTU", 512, 1400)
	for _, v := range []string{"512", "1232", "1400"} {
		if err := check(v); err != nil {
			t.Errorf("%q rejected: %v", v, err)
		}
	}
	for _, v := range []string{"", "511", "1401", "abc", "12.5", " 600"} {
		if err := check(v); err == nil {
			t.Errorf("%q accepted", v)
		} else if want := "MTU must be a number between 512 and 1400"; err.Error() != want {
			t.Errorf("%q: error %q, want %q", v, err, want)
		}
	}
}

// The size is stored in a new tunnel. An existing one, with none or 2, takes
// clients with 2 and 4 bytes.
func TestNewTunnelClientIDSize(t *testing.T) {
	for _, tt := range []struct {
		values map[string]any
		want   int
	}{
		{map[string]any{}, 0}, // vaydns-server and its clients decide
		{map[string]any{"clientid-size": 2}, 2},
		{map[string]any{"clientid-size": 4}, 4},
		{map[string]any{"clientid-size": 8}, 8},
		{map[string]any{"dnstt-compat": true}, 0},
	} {
		v, err := vaydnsFromFlags(&actions.Context{Values: tt.values}, config.DefaultMTU)
		if err != nil || v.ClientIDSize != tt.want {
			t.Errorf("%v: got %+v, %v, want a size of %d", tt.values, v, err, tt.want)
		}
	}
	for size, want := range map[int]string{0: "2 or 4 bytes", 2: "2 or 4 bytes", 4: "4 bytes"} {
		tunnel := router.NewTunnel(&config.TunnelConfig{Transport: config.TransportVayDNS, VayDNS: &config.VayDNSConfig{ClientIDSize: size}})
		if info := tunnel.GetFormattedInfo("", ""); !strings.Contains(info, "ClientID:  "+want+"\n") {
			t.Errorf("status of a tunnel with a size of %d:\n%s", size, info)
		}
	}
}
