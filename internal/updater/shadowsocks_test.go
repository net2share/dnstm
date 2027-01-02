package updater

import (
	"slices"
	"testing"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
)

// An update of ssserver restarts the tunnels with a Shadowsocks backend.
func TestShadowsocksServices(t *testing.T) {
	cfg := &config.Config{
		Backends: []config.BackendConfig{{Tag: "shadow", Type: config.BackendShadowsocks}, {Tag: "web", Type: config.BackendCustom}},
		Tunnels: []config.TunnelConfig{{Tag: "one", Transport: config.TransportSlipstream, Backend: "shadow"},
			{Tag: "two", Transport: config.TransportSlipstream, Backend: "web"}, {Tag: "three", Backend: "gone"}},
	}
	if got := servicesUsing(cfg, binary.BinarySSServer); !slices.Equal(got, []string{"dnstm-one"}) {
		t.Errorf("restarts %q", got)
	}
}
