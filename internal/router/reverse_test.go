package router

import (
	"os"
	"slices"
	"testing"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/testutil"
)

func TestInstalledTunnelUnits(t *testing.T) {
	testutil.FakeServer(t, []string{"dnstm-a", "dnstm-lost", "dnstm-reverse@lost", "dnstm-dnsrouter", "other-lost"}, nil)
	for _, name := range []string{"dnstm-a", "dnstm-dnsrouter", "dnstm-reverse@a", "dnstm-socks", "other"} {
		if err := os.WriteFile(service.GetServicePath(name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if names, err := InstalledTunnelUnits(); err != nil || !slices.Equal(names, []string{"dnstm-a", "dnstm-lost"}) {
		t.Errorf("tunnels %v, %v", names, err)
	}
	if names, err := reversesvc.Installed(); err != nil || !slices.Equal(names, []string{"dnstm-reverse@a"}) {
		t.Errorf("reverse tunnels %v, %v", names, err)
	}
	if names := service.RunningWithoutUnit(reversesvc.ServicePrefix); !slices.Equal(names, []string{"dnstm-reverse@lost"}) {
		t.Errorf("reverse tunnels without a unit: %v", names)
	}
	// A service that the admin keeps elsewhere is not dnstm's.
	t.Setenv("DNSTM_TEST_FRAGMENT", "/usr/local/lib/systemd/system/x.service")
	if names, err := InstalledTunnelUnits(); err != nil || !slices.Equal(names, []string{"dnstm-a"}) {
		t.Errorf("with units elsewhere: %v, %v", names, err)
	}
}

func TestIsTunnelUnit(t *testing.T) {
	for name, want := range map[string]bool{
		"dnstm-way-out": true, "dnstm-reverse": true, "dnstm-reverse-a": true, // tags that a tunnel can have
		"dnstm-reverse@way-out": false, "dnstm-dnsrouter": false, "dnstm-socks": false,
	} {
		if isTunnelUnit(name) != want {
			t.Errorf("%s: a tunnel %v", name, !want)
		}
	}
}

// A reverse tunnel needs both of its services.
func TestReverseTunnelState(t *testing.T) {
	defer func(old func([]string) map[string]service.State) { serviceStates = old }(serviceStates)
	cfg := &config.Config{
		Backends: []config.BackendConfig{{Tag: "own", Type: config.BackendReverse}, {Tag: "web", Type: config.BackendCustom}},
		Tunnels:  []config.TunnelConfig{{Tag: "way-out", Backend: "own"}, {Tag: "plain", Backend: "web"}},
	}
	up, failing := service.State{Active: true}, service.State{Active: true, Failing: true}
	for name, tt := range map[string]struct {
		tunnel, other service.State
		want          string
	}{
		"both run":         {up, up, "Running"},
		"other stopped":    {up, service.State{}, "Failing"},
		"other failing":    {up, failing, "Failing"},
		"tunnel failing":   {failing, up, "Failing"},
		"both stopped":     {service.State{}, service.State{}, "Stopped"},
		"other left alone": {service.State{}, up, "Stopped"},
	} {
		serviceStates = func(names []string) map[string]service.State {
			states := map[string]service.State{}
			for _, n := range names {
				states[n] = map[string]service.State{"dnstm-way-out": tt.tunnel, "dnstm-reverse@way-out": tt.other, "dnstm-plain": up}[n]
			}
			if len(names) != 3 {
				t.Errorf("asked for %v", names)
			}
			return states
		}
		got := TunnelStates(cfg)
		if got["way-out"].Word() != tt.want || got["plain"].Word() != "Running" {
			t.Errorf("%s: %v", name, got)
		}
	}
}
