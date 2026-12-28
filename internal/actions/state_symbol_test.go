package actions

import (
	"testing"

	"github.com/net2share/dnstm/internal/service"
)

func TestStateSymbol(t *testing.T) {
	for want, s := range map[string]service.State{
		"●": {Active: true},
		"✗": {Active: true, Failing: true}, // runs for a moment
		"○": {},
	} {
		if got := StateSymbol(s); got != want {
			t.Errorf("%+v: %s, want %s", s, got, want)
		}
	}
}
