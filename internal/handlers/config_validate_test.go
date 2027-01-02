package handlers

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/transport"
	"github.com/net2share/dnstm/internal/updater"
)

// Each tunnel with a domain that its client cannot use is named, and no other one.
func TestWarnLongDomains(t *testing.T) {
	long := strings.Repeat("a", 40) + ".com"
	dnstt, slip := dnsttTunnel("dnstt", ""), config.TunnelConfig{Tag: "slip", Transport: config.TransportSlipstream, Domain: long}
	dnstt.Domain = long
	out := &recorder{}
	warnLongDomains(&actions.Context{Output: out}, &config.Config{Tunnels: []config.TunnelConfig{dnstt, slip}})
	if len(out.calls) != 1 || !strings.HasPrefix(out.calls[0], "warning: Tunnel 'slip': the domain "+long+" is too long for slipstream-client") {
		t.Errorf("got %q", out.calls)
	}
}

// Each tunnel with a setting that goes away is named, and no other one.
func TestWarnDeprecated(t *testing.T) {
	one, two, plain := vaydnsTunnel("one"), vaydnsTunnel("two"), vaydnsTunnel("plain")
	one.VayDNS = &config.VayDNSConfig{DnsttCompat: true}
	two.VayDNS = &config.VayDNSConfig{ClientIDSize: 4}
	out := &recorder{}
	warnDeprecated(&actions.Context{Output: out}, &config.Config{Tunnels: []config.TunnelConfig{one, two, plain, dnsttTunnel("dnstt", "")}})
	want := []string{"warning: Tunnel 'one': The dnstt-compatible format", "warning: Tunnel 'two': The client ID size"}
	if !slices.EqualFunc(out.calls, want, strings.HasPrefix) {
		t.Errorf("got %q", out.calls)
	}
}

// An update names the tunnels with a small window, but only one that brings a
// new vaydns-server.
func TestWarnAfterUpdate(t *testing.T) {
	useTempTunnelsDir(t)
	old := config.ConfigDir
	t.Cleanup(func() { config.ConfigDir = old })
	config.ConfigDir = t.TempDir()
	small, plain := vaydnsTunnel("small"), vaydnsTunnel("plain")
	small.VayDNS = &config.VayDNSConfig{KCPWindowSize: 64}
	cfg := config.Default()
	cfg.EnsureBuiltinBackends()
	cfg.Tunnels = []config.TunnelConfig{plain, small}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.GetConfigPath(), data, 0600); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[binary.BinaryType][]string{
		binary.BinaryVayDNSServer: {"warning: Tunnel 'small': The KCP window of 64 packets"},
		binary.BinaryVayDNSClient: nil,
	} {
		out := &recorder{}
		warnAfterUpdate(&actions.Context{Output: out}, []updater.BinaryUpdate{{Binary: "ssserver"}, {Binary: name}})
		if !slices.EqualFunc(out.calls, want, strings.HasPrefix) {
			t.Errorf("update of %s: got %q", name, out.calls)
		}
	}
}

// config validate names the settings of the queue that go away, but not those
// that another transport only has left in its file, where they have no effect.
func TestConfigValidateQueueSettings(t *testing.T) {
	old := config.ConfigDir
	t.Cleanup(func() { config.ConfigDir = old })
	config.ConfigDir = t.TempDir()
	for _, tt := range []struct {
		transport config.TransportType
		settings  string
		want      string
	}{
		{config.TransportVayDNS, `{"kcp_window_size": 64}`, "The KCP window"},
		{config.TransportVayDNS, `{"dnstt_compat": true, "kcp_window_size": 64}`, "The KCP window"},
		{config.TransportVayDNS, `{"kcp_window_size": 128}`, "The settings of the packet queue are deprecated"},
		{config.TransportVayDNS, `{"queue_size": 512}`, ""},
		{config.TransportDNSTT, `{"kcp_window_size": 64}`, ""},
		{config.TransportSlipstream, `{"queue_size": 64}`, ""},
	} {
		if transport.Available(tt.transport) != nil {
			continue // on this platform
		}
		path := filepath.Join(t.TempDir(), "config.json")
		tunnel := fmt.Sprintf(`{"tunnels": [{"tag": "one", "transport": %q, "backend": "socks", "domain": "t.example.com", "port": 5310, "vaydns": %s}]}`, tt.transport, tt.settings)
		if err := os.WriteFile(path, []byte(tunnel), 0600); err != nil {
			t.Fatal(err)
		}
		out := &recorder{}
		if err := HandleConfigValidate(&actions.Context{Output: out, Args: []string{path}}); err != nil {
			t.Fatal(err)
		}
		named := slices.DeleteFunc(out.calls, func(c string) bool { return !strings.Contains(c, "config export") })
		if len(named) > 1 || (len(named) == 1) != (tt.want != "") || len(named) == 1 && !strings.HasPrefix(named[0], "warning: Tunnel 'one': "+tt.want) {
			t.Errorf("%s %s: want %q, got %q", tt.transport, tt.settings, tt.want, named)
		}
	}
}

// A new tunnel and a loaded config with such settings are named too, once.
func TestQueueSettingsNamed(t *testing.T) {
	sharingServer(t, "multi", "first")
	ctx, out := reverseCommand("new")
	ctx.Values["domain"], ctx.Values["transport"], ctx.Values["backend"], ctx.Values["kcp-window-size"] = "n.example.net", "vaydns", "web", 128
	ctx.Given = map[string]bool{"kcp-window-size": true}
	if err := HandleTunnelAdd(ctx); err != nil {
		t.Fatal(err)
	}
	load, loaded := reverseCommand("")
	load.Args = []string{config.GetConfigPath()}
	if err := HandleConfigLoad(load); err != nil {
		t.Fatal(err)
	}
	for name, calls := range map[string][]string{"tunnel add": out.calls, "config load": loaded.calls} {
		if n := strings.Count(strings.Join(calls, "\n"), "settings of the packet queue are deprecated"); n != 1 {
			t.Errorf("%s: %d times in %q", name, n, calls)
		}
	}
}
