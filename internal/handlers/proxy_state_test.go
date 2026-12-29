package handlers

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
)

func proxyConfig(backends ...string) *config.Config {
	cfg := &config.Config{Backends: []config.BackendConfig{
		{Tag: config.BuiltinSocksTag, Type: config.BackendSOCKS, Address: "127.0.0.1:1080"},
		{Tag: "blocking", Type: config.BackendShadowsocks, Shadowsocks: &config.ShadowsocksConfig{BlockPrivate: true}},
		{Tag: "open", Type: config.BackendShadowsocks, Shadowsocks: &config.ShadowsocksConfig{}},
		{Tag: "own", Type: config.BackendSOCKS},
		{Tag: "ssh", Type: config.BackendSSH},
	}}
	for _, b := range backends {
		cfg.Tunnels = append(cfg.Tunnels, config.TunnelConfig{Tag: "on-" + b, Backend: b})
	}
	return cfg
}

func TestWithNeededProxy(t *testing.T) {
	for _, tt := range []struct {
		backends, run []string
		want          bool
	}{
		{[]string{"socks"}, []string{"dnstm-on-socks"}, true},
		{[]string{"blocking"}, []string{"dnstm-on-blocking"}, true},
		{[]string{"open", "own", "ssh"}, []string{"dnstm-on-open", "dnstm-on-own", "dnstm-on-ssh"}, false},
		{[]string{"socks", "ssh"}, []string{"dnstm-on-ssh"}, false}, // the tunnel that needs it does not run
		{[]string{"socks"}, []string{"dnstm-on-socks", "dnstm-socks"}, true},
	} {
		got := withNeededProxy(proxyConfig(tt.backends...), tt.run)
		n := 0
		for _, name := range got {
			if name == "dnstm-socks" {
				n++
			}
		}
		if (n == 1) != tt.want || n > 1 || !slices.Equal(got[:len(tt.run)], tt.run) {
			t.Errorf("tunnels on %v, to run %v: got %v", tt.backends, tt.run, got)
		}
	}
}

// fakeProxy says whether the proxy's unit exists and runs, and whether
// another program listens on its port. It counts the starts.
func fakeProxy(t *testing.T, installed, running, other bool, active ...string) *int {
	prevInstalled, prevStart, prevPort, prevActive := proxyInstalled, startProxy, portInUse, isServiceActive
	t.Cleanup(func() {
		proxyInstalled, startProxy, portInUse, isServiceActive = prevInstalled, prevStart, prevPort, prevActive
	})
	starts := 0
	proxyInstalled = func() bool { return installed }
	startProxy = func() error { starts++; return errors.New("start failed") }
	portInUse = func(address string) bool {
		if address != "127.0.0.1:1080" {
			t.Errorf("looked at %q", address)
		}
		return other
	}
	isServiceActive = func(name string) bool {
		return name == "dnstm-socks" && running || slices.Contains(active, name)
	}
	fakeStates(t, func(name string) service.State { return service.State{Active: isServiceActive(name)} })
	return &starts
}

func TestStartNeededProxy(t *testing.T) {
	for name, tt := range map[string]struct {
		backend                   string
		installed, running, other bool
		starts                    int
		check                     bool // whether the proxy is checked afterwards
	}{
		"stopped":               {"socks", true, false, false, 1, true},
		"runs already":          {"socks", true, true, true, 0, true}, // it listens itself
		"another program":       {"socks", true, false, true, 0, false},
		"not installed":         {"socks", false, false, false, 0, false},
		"stopped, not needed":   {"ssh", true, false, false, 0, false},
		"runs, not needed":      {"ssh", true, true, false, 0, false},
		"stopped, for blocking": {"blocking", true, false, false, 1, true},
	} {
		t.Run(name, func(t *testing.T) {
			starts := fakeProxy(t, tt.installed, tt.running, tt.other)
			tunnel := "dnstm-on-" + tt.backend
			ctx := &actions.Context{Output: NewTUIOutput()}
			names, err := startNeededProxy(ctx, proxyConfig(tt.backend), []string{tunnel})
			if *starts != tt.starts || (err != nil) != (tt.starts > 0) {
				t.Errorf("%d starts, error %v, want %d", *starts, err, tt.starts)
			}
			want := []string{tunnel}
			if tt.check {
				want = append(want, "dnstm-socks")
			}
			if !slices.Equal(names, want) {
				t.Errorf("to check: %v, want %v", names, want)
			}
		})
	}
}

// Starting or restarting a tunnel also starts what its traffic needs.
func TestStartRestAndCheck(t *testing.T) {
	prevRouter, prevDelay, prevEnabled := startDNSRouter, healthCheckDelay, isServiceEnabled
	t.Cleanup(func() { startDNSRouter, healthCheckDelay, isServiceEnabled = prevRouter, prevDelay, prevEnabled })
	healthCheckDelay = 0
	routerStarts := 0
	startDNSRouter = func() error { routerStarts++; return errors.New("router failed") }
	for name, tt := range map[string]struct {
		backend, mode        string
		proxyUp, routerUp    bool
		routerOff            bool // disabled in systemd
		newRoutes            bool
		wantProxy, wantRoute int
	}{
		"all up":                    {"socks", "multi", true, true, false, false, 0, 0},
		"new routes":                {"socks", "multi", true, true, false, true, 0, 1},
		"router down":               {"socks", "multi", true, false, false, false, 0, 1},
		"router off":                {"socks", "multi", true, false, true, false, 0, 0},
		"router off, new routes":    {"socks", "multi", true, false, true, true, 0, 1},
		"proxy down":                {"socks", "multi", false, true, false, false, 1, 0},
		"proxy down, not needed":    {"ssh", "multi", false, true, false, false, 0, 0},
		"single mode has no router": {"socks", "single", true, false, false, true, 0, 0},
		"single mode, proxy down":   {"socks", "single", false, false, false, false, 1, 0},
	} {
		t.Run(name, func(t *testing.T) {
			tunnel := "dnstm-on-" + tt.backend
			active := []string{tunnel}
			if tt.routerUp {
				active = append(active, "dnstm-dnsrouter")
			}
			starts := fakeProxy(t, true, tt.proxyUp, false, active...)
			routerStarts = 0
			isServiceEnabled = func(name string) bool { return name == "dnstm-dnsrouter" && !tt.routerOff }
			cfg := proxyConfig(tt.backend)
			cfg.Route.Mode = tt.mode
			err := startRestAndCheck(&actions.Context{Output: NewTUIOutput()}, cfg, router.NewTunnel(&cfg.Tunnels[0]), tt.newRoutes)
			if *starts != tt.wantProxy || routerStarts != tt.wantRoute || (err != nil) != (tt.wantProxy+tt.wantRoute > 0) {
				t.Errorf("proxy started %d times, router %d, error %v", *starts, routerStarts, err)
			}
			if err != nil && (tt.wantProxy > 0) != strings.Contains(err.Error(), "dnstm-socks") {
				t.Errorf("the proxy was not checked: %v", err)
			}
		})
	}
}

// After a change of the mode or the active tunnel, the proxy that it needs runs.
func TestChangeRoute(t *testing.T) {
	failed := errors.New("no such tunnel")
	for name, tt := range map[string]struct {
		backend, wantErr string
		change           error
		running, other   bool
		starts           int
	}{
		"runs":            {backend: "socks", running: true},
		"down":            {backend: "socks", starts: 1, wantErr: "switched, but the SOCKS proxy is not running: start failed"},
		"not needed":      {backend: "ssh"},
		"another program": {backend: "socks", other: true},
		"change failed":   {backend: "socks", change: failed, wantErr: "failed: no such tunnel (previous state restored)"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := proxyConfig(tt.backend)
			cfg.Route.Mode, cfg.Route.Active = "single", "on-"+tt.backend
			fakeSystem(t, &fakeSnapshot{}, nil, cfg)
			starts := fakeProxy(t, true, tt.running, tt.other)
			ctx := &actions.Context{Output: NewTUIOutput()}
			change := func() error {
				return changeRoute(ctx, cfg, "failed", "switched", func() error { return tt.change }, func() []string { return nil })
			}
			err := change()
			if *starts != tt.starts || (err == nil) != (tt.wantErr == "") || err != nil && err.Error() != tt.wantErr {
				t.Errorf("%d starts, error %v, want %q", *starts, err, tt.wantErr)
			}
			// One that is active now, but keeps crashing.
			if name == "runs" {
				run := 0
				fakeStates(t, func(string) service.State {
					run++
					return service.State{Active: true, Restarted: true, Failing: true, Run: strconv.Itoa(run)}
				})
				if err := change(); err == nil || !strings.Contains(err.Error(), "switched, but") {
					t.Errorf("a crashing proxy: %v", err)
				}
			}
		})
	}
}

type infoLines struct {
	actions.OutputWriter
	lines []string
}

func (o *infoLines) Info(msg string) { o.lines = append(o.lines, msg) }

// Another program on the port is mentioned, unless a block_private tunnel
// should run too: that one is stopped, with an error.
func TestOtherProxyMentioned(t *testing.T) {
	for _, tt := range []struct {
		names []string
		want  int
	}{
		{[]string{"dnstm-on-socks"}, 1},
		{[]string{"dnstm-on-socks", "dnstm-on-blocking", "dnstm-socks"}, 0},
	} {
		fakeProxy(t, true, false, true)
		out := &infoLines{}
		names, err := startNeededProxy(&actions.Context{Output: out}, proxyConfig("socks", "blocking"), tt.names)
		if err != nil || !slices.Equal(names, tt.names) || len(out.lines) != tt.want {
			t.Errorf("%v: %v, %v, said %q", tt.names, names, err, out.lines)
		}
	}
}

func TestProxyDown(t *testing.T) {
	for name, tt := range map[string]struct {
		backends, active          []string
		installed, running, other bool
		want                      bool
	}{
		"runs":                       {[]string{"socks"}, []string{"dnstm-on-socks"}, true, true, true, false},
		"runs, not listening yet":    {[]string{"socks"}, []string{"dnstm-on-socks"}, true, true, false, false},
		"down":                       {[]string{"ssh", "socks"}, []string{"dnstm-on-ssh", "dnstm-on-socks"}, true, false, false, true},
		"down, for block_private":    {[]string{"blocking"}, []string{"dnstm-on-blocking"}, true, false, false, true},
		"down, but no tunnel runs":   {[]string{"socks"}, nil, true, false, false, false},
		"down, but nothing needs it": {[]string{"ssh", "own"}, []string{"dnstm-on-ssh", "dnstm-on-own"}, true, false, false, false},
		"another program":            {[]string{"socks"}, []string{"dnstm-on-socks"}, true, false, true, false},
		"not installed":              {[]string{"socks"}, []string{"dnstm-on-socks"}, false, false, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			fakeProxy(t, tt.installed, tt.running, tt.other, tt.active...)
			if got := ProxyDown(proxyConfig(tt.backends...)); got != tt.want {
				t.Errorf("got %v", got)
			}
		})
	}
}

func TestProxyState(t *testing.T) {
	for want, tt := range map[string]struct{ installed, running, other bool }{
		"● Running":                           {true, true, true},
		"● Another program (not dnstm-socks)": {true, false, true},
		"○ Stopped":                           {true, false, false},
	} {
		fakeProxy(t, tt.installed, tt.running, tt.other)
		if got := proxyState(proxyConfig("socks")); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
