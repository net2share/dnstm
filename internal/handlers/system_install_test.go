package handlers

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/testutil"
)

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

// vaydns-client is only for servers that are the way out of a reverse tunnel.
func TestBinariesFor(t *testing.T) {
	cfg := reverseConfig("multi")
	if !slices.Contains(binariesFor(cfg), binary.BinaryVayDNSClient) {
		t.Error("a way out does not get vaydns-client")
	}
	cfg.Exits = nil
	if slices.Contains(binariesFor(cfg), binary.BinaryVayDNSClient) {
		t.Error("another server gets vaydns-client")
	}
}

// A proxy that runs with the port of a config that is gone is restarted, unless
// tunnels that dnstm no longer knows still use it.
func TestEnsureSocksProxyFollowsConfig(t *testing.T) {
	for name, tt := range map[string]struct {
		listens bool   // on the port in the config
		running string // tunnel service that runs
		restart bool
		wantErr string
	}{
		"listens":                {listens: true},
		"another port":           {restart: true},
		"its tunnel runs":        {running: "dnstm-known", restart: true},
		"an unknown tunnel runs": {running: "dnstm-lost", wantErr: "not in the config now: dnstm-lost. "},
	} {
		t.Run(name, func(t *testing.T) {
			calls := testutil.FakeServer(t, []string{proxy.ServiceName, tt.running}, nil)
			defer func(d func(string) bool) { portInUse = d }(portInUse)
			portInUse = func(address string) bool { return tt.listens && address == "127.0.0.1:1080" }
			prevDelay := healthCheckDelay
			defer func() { healthCheckDelay = prevDelay }()
			healthCheckDelay = 0
			for _, unit := range []string{"dnstm-known", "dnstm-lost"} {
				if err := os.WriteFile(service.GetServicePath(unit), nil, 0644); err != nil {
					t.Fatal(err)
				}
			}
			if err := proxy.CreateService(); err != nil {
				t.Fatal(err)
			}
			cfg := proxyConfig("socks")
			cfg.Proxy.Port = 1081 // it listens at its backend's address
			cfg.Tunnels[0].Tag = "known"
			out := &installOutput{}
			err := ensureSocksProxy(&actions.Context{Output: out}, cfg, false)
			if (err != nil) != (tt.wantErr != "") || err != nil && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("got %v, want %q", err, tt.wantErr)
			}
			if got := slices.Contains(calls(), "restart "+proxy.ServiceName); got != tt.restart {
				t.Errorf("restarted: %v, calls %q", got, calls())
			}
			if said := len(out.lines) == 1 && strings.Contains(out.lines[0], "running on "+cfg.GetBackendByTag("socks").Address+" "); said != (tt.wantErr == "") {
				t.Errorf("said %q", out.lines)
			}
		})
	}
}

func TestReportInstalled(t *testing.T) {
	defer func(old func(int, string) string) { portHolders = old }(portHolders)
	single := &config.Config{Route: config.RouteConfig{Mode: "single", Active: "a"}}
	for name, tt := range map[string]struct {
		holders  string
		proxyErr error
		active   bool
		want     []string
	}{
		"all fine":             {want: []string{"ok: Installation complete!"}},
		"no proxy":             {proxyErr: errors.New("x"), want: []string{"warning: Installation complete, but the SOCKS proxy"}},
		"port 53 in use":       {holders: "*:53 (named)", want: []string{"warning: Tunnels cannot take queries: port 53 is in use by *:53 (named); stop it", "ok: Installation complete!"}},
		"a tunnel holds it":    {holders: "*:53 (vaydns-server)", active: true, want: []string{"ok: Installation complete!"}},
		"port 53 and no proxy": {holders: "*:53", proxyErr: errors.New("x"), want: []string{"warning: Tunnels cannot", "warning: Installation complete, but"}},
	} {
		t.Run(name, func(t *testing.T) {
			fakeSystem(t, &fakeSnapshot{}, map[string]bool{"dnstm-a": tt.active}, nil)
			portHolders = func(int, string) string { return tt.holders }
			out := &installOutput{}
			reportInstalled(&actions.Context{Output: out}, single, tt.proxyErr)
			if !slices.EqualFunc(out.lines, tt.want, strings.HasPrefix) {
				t.Errorf("said %q, want %q", out.lines, tt.want)
			}
		})
	}
}

type installOutput struct {
	actions.OutputWriter
	lines []string
}

func (o *installOutput) Status(msg string)  { o.lines = append(o.lines, "status: "+msg) }
func (o *installOutput) Success(msg string) { o.lines = append(o.lines, "ok: "+msg) }
func (o *installOutput) Warning(msg string) { o.lines = append(o.lines, "warning: "+msg) }
