package handlers

import "testing"

func TestSSHTunUserHint(t *testing.T) {
	for _, tt := range []struct {
		setUp, interactive bool
		want               string
	}{
		{false, false, "Run 'dnstm install' first"},
		{true, false, "Run 'dnstm update --force' to install it"},
		{true, true, "Choose Update in the main menu to install it"},
	} {
		if got := sshtunUserHint(tt.setUp, tt.interactive); got != tt.want {
			t.Errorf("set up %v, menu %v: got %q", tt.setUp, tt.interactive, got)
		}
	}
}
