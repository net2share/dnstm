package handlers

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/service"
)

func TestCheckTunnels(t *testing.T) {
	prevActive, prevStop, prevDelay := isServiceActive, stopTunnel, healthCheckDelay
	defer func() { isServiceActive, stopTunnel, healthCheckDelay = prevActive, prevStop, prevDelay }()
	healthCheckDelay = time.Millisecond

	enabled := true
	cfg := &config.Config{
		Route: config.RouteConfig{Mode: "multi"},
		Proxy: config.ProxyConfig{Port: 1080}, // it listens at its backend's address
		Backends: []config.BackendConfig{
			{Tag: config.BuiltinSocksTag, Type: config.BackendSOCKS, Address: "127.0.0.1:1085"},
			{Tag: "old", Type: config.BackendShadowsocks, Shadowsocks: &config.ShadowsocksConfig{Password: "x"}},
			{Tag: "new", Type: config.BackendShadowsocks, Shadowsocks: &config.ShadowsocksConfig{Password: "x", BlockPrivate: true}},
		},
		Tunnels: []config.TunnelConfig{{Tag: "a", Backend: "old", Enabled: &enabled}, {Tag: "b", Backend: "new", Enabled: &enabled}},
	}
	names := servicesToRun(cfg)
	if want := []string{"dnstm-a", "dnstm-b", "dnstm-dnsrouter", "dnstm-socks"}; !slices.Equal(names, want) {
		t.Errorf("services %v, want %v", names, want)
	}

	var stopped []string
	stopTunnel = func(t *config.TunnelConfig) error { stopped = append(stopped, t.Tag); return nil }
	proxyUp := true
	isServiceActive = func(name string) bool { return name != "dnstm-socks" || proxyUp }
	fakeStates(t, func(name string) service.State { return service.State{Active: isServiceActive(name)} })
	if err := checkTunnels(cfg, names); err != nil || stopped != nil {
		t.Errorf("proxy up: %v, stopped %v", err, stopped)
	}
	proxyUp = false
	if err := checkTunnels(cfg, []string{"dnstm-a"}); err != nil || stopped != nil {
		t.Errorf("a tunnel without the block: %v, stopped %v", err, stopped)
	}
	if err := checkTunnels(cfg, []string{"dnstm-b"}); err == nil || !strings.Contains(err.Error(), "holds 127.0.0.1:1085,") || !slices.Equal(stopped, []string{"b"}) {
		t.Errorf("proxy down: %v, stopped %v", err, stopped)
	}

	// A proxy that keeps crashing is active at times, also when the tunnel
	// is not.
	proxyUp = true
	for name, tunnelUp := range map[string]bool{"tunnel up": true, "tunnel down": false} {
		stopped = nil
		run := 0
		fakeStates(t, func(name string) service.State {
			if name != "dnstm-socks" {
				return service.State{Active: tunnelUp}
			}
			run++
			return service.State{Active: true, Restarted: true, Run: strconv.Itoa(run)}
		})
		if err := checkTunnels(cfg, []string{"dnstm-b"}); err == nil || !strings.Contains(err.Error(), "dnstm-socks") || !slices.Equal(stopped, []string{"b"}) {
			t.Errorf("proxy crashes, %s: %v, stopped %v", name, err, stopped)
		}
	}
}
