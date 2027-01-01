package router

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/testutil"
)

// A start brings back units that are missing, and leaves the others alone.
func TestRestoreUnit(t *testing.T) {
	vay := func(tag, backend string, port int) config.TunnelConfig {
		return config.TunnelConfig{Tag: tag, Transport: config.TransportVayDNS, Backend: backend, Domain: tag + ".example.com", Port: port, VayDNS: &config.VayDNSConfig{PrivateKey: "/keys/" + tag}}
	}
	cfg := &config.Config{
		Route: config.RouteConfig{Mode: "multi"},
		Backends: []config.BackendConfig{
			{Tag: "ssh", Type: config.BackendSSH, Address: "127.0.0.1:22"},
			{Tag: "own", Type: config.BackendReverse, Address: "127.0.0.1:5400", Reverse: &config.ReverseConfig{Secret: strings.Repeat("ab", 32), Proxy: "127.0.0.1:1090"}},
		},
		Tunnels: []config.TunnelConfig{vay("plain", "ssh", 5310), vay("way-out", "own", 5311), {Tag: "nokey", Transport: config.TransportDNSTT, Backend: "ssh", Domain: "n.example.com", Port: 5312, DNSTT: &config.DNSTTConfig{}}},
	}
	const reverse = "dnstm-reverse@way-out"
	for name, tt := range map[string]struct {
		tag     string
		present []string // units of their own content
		link    string   // a unit that is a link to nowhere
		loaded  string   // the file that systemd names
		single  bool     // on a server without an address of its own
		want    []string // units that are written
		fails   string
	}{
		"missing":                {tag: "plain", want: []string{"dnstm-plain"}},
		"there":                  {tag: "plain", present: []string{"dnstm-plain"}},
		"a link of the admin":    {tag: "plain", link: "dnstm-plain"},
		"deleted, still loaded":  {tag: "plain", loaded: "own path", want: []string{"dnstm-plain"}},
		"masked until a restart": {tag: "plain", loaded: "/run/systemd/system/dnstm-plain.service"},
		"kept elsewhere":         {tag: "plain", loaded: "/usr/local/lib/systemd/system/dnstm-plain.service"},
		"no address yet":         {tag: "plain", single: true, fails: "no address that is public"},
		"reverse, no address":    {tag: "way-out", single: true, fails: "no address that is public"},
		"both of a reverse one":  {tag: "way-out", want: []string{"dnstm-way-out", reverse}},
		"only its other service": {tag: "way-out", present: []string{"dnstm-way-out"}, want: []string{reverse}},
		"cannot be built":        {tag: "nokey", fails: "its service is missing, and cannot be created"},
	} {
		t.Run(name, func(t *testing.T) {
			calls := testutil.FakeServer(t, nil, nil)
			server := filepath.Join(t.TempDir(), "vaydns-server")
			if err := os.WriteFile(server, []byte("#!/bin/sh\n"), 0755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("DNSTM_VAYDNS_SERVER_PATH", server)
			t.Setenv("DNSTM_DNSTT_SERVER_PATH", server)
			for _, unit := range tt.present {
				if err := os.WriteFile(service.GetServicePath(unit), []byte("# own\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if tt.link != "" {
				if err := os.Symlink("/nowhere/x.service", service.GetServicePath(tt.link)); err != nil {
					t.Fatal(err)
				}
			}

			if tt.loaded == "own path" {
				tt.loaded = service.GetServicePath("dnstm-plain")
			}
			t.Setenv("DNSTM_TEST_FRAGMENT", tt.loaded)
			cfg := *cfg
			if tt.single {
				defer func(old func() bool) { onlyOtherAddress = old }(onlyOtherAddress)
				onlyOtherAddress = func() bool { return true }
				cfg.Route = config.RouteConfig{Mode: "single", Active: tt.tag}
			}

			err := RestoreUnit(&cfg, tt.tag)
			if tt.fails == "" && err != nil || tt.fails != "" && (err == nil || !strings.Contains(err.Error(), tt.fails)) {
				t.Fatalf("error %v, want %q", err, tt.fails)
			}
			for _, unit := range []string{"dnstm-plain", "dnstm-way-out", reverse, "dnstm-nokey"} {
				data, _ := os.ReadFile(service.GetServicePath(unit))
				written := strings.Contains(string(data), "ExecStart=")
				want := false
				for _, w := range tt.want {
					want = want || w == unit
				}
				if written != want {
					t.Errorf("%s: written %v, want %v", unit, written, want)
				}
			}
			for _, unit := range tt.present {
				if data, _ := os.ReadFile(service.GetServicePath(unit)); string(data) != "# own\n" {
					t.Errorf("%s was changed: %s", unit, data)
				}
			}
			if tt.link != "" {
				if target, _ := os.Readlink(service.GetServicePath(tt.link)); target != "/nowhere/x.service" {
					t.Errorf("the link is now %q", target)
				}
			}
			if c := calls(); len(tt.want) == 0 && len(c) > 0 {
				t.Errorf("systemd was asked: %q", c)
			}
		})
	}
}

// A tunnel whose unit file was deleted is stopped too, and not disabled.
func TestStopWithoutUnit(t *testing.T) {
	for name, tt := range map[string]struct {
		active, want []string
	}{
		"runs":     {[]string{"dnstm-plain"}, []string{"stop dnstm-plain"}},
		"does not": {nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			calls := testutil.FakeServer(t, tt.active, nil)
			if err := NewTunnel(&config.TunnelConfig{Tag: "plain"}).Stop(); err != nil {
				t.Error(err)
			}
			if got := calls(); !slices.Equal(got, tt.want) {
				t.Errorf("systemd was asked %q, want %q", got, tt.want)
			}
		})
	}
}
