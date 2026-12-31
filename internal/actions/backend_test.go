package actions

import (
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/config"
)

// Before the login of the built-in proxy is turned off, the menu says who then
// gets in: with a Slipstream tunnel, everyone who knows its domain.
func TestLoginOffQuestion(t *testing.T) {
	for name, tt := range map[string]struct {
		backend, tunnelOn string
		transport         config.TransportType
		domain            bool
	}{
		"Slipstream":              {config.BuiltinSocksTag, config.BuiltinSocksTag, config.TransportSlipstream, true},
		"VayDNS":                  {config.BuiltinSocksTag, config.BuiltinSocksTag, config.TransportVayDNS, false},
		"Slipstream to another":   {config.BuiltinSocksTag, "own", config.TransportSlipstream, false},
		"a proxy of the user own": {"own", config.BuiltinSocksTag, config.TransportSlipstream, false},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := &Context{
				Values: map[string]interface{}{"tag": tt.backend, "disable": true},
				Config: &config.Config{Tunnels: []config.TunnelConfig{{Tag: "a", Backend: tt.tunnelOn, Transport: tt.transport}}},
			}
			q := Get(ActionBackendAuth).MenuConfirm(ctx)
			if q == nil || q.Description == "" {
				t.Fatal("no question")
			}
			if got := strings.Contains(q.Description, "knowing the domain is enough"); got != tt.domain {
				t.Errorf("%q", q.Description)
			}
			if warning := NoLoginWarning(ctx.Config, tt.backend); (warning == "") != (tt.backend != config.BuiltinSocksTag) {
				t.Errorf("warning %q", warning)
			}
		})
	}
}
