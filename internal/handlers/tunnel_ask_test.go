package handlers

import (
	"cmp"
	"reflect"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/transport"
	"github.com/net2share/dnstm/internal/ui/uitest"
)

var (
	accept = uitest.Accept
	cancel = uitest.Cancel
	choose = uitest.Choose
	enter  = uitest.Type
)

func menuConfig() *config.Config {
	return &config.Config{
		Route: config.RouteConfig{Mode: "multi"},
		Backends: []config.BackendConfig{
			{Tag: "socks", Type: config.BackendSOCKS, Address: "127.0.0.1:1080"},
			{Tag: "ss", Type: config.BackendShadowsocks, Shadowsocks: &config.ShadowsocksConfig{Method: "aes-256-gcm", Password: "secret"}},
		},
		Tunnels: []config.TunnelConfig{{Tag: "old", Transport: config.TransportSlipstream, Backend: "socks", Domain: "old.example.net", Port: 5310}},
	}
}

// menuTunnels are tunnels as the menu asks for them, and the flags that make
// the same one on the command line.
var menuTunnels = map[string]struct {
	steps []uitest.Step
	flags map[string]any
}{
	"slipstream": {
		[]uitest.Step{choose("Transport Type", "Slipstream"), choose("Backend", "ss"), enter("Tunnel Tag", "New"), enter("Domain", "n.example.com")},
		map[string]any{"transport": "slipstream", "backend": "ss"},
	},
	"dnstt": {
		[]uitest.Step{choose("Transport Type", "DNSTT"), choose("Backend", "socks"), enter("Tunnel Tag", "new"), enter("Domain", "n.example.com"), accept("MTU")},
		map[string]any{"transport": "dnstt", "backend": "socks"},
	},
	"dnstt with an MTU": {
		[]uitest.Step{choose("Transport Type", "DNSTT"), choose("Backend", "socks"), enter("Tunnel Tag", "new"), enter("Domain", "n.example.com"), enter("MTU", "512")},
		map[string]any{"transport": "dnstt", "backend": "socks", "mtu": 512},
	},
	"vaydns": {
		[]uitest.Step{choose("Transport Type", "VayDNS"), choose("Backend", "socks"), enter("Tunnel Tag", "new"), enter("Domain", "n.example.com").Shows("at most 14 characters"), accept("MTU"),
			accept("Idle Timeout"), accept("Keepalive Interval"), accept("Queue Size"),
			accept("DNS Record Type"), accept("Advanced options?")},
		map[string]any{"transport": "vaydns", "backend": "socks"},
	},
	"vaydns with every option": {
		[]uitest.Step{choose("Transport Type", "VayDNS"), choose("Backend", "socks"), enter("Tunnel Tag", "new"), enter("Domain", "n.example.com"), enter("MTU", "600"),
			enter("Idle Timeout", " 1m "), enter("Keepalive Interval", "20s "), enter("Queue Size", "256"),
			choose("DNS Record Type", "A"), enter("MTU", "800").Shows("at least 730"),
			choose("Advanced options?", "Yes"), enter("Fallback Address", " 127.0.0.1:8888 "), enter("KCP Window Size", "64"), choose("Queue Overflow", "Block"), choose("Log Level", "Debug")},
		map[string]any{"transport": "vaydns", "backend": "socks", "mtu": 800, "idle-timeout": "1m", "keepalive": "20s", "queue-size": 256,
			"record-type": "a", "fallback": "127.0.0.1:8888", "kcp-window-size": 64, "queue-overflow": "block", "log-level": "debug"},
	},
}

// withDefaults fills in what a tunnel uses for the settings it does not have:
// the menu saves VayDNS's defaults, the flags leave them out.
func withDefaults(t config.TunnelConfig) config.TunnelConfig {
	if t.VayDNS != nil {
		v := *t.VayDNS
		v.IdleTimeout, v.KeepAlive = v.ResolvedVayDNSIdleTimeout(), v.ResolvedVayDNSKeepAlive()
		v.QueueSize, v.RecordType = cmp.Or(v.QueueSize, config.DefaultVayDNSQueueSize), cmp.Or(v.RecordType, "txt")
		t.VayDNS = &v
	}
	return t
}

func TestMenuMakesTheSameTunnelAsFlags(t *testing.T) {
	for name, tt := range menuTunnels {
		t.Run(name, func(t *testing.T) {
			if err := transport.Available(config.TransportType(tt.flags["transport"].(string))); err != nil {
				t.Skip(err)
			}
			uitest.Answer(t, tt.steps...)
			menu, err := askTunnel(&actions.Context{Values: map[string]any{}}, menuConfig())
			if err != nil || menu == nil {
				t.Fatalf("menu: %v, %v", menu, err)
			}
			tt.flags["tag"], tt.flags["domain"] = "new", "n.example.com"
			flags, err := tunnelFromFlags(&actions.Context{Values: tt.flags}, menuConfig())
			if err != nil {
				t.Fatal(err)
			}
			if a, b := withDefaults(*menu), withDefaults(*flags); !reflect.DeepEqual(a, b) {
				t.Errorf("menu:  %+v %+v\nflags: %+v %+v", a, a.VayDNS, b, b.VayDNS)
			}
			if err := validateWithTunnel(menuConfig(), menu); err != nil {
				t.Error(err)
			}
		})
	}
}

// Esc at any question cancels the whole add.
func TestMenuCancelsTunnelAdd(t *testing.T) {
	titles := []string{"Transport Type", "Backend", "Tunnel Tag", "Domain", "MTU", "Idle Timeout",
		"Keepalive Interval", "Queue Size", "DNS Record Type", "MTU", "Advanced options?", "Fallback Address", "KCP Window Size", "Queue Overflow", "Log Level"}
	steps := menuTunnels["vaydns with every option"].steps
	if len(titles) != len(steps) {
		t.Fatalf("%d titles for %d questions", len(titles), len(steps))
	}
	for i, title := range titles {
		t.Run(title, func(t *testing.T) {
			uitest.Answer(t, append(steps[:i:i], cancel(title))...)
			// Without an Output, a tunnel that is added anyway panics before
			// it changes the system.
			if err := addTunnelInteractive(&actions.Context{Values: map[string]any{}}, menuConfig()); err != nil {
				t.Error(err)
			}
		})
	}
}

// A wrong answer is asked for again, with the reason. An empty one takes the
// default, if there is one.
func TestMenuAsksAgain(t *testing.T) {
	uitest.Answer(t, choose("Transport Type", "VayDNS"), choose("Backend", "socks"),
		enter("Tunnel Tag", "1new"), enter("Tunnel Tag", "OLD").Shows("must start with a lowercase letter").Has("1new"), enter("Tunnel Tag", "new").Shows("tunnel 'old' already exists"),
		enter("Domain", ""), enter("Domain", "no domain").Shows("domain is required"), enter("Domain", "OLD.example.net").Shows("⚠"), enter("Domain", " n.example.com. ").Shows("old.example.net").Has("OLD.example.net"),
		enter("MTU", "99"), enter("MTU", "abc").Shows("MTU must be a number between 512 and 1400"), enter("MTU", "").Shows("⚠"),
		enter("Idle Timeout", "soon"), enter("Idle Timeout", "10s").Shows("⚠"),
		enter("Keepalive Interval", "10s"), enter("Keepalive Interval", " 2s").Shows("keepalive must be less than idle timeout"),
		enter("Queue Size", "31"), enter("Queue Size", "32").Shows("between 32 and 65535"),
		choose("DNS Record Type", "TXT"), choose("Advanced options?", "Yes"),
		enter("Fallback Address", "nowhere"), enter("Fallback Address", "").Shows("⚠"),
		enter("KCP Window Size", "33"), enter("KCP Window Size", "").Shows("between 1 and 32"),
		accept("Queue Overflow"), accept("Log Level"))
	got, err := askTunnel(&actions.Context{Values: map[string]any{}}, menuConfig())
	if err != nil || got == nil || got.Tag != "new" || got.Domain != "n.example.com" || got.VayDNS.QueueSize != 32 || got.VayDNS.MTU != config.DefaultMTU {
		t.Errorf("got %+v, %v", got, err)
	}
}

// Every label of a list saves the value it names.
func TestMenuLabels(t *testing.T) {
	first := menuTunnels["vaydns with every option"].steps
	for _, tt := range []struct{ record, level, wantRecord, wantLevel string }{
		{"TXT", "Info", "txt", ""}, {"CNAME", "Debug", "cname", "debug"}, {"NS", "Warning", "ns", "warning"}, {"MX", "Error", "mx", "error"},
		{"SRV", "Info", "srv", ""}, {"AAAA", "Info", "aaaa", ""},
	} {
		t.Run(tt.record+" "+tt.level, func(t *testing.T) {
			uitest.Answer(t, append(first[:8:8], choose("DNS Record Type", tt.record), choose("Advanced options?", "Yes"),
				enter("Fallback Address", ""), enter("KCP Window Size", ""), choose("Queue Overflow", "Drop"), choose("Log Level", tt.level))...)
			got, err := askTunnel(&actions.Context{Values: map[string]any{}}, menuConfig())
			if err != nil || got == nil {
				t.Fatal(got, err)
			}
			if v := got.VayDNS; v.RecordType != tt.wantRecord || v.LogLevel != tt.wantLevel || v.QueueOverflow != "" {
				t.Errorf("got %+v", v)
			}
		})
	}
}

func TestMenuModeSwitch(t *testing.T) {
	const title = "Switch to multi mode?"
	for name, tt := range map[string]struct {
		steps   []uitest.Step
		yes, ok bool
	}{
		"enter": {[]uitest.Step{accept(title).Shows("'old'")}, true, true},
		"no":    {[]uitest.Step{choose(title, "No"), accept("info").Shows("Staying in single mode")}, false, true},
		"esc":   {[]uitest.Step{cancel(title)}, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			uitest.Answer(t, tt.steps...)
			yes, ok, err := confirmModeSwitch(menuConfig(), &config.TunnelConfig{Tag: "new", Domain: "n.example.com"})
			if yes != tt.yes || ok != tt.ok || err != nil {
				t.Errorf("got %v, %v, %v", yes, ok, err)
			}
		})
	}
}

// Esc at the mode switch cancels the add.
func TestMenuModeSwitchCancelsAdd(t *testing.T) {
	cfg := menuConfig()
	cfg.Route.Mode = "single"
	uitest.Answer(t, cancel("Switch to multi mode?"))
	tunnel := &config.TunnelConfig{Tag: "new", Transport: config.TransportVayDNS, Backend: "socks", Domain: "n.example.com", Port: 5400, VayDNS: &config.VayDNSConfig{}}
	if err := createTunnel(&actions.Context{IsInteractive: true}, tunnel, cfg); err != nil || len(cfg.Tunnels) != 1 {
		t.Errorf("got %v, %+v", err, cfg.Tunnels)
	}
}

// Few or no clients can use such a tunnel, so the command warns.
func TestAddWarnsOfLongDomain(t *testing.T) {
	for _, tt := range []struct {
		transport config.TransportType
		domain    string
		want      string
	}{
		{config.TransportDNSTT, strings.Repeat("a", 49) + "." + strings.Repeat("a", 47) + ".com", ""},
		{config.TransportDNSTT, strings.Repeat("a", 50) + "." + strings.Repeat("a", 47) + ".com", "too long for dnstt-client"},
		{config.TransportSlipstream, strings.Repeat("a", 29) + ".com", ""},
		{config.TransportSlipstream, strings.Repeat("a", 30) + ".com", "too long for slipstream-client"},
	} {
		cfg := menuConfig()
		cfg.Route.Mode = "single"
		uitest.Answer(t, cancel("Switch to multi mode?"))
		out := &warnings{}
		tunnel := &config.TunnelConfig{Tag: "new", Transport: tt.transport, Backend: "socks", Port: 5400, DNSTT: &config.DNSTTConfig{}, Domain: tt.domain}
		if err := createTunnel(&actions.Context{IsInteractive: true, Output: out}, tunnel, cfg); err != nil {
			t.Error(err)
		}
		if out.text == "" != (tt.want == "") || !strings.Contains(out.text, tt.want) {
			t.Errorf("%s with %d characters: warned %q", tt.transport, len(tt.domain), out.text)
		}
	}
}

type warnings struct {
	actions.OutputWriter
	text string
}

func (w *warnings) Warning(text string) { w.text += text }

// In multi mode, vaydns-server would not start with itself as the fallback.
func TestAddRefusesFallbackToItself(t *testing.T) {
	for _, mode := range []string{"multi", "single"} {
		cfg := menuConfig()
		cfg.Route.Mode = mode
		if mode == "single" {
			uitest.Answer(t, accept("Switch to multi mode?"))
		}
		tunnel := &config.TunnelConfig{Tag: "new", Transport: config.TransportVayDNS, Backend: "socks", Domain: "n.example.com", Port: 5400, VayDNS: &config.VayDNSConfig{Fallback: "127.0.0.1:5400"}}
		err := createTunnel(&actions.Context{IsInteractive: true}, tunnel, cfg)
		if err == nil || !strings.Contains(err.Error(), "vaydns.fallback") || cfg.Route.Mode != mode || len(cfg.Tunnels) != 1 {
			t.Errorf("%s: %v, %+v", mode, err, cfg)
		}
	}
}

func TestPortFlag(t *testing.T) {
	got, err := tunnelFromFlags(&actions.Context{Values: map[string]any{"transport": "vaydns", "backend": "socks", "domain": "n.example.com", "port": 5400}}, menuConfig())
	if err != nil || got.Port != 5400 {
		t.Errorf("got %+v, %v", got, err)
	}
}

// Shadowsocks works only with Slipstream, so the menu does not offer it for
// the others.
func TestMenuOffersOnlyBackendsThatFit(t *testing.T) {
	uitest.Answer(t, choose("Transport Type", "VayDNS"), choose("Backend", "").Offers("socks (SOCKS5)"), cancel("Tunnel Tag"))
	if _, err := askTunnel(&actions.Context{Values: map[string]any{}}, menuConfig()); err != nil {
		t.Error(err)
	}
}

// A domain that no client can use is refused where it can still be changed.
func TestMenuRefusesLongDomains(t *testing.T) {
	label := strings.Repeat("a", 60) + "."
	tooLong, long := strings.Repeat(label, 4)+"com", strings.Repeat(label, 2)+"com"
	uitest.Answer(t, choose("Transport Type", "VayDNS"), choose("Backend", "socks"), enter("Tunnel Tag", "new"),
		enter("Domain", tooLong), enter("Domain", long).Shows("too long for VayDNS").Has(tooLong),
		accept("MTU"), accept("Idle Timeout"), accept("Keepalive Interval"), accept("Queue Size"),
		choose("DNS Record Type", "CNAME"), choose("DNS Record Type", "TXT").Shows("too long for the record type cname"), cancel("Advanced options?"))
	if _, err := askTunnel(&actions.Context{Values: map[string]any{}}, menuConfig()); err != nil {
		t.Error(err)
	}
}

func TestMenuRefusesLongDNSTTDomains(t *testing.T) {
	if err := transport.Available(config.TransportDNSTT); err != nil {
		t.Skip(err)
	}
	label := strings.Repeat("a", 49) + "."
	longest := label + strings.Repeat("a", 47) + ".com" // 101 characters
	uitest.Answer(t, choose("Transport Type", "DNSTT"), choose("Backend", "socks"), enter("Tunnel Tag", "new"),
		enter("Domain", "a"+longest), enter("Domain", longest).Shows("too long for dnstt-client", "at most 101 characters"), accept("MTU"))
	got, err := askTunnel(&actions.Context{Values: map[string]any{}}, menuConfig())
	if err != nil || got == nil || got.Domain != longest {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestMenuRefusesLongSlipstreamDomains(t *testing.T) {
	if err := transport.Available(config.TransportSlipstream); err != nil {
		t.Skip(err)
	}
	longest := strings.Repeat("a", 29) + ".com"
	uitest.Answer(t, choose("Transport Type", "Slipstream"), choose("Backend", "socks"), enter("Tunnel Tag", "new"),
		enter("Domain", "a"+longest).Shows("at most 33 characters"), enter("Domain", longest).Shows("too long for slipstream-client"))
	got, err := askTunnel(&actions.Context{Values: map[string]any{}}, menuConfig())
	if err != nil || got == nil || got.Domain != longest {
		t.Errorf("got %+v, %v", got, err)
	}
}

// Two tunnels with one domain cannot run in multi mode, so it is not offered.
func TestMenuModeSwitchSharedDomain(t *testing.T) {
	const title = "Add 'new' without starting it?"
	single := func(active string) *config.Config {
		cfg := menuConfig()
		cfg.Route = config.RouteConfig{Mode: "single", Active: active}
		return cfg
	}
	shared := single("old")
	shared.Tunnels = append(shared.Tunnels, config.TunnelConfig{Tag: "twin", Domain: "OLD.example.net"})
	for name, tt := range map[string]struct {
		cfg    *config.Config
		domain string
		step   uitest.Step
		ok     bool
	}{
		"yes":            {single("old"), "Old.example.net", choose(title, "Yes").Shows("'new' and 'old' have the same domain"), true},
		"enter":          {single("old"), "Old.example.net", accept(title), false},
		"esc":            {single("old"), "Old.example.net", cancel(title), false},
		"none is active": {single(""), "Old.example.net", choose("Add 'new' and start it?", "Yes"), true},
		"already there":  {shared, "n.example.com", choose(title, "Yes").Shows("'old' and 'twin' have the same domain"), true},
	} {
		t.Run(name, func(t *testing.T) {
			uitest.Answer(t, tt.step)
			yes, ok, err := confirmModeSwitch(tt.cfg, &config.TunnelConfig{Tag: "new", Domain: tt.domain})
			if yes || ok != tt.ok || err != nil {
				t.Errorf("got %v, %v, %v", yes, ok, err)
			}
		})
	}
}

// Every domain that the default client ID size allows is accepted.
func TestMenuDomainLimits(t *testing.T) {
	name := func(n int) string { return strings.Repeat(strings.Repeat("a", 49)+".", 5)[:n-4] + "a.co" }
	uitest.Answer(t, choose("Transport Type", "VayDNS"), choose("Backend", "socks"), enter("Tunnel Tag", "new"), enter("Domain", name(207)), enter("Domain", name(206)).Shows("too long for VayDNS"),
		accept("MTU"), accept("Idle Timeout"), accept("Keepalive Interval"), accept("Queue Size"), accept("DNS Record Type"), cancel("Advanced options?"))
	if _, err := askTunnel(&actions.Context{Values: map[string]any{}}, menuConfig()); err != nil {
		t.Error(err)
	}
}

// The cursor is on the backend that the question recommends, wherever it stands.
func TestMenuRecommendsSocks(t *testing.T) {
	ssh := config.BackendConfig{Tag: "ssh", Type: config.BackendSSH, Address: "127.0.0.1:22"}
	with, without := menuConfig(), menuConfig()
	with.Backends = append([]config.BackendConfig{ssh}, with.Backends...)
	without.Backends = []config.BackendConfig{ssh}
	for want, cfg := range map[string]*config.Config{config.BuiltinSocksTag: with, "ssh": without} {
		uitest.Answer(t, choose("Transport Type", "VayDNS"), accept("Backend").Has(want), cancel("Tunnel Tag"))
		if _, err := askTunnel(&actions.Context{Values: map[string]any{}}, cfg); err != nil {
			t.Error(err)
		}
	}
}

// The first questions help somebody who has never set up a tunnel.
func TestMenuExplainsFirstQuestions(t *testing.T) {
	uitest.Answer(t, choose("Transport Type", "VayDNS").Shows("If unsure, choose VayDNS"), choose("Backend", "socks").Shows("If unsure, choose socks"),
		enter("Tunnel Tag", "new").Shows("short name"), enter("Domain", "n.example.com").Shows("NS record"), cancel("MTU").Shows("default suits"))
	if _, err := askTunnel(&actions.Context{Values: map[string]any{}}, menuConfig()); err != nil {
		t.Error(err)
	}
}

// Only VayDNS works where only short names get through.
func TestAboutDomain(t *testing.T) {
	for transport, want := range map[config.TransportType]bool{config.TransportVayDNS: true, config.TransportDNSTT: false, config.TransportSlipstream: false} {
		if got := strings.Contains(aboutDomain(transport), "short names"); got != want {
			t.Errorf("%s: %q", transport, aboutDomain(transport))
		}
	}
}
