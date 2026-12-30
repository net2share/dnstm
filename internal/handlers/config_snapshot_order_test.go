package handlers

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/testutil"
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

// A service that keeps crashing need not run after a restore, though it was
// active for a moment when the snapshot was taken. It is started again.
func TestSnapshotOfCrashingService(t *testing.T) {
	names := []string{"dnstm-crashes", "dnstm-runs", "dnstm-stopped"}
	testutil.FakeServer(t, names[:2], nil)
	prev := config.TunnelsDir
	t.Cleanup(func() { config.TunnelsDir = prev })
	config.TunnelsDir = t.TempDir()
	for _, name := range names {
		if err := os.WriteFile(service.GetServicePath(name), nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	fakeStates(t, func(name string) service.State {
		crashes := name == "dnstm-crashes"
		return service.State{Active: name != "dnstm-stopped", Age: time.Second, Restarted: crashes, Failing: crashes}
	})
	s, err := takeSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if got := s.runningUnits(); !slices.Equal(got, []string{"dnstm-runs"}) {
		t.Errorf("must run after a restore: %v", got)
	}
	if !s.units["dnstm-crashes"].active || !s.units["dnstm-runs"].active || s.units["dnstm-stopped"].active {
		t.Errorf("to be started by a restore: %+v", s.units)
	}
}
