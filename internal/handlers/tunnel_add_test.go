package handlers

import (
	"testing"

	"github.com/net2share/dnstm/internal/config"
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

// The size is stored in a new tunnel. An existing one without it stays at 2.
func TestNewClientIDSize(t *testing.T) {
	for _, tt := range []struct {
		flag   int
		compat bool
		want   int
	}{{0, false, 4}, {2, false, 2}, {8, false, 8}, {0, true, 0}} {
		if got := newClientIDSize(tt.flag, tt.compat); got != tt.want {
			t.Errorf("newClientIDSize(%d, %v) = %d, want %d", tt.flag, tt.compat, got, tt.want)
		}
	}
	if got := (&config.VayDNSConfig{}).VayDNSClientIDSizeForFlag(); got != 2 {
		t.Errorf("a tunnel without a size uses %d, want 2", got)
	}
}
