package handlers

import (
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
)

func TestCheckTransportFlags(t *testing.T) {
	for _, tt := range []struct {
		transport config.TransportType
		given     string
		wantErr   string
	}{
		{config.TransportVayDNS, "mtu queue-size record-type dnstt-compat", ""},
		{config.TransportDNSTT, "mtu port", ""},
		{config.TransportSlipstream, "port tag", ""},
		{config.TransportDNSTT, "queue-size log-level", "--queue-size, --log-level cannot be used with --transport dnstt"},
		{config.TransportSlipstream, "mtu", "--mtu cannot be used with --transport slipstream"},
	} {
		ctx := &actions.Context{Given: map[string]bool{}}
		for _, name := range strings.Fields(tt.given) {
			ctx.Given[name] = true
		}
		got := ""
		if err := checkTransportFlags(ctx, tt.transport); err != nil {
			got = err.Error()
		}
		if got != tt.wantErr {
			t.Errorf("%s with %s: %q, want %q", tt.transport, tt.given, got, tt.wantErr)
		}
	}
}

// Every flag in vaydnsFlags must exist, and every VayDNS flag must be in it.
func TestVaydnsFlagsMatchTunnelAdd(t *testing.T) {
	want := map[string]bool{}
	for _, name := range vaydnsFlags {
		want[name] = true
	}
	for _, input := range actions.Get(actions.ActionTunnelAdd).Inputs {
		vaydnsOnly := strings.HasPrefix(input.Description, "VayDNS: ")
		if vaydnsOnly != want[input.Name] {
			t.Errorf("%s: VayDNS only %v, in vaydnsFlags %v", input.Name, vaydnsOnly, want[input.Name])
		}
		delete(want, input.Name)
	}
	for name := range want {
		t.Errorf("no flag %s", name)
	}
}

func TestTunnelAddRefusesOtherTransportsFlags(t *testing.T) {
	cfg := &config.Config{Backends: []config.BackendConfig{{Tag: "b", Type: config.BackendCustom, Address: "127.0.0.1:1"}}}
	ctx := &actions.Context{
		Values: map[string]interface{}{"transport": "dnstt", "backend": "b", "domain": "t.example.com", "queue-size": 2000},
		Given:  map[string]bool{"queue-size": true},
	}
	err := addTunnelNonInteractive(ctx, cfg)
	if err == nil || !strings.Contains(err.Error(), "--queue-size cannot be used") {
		t.Errorf("err = %v", err)
	}
}
