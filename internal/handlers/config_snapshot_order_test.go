package handlers

import (
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/dnsrouter"
)

// A restore after a failed change starts units in a fixed order, the DNS
// router last.
func TestRestoreOrder(t *testing.T) {
	units := map[string]unitState{
		dnsrouter.ServiceName: {}, "dnstm-zeta": {}, "dnstm-alpha": {}, "dnstm-socks": {}, "dnstm-mid": {},
	}
	want := "dnstm-alpha,dnstm-mid,dnstm-socks,dnstm-zeta," + dnsrouter.ServiceName
	for range 10 {
		if got := strings.Join(restoreOrder(units), ","); got != want {
			t.Fatalf("restoreOrder = %s, want %s", got, want)
		}
	}
}
