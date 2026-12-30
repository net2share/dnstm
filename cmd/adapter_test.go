package cmd

import (
	"errors"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/transport"
)

func TestCheckFlagValue(t *testing.T) {
	// Not all have a build for every platform.
	available := map[string]bool{}
	for _, tr := range []config.TransportType{config.TransportVayDNS, config.TransportSlipstream, config.TransportDNSTT} {
		available[string(tr)] = transport.Available(tr) == nil
	}
	sel := actions.InputField{
		Name: "transport", Type: actions.InputTypeSelect,
		Options: actions.TransportOptions(),
	}
	dynamic := actions.InputField{
		Name: "backend", Type: actions.InputTypeSelect,
		OptionsFunc: func(*actions.Context) []actions.SelectOption { return nil },
	}
	validated := actions.InputField{
		Name: "domain", Type: actions.InputTypeText,
		Validate: func(v string) error {
			if v == "bad" {
				return errors.New("bad value")
			}
			return nil
		},
	}

	tests := []struct {
		name    string
		input   actions.InputField
		value   string
		wantErr bool
	}{
		{"every transport accepted", sel, "vaydns", false},
		{"slipstream", sel, "slipstream", !available["slipstream"]},
		{"unknown choice", sel, "bogus", true},
		{"config-dependent choices left to the handler", dynamic, "anything", false},
		{"validator runs", validated, "bad", true},
		{"validator passes", validated, "ok", false},
		{"empty value skips the validator", validated, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := &actions.Context{Values: map[string]interface{}{tt.input.Name: tt.value}}
			if err := checkFlagValue(ctx, tt.input); (err != nil) != tt.wantErr {
				t.Errorf("checkFlagValue(%q) = %v, wantErr %v", tt.value, err, tt.wantErr)
			}
		})
	}

	for tr, want := range available {
		found := false
		for _, o := range actions.TransportOptions() {
			found = found || o.Value == tr
		}
		if found != want {
			t.Errorf("TransportOptions() has %q: %v, want %v", tr, found, want)
		}
	}
}
