package handlers

import "testing"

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
