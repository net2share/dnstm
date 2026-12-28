package handlers

import (
	"slices"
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
		Backends: []config.BackendConfig{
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
	if err := checkTunnels(cfg, []string{"dnstm-b"}); err == nil || !slices.Equal(stopped, []string{"b"}) {
		t.Errorf("proxy down: %v, stopped %v", err, stopped)
	}
}
