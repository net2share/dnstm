package config

import "testing"

func TestBuiltInAndManaged(t *testing.T) {
	for _, c := range []struct {
		b                BackendConfig
		builtIn, managed bool
	}{
		{BackendConfig{Tag: "socks", Type: BackendSOCKS}, true, true},
		{BackendConfig{Tag: "ssh", Type: BackendSSH}, true, false},
		{BackendConfig{Tag: "socks2", Type: BackendSOCKS}, false, false},
		{BackendConfig{Tag: "ssh2", Type: BackendSSH}, false, false},
		{BackendConfig{Tag: "socks", Type: BackendCustom}, false, false},
		{BackendConfig{Tag: "ss", Type: BackendShadowsocks}, false, true},
		{BackendConfig{Tag: "way-out", Type: BackendReverse}, false, true},
	} {
		if got := c.b.IsBuiltIn(); got != c.builtIn {
			t.Errorf("%s (%s): IsBuiltIn = %v", c.b.Tag, c.b.Type, got)
		}
		if got := c.b.IsManaged(); got != c.managed {
			t.Errorf("%s (%s): IsManaged = %v", c.b.Tag, c.b.Type, got)
		}
	}
}
