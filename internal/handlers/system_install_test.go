package handlers

import (
	"slices"
	"testing"

	"github.com/net2share/dnstm/internal/binary"
)

func TestInstallMode(t *testing.T) {
	cases := []struct {
		name                  string
		newInstall            bool
		current, requested    string
		wantSet, wantSwitchTo string
	}{
		{"new, default", true, "", "", "single", ""},
		{"new, multi", true, "", "multi", "multi", ""},
		{"reinstall keeps multi", false, "multi", "", "", ""},
		{"reinstall keeps single", false, "single", "", "", ""},
		{"reinstall, same mode", false, "multi", "multi", "", ""},
		{"reinstall switches", false, "multi", "single", "", "single"},
		{"reinstall, no mode is single", false, "", "multi", "", "multi"},
		{"reinstall, no mode, single", false, "", "single", "", ""},
	}
	for _, c := range cases {
		set, sw := installMode(c.newInstall, c.current, c.requested)
		if set != c.wantSet || sw != c.wantSwitchTo {
			t.Errorf("%s: got (%q, %q), want (%q, %q)", c.name, set, sw, c.wantSet, c.wantSwitchTo)
		}
	}
}

// vaydns-client is only for servers that are the way out of a reverse tunnel.
func TestBinariesFor(t *testing.T) {
	cfg := reverseConfig("multi")
	if !slices.Contains(binariesFor(cfg), binary.BinaryVayDNSClient) {
		t.Error("a way out does not get vaydns-client")
	}
	cfg.Exits = nil
	if slices.Contains(binariesFor(cfg), binary.BinaryVayDNSClient) {
		t.Error("another server gets vaydns-client")
	}
}
