package handlers

import (
	"testing"

	"github.com/net2share/dnstm/internal/config"
)

func TestBackendCategory(t *testing.T) {
	for want, b := range map[string]config.BackendConfig{
		"Built-in (managed)": {Tag: config.BuiltinSocksTag, Type: config.BackendSOCKS},
		"System (external)":  {Tag: config.BuiltinSSHTag, Type: config.BackendSSH},
		"Managed":            {Tag: "mine", Type: config.BackendShadowsocks},
		"Custom (external)":  {Tag: "mine", Type: config.BackendCustom},
	} {
		if got := getBackendCategory(&b); got != want {
			t.Errorf("%s (%s): %q, want %q", b.Tag, b.Type, got, want)
		}
	}
	for _, kind := range []config.BackendType{config.BackendSOCKS, config.BackendSSH} {
		if got := getBackendCategory(&config.BackendConfig{Tag: "mine", Type: kind}); got != "External" {
			t.Errorf("own %s: %q", kind, got)
		}
	}
}
