package handlers

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/reverse"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
)

var hexKey = strings.Repeat("0a", 32)

// reverseConfig has a reverse tunnel on each side: way-out, whose backend has
// another tag, and home. plain is an ordinary tunnel.
func reverseConfig(mode string) *config.Config {
	cfg := &config.Config{
		Route: config.RouteConfig{Mode: mode, Active: "way-out"},
		Backends: []config.BackendConfig{
			{Tag: "web", Type: config.BackendCustom, Address: "127.0.0.1:2001"},
			{Tag: "own", Type: config.BackendReverse, Address: "127.0.0.1:2002", Reverse: &config.ReverseConfig{Secret: hexKey, Proxy: "127.0.0.1:2003", User: "me", Password: "pw1"}},
		},
		Tunnels: []config.TunnelConfig{vaydnsTunnel("plain"), vaydnsTunnel("way-out")},
		Exits:   []config.ExitConfig{{Tag: "home", Domain: "h.example.com", PubKey: hexKey, Secret: hexKey}},
	}
	cfg.Tunnels[0].Backend, cfg.Tunnels[0].Port = "web", 5310
	cfg.Tunnels[1].Backend, cfg.Tunnels[1].Port = "own", 5311
	return cfg
}

// Whatever runs the tunnel is checked together with its other service. Exits
// are not the router's.
func TestServicesToRunReverse(t *testing.T) {
	for mode, want := range map[string][]string{
		"multi":  {"dnstm-plain", "dnstm-reverse@way-out", "dnstm-way-out", "dnstm-dnsrouter"},
		"single": {"dnstm-reverse@way-out", "dnstm-way-out"},
	} {
		cfg := reverseConfig(mode)
		if got := servicesToRun(cfg); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", mode, got, want)
		}
		if got := withReverse(cfg, want); !slices.Equal(got, want) {
			t.Errorf("%s: twice: %v", mode, got)
		}
	}
	if got := withReverse(reverseConfig("multi"), []string{"dnstm-plain"}); len(got) != 1 {
		t.Errorf("an ordinary tunnel: %v", got)
	}
}

func TestWithoutReverseTunnel(t *testing.T) {
	cfg := reverseConfig("single")
	got := withoutTunnel(cfg, "way-out")
	if got.GetBackendByTag("own") != nil || got.GetBackendByTag("web") == nil || len(got.Exits) != 1 || got.Validate() != nil {
		t.Errorf("%+v", got)
	}
	if len(cfg.Backends) != 2 {
		t.Error("withoutTunnel modified cfg")
	}
	if got := withoutTunnel(cfg, "plain"); len(got.Backends) != 2 {
		t.Error("the backend of an ordinary tunnel went with it")
	}
}

func TestNewReverse(t *testing.T) {
	cfg := reverseConfig("multi")
	ctx := &actions.Context{Values: map[string]any{"domain": "new.example.com", "record-type": "cname"}}
	tunnel, backend, err := newReverse(ctx, cfg, "new")
	if err != nil {
		t.Fatal(err)
	}
	if tunnel.Tag != "new" || tunnel.Backend != "new" || backend.Tag != "new" || tunnel.VayDNS.MTU != config.DefaultMTU || tunnel.VayDNS.RecordType != "cname" ||
		tunnel.VayDNS.DnsttCompat || tunnel.VayDNS.ClientIDSize != 0 {
		t.Errorf("%+v, %+v", tunnel, backend)
	}
	tunnel.Port = 5312
	if err := validateWithTunnel(cfg, tunnel, *backend); err != nil {
		t.Error(err)
	}
	if len(cfg.Tunnels) != 2 || len(cfg.Backends) != 2 {
		t.Error("validateWithTunnel modified cfg")
	}
	if err := validateWithTunnel(cfg, tunnel); err == nil {
		t.Error("a tunnel without its backend is valid")
	}
	if backend.Reverse.User == "" || backend.Reverse.Password == "" {
		t.Error("the proxy has no login")
	}
	_, other, err := newReverse(ctx, cfg, "new")
	if err != nil || other.Reverse.Secret == backend.Reverse.Secret || other.Reverse.Password == backend.Reverse.Password || other.Address == backend.Address {
		t.Errorf("not random: %+v, %v", other, err)
	}
	ctx.Values["proxy-port"] = 2003
	if _, _, err := newReverse(ctx, cfg, "new"); err == nil || !strings.Contains(err.Error(), "port 2003 is already in use") {
		t.Errorf("the port of another proxy: %v", err)
	}
	port := cfg.FreeProxyPort()
	ctx.Values["proxy-port"], ctx.Values["mtu"] = port, 900
	if tunnel, backend, err = newReverse(ctx, cfg, "new"); err != nil || backend.Reverse.Proxy != fmt.Sprintf("127.0.0.1:%d", port) || tunnel.VayDNS.MTU != 900 {
		t.Errorf("%+v, %+v, %v", tunnel, backend, err)
	}
}

func TestDNSRecords(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"r.example.com", "192.0.2.1"}:   "ns.example.com.  A  192.0.2.1, r.example.com.  NS  ns.example.com.",
		{"a.r.example.com", "192.0.2.1"}: "ns.r.example.com.  A  192.0.2.1, a.r.example.com.  NS  ns.r.example.com.",
		{"example.com", "192.0.2.1"}:     "ns.example.com.  A  192.0.2.1, example.com.  NS  ns.example.com.",
		{"example.co.uk", "192.0.2.1"}:   "ns.example.co.uk.  A  192.0.2.1, example.co.uk.  NS  ns.example.co.uk.",
		{"R.Example.CO.UK", "192.0.2.1"}: "ns.Example.CO.UK.  A  192.0.2.1, R.Example.CO.UK.  NS  ns.Example.CO.UK.",
		{"ns.example.com", "192.0.2.1"}:  "ns1.example.com.  A  192.0.2.1, ns.example.com.  NS  ns1.example.com.",
		{"r.example.com", "10.0.0.1"}:    "ns.example.com.  A  PUBLIC_IP_OF_THIS_SERVER, r.example.com.  NS  ns.example.com.",
		{"r.example.com", "100.64.0.1"}:  "ns.example.com.  A  PUBLIC_IP_OF_THIS_SERVER, r.example.com.  NS  ns.example.com.",
		{"r.example.com", "2001:db8::1"}: "ns.example.com.  AAAA  2001:db8::1, r.example.com.  NS  ns.example.com.",
		{"r.example.com", ""}:            "ns.example.com.  A  PUBLIC_IP_OF_THIS_SERVER, r.example.com.  NS  ns.example.com.",
	} {
		if got := strings.Join(dnsRecords(in[0], in[1]), ", "); got != want {
			t.Errorf("%v: %s, want %s", in, got, want)
		}
	}
}

// fakeReverse replaces what the services say about themselves.
func fakeReverse(t *testing.T, units map[string]service.State, states map[string]*reversesvc.State) {
	fakeStates(t, func(name string) service.State { return units[name] })
	old := readReverseState
	t.Cleanup(func() { readReverseState = old })
	readReverseState = func(tag string) (*reversesvc.State, error) {
		if s := states[tag]; s != nil {
			return s, nil
		}
		return nil, errors.New("no file")
	}
}

func TestReverseStatus(t *testing.T) {
	up, failing, down := service.State{Active: true}, service.State{Active: true, Failing: true}, service.State{}
	works := &reversesvc.State{}
	broken := &reversesvc.State{Problem: "no answer"}
	first := &reversesvc.State{Problem: "no answer", First: true}
	connected := &reversesvc.State{Servers: []reverse.Server{{Number: 1, Main: true}}}
	for name, tt := range map[string]struct {
		tag           string
		tunnel, other service.State
		state         *reversesvc.State
		want, symbol  string
	}{
		"inside, connected":             {"way-out", up, up, connected, "Connected", actions.SymbolRunning},
		"inside, nobody there":          {"way-out", up, up, &reversesvc.State{}, "Not connected", actions.SymbolError},
		"inside, no word yet":           {"way-out", up, up, nil, "Starting", actions.SymbolStopped},
		"inside, stopped, old file":     {"way-out", down, down, connected, "Stopped", actions.SymbolStopped},
		"inside, tunnel only":           {"way-out", up, down, connected, "Failing", actions.SymbolError},
		"inside, reverse service only":  {"way-out", down, up, connected, "Failing", actions.SymbolError},
		"inside, tunnel failing":        {"way-out", failing, up, connected, "Failing", actions.SymbolError},
		"outside, works":                {"home", down, up, works, "Connected", actions.SymbolRunning},
		"outside, does not work":        {"home", down, up, broken, "Not connected", actions.SymbolError},
		"outside, no word yet":          {"home", down, up, nil, "Starting", actions.SymbolStopped},
		"outside, too early to say":     {"home", down, service.State{Active: true, Age: time.Second}, first, "Starting", actions.SymbolStopped},
		"outside, no answer for long":   {"home", down, service.State{Active: true, Age: 30 * time.Second}, first, "Not connected", actions.SymbolError},
		"outside, lost it, new service": {"home", down, service.State{Active: true, Age: time.Second}, broken, "Not connected", actions.SymbolError},
		"outside, stopped, old file":    {"home", down, down, works, "Stopped", actions.SymbolStopped},
		"outside, failing, old file":    {"home", down, failing, works, "Failing", actions.SymbolError},
		"outside, gave up, not running": {"home", down, service.State{Failing: true}, nil, "Failing", actions.SymbolError},
	} {
		fakeReverse(t, map[string]service.State{"dnstm-" + tt.tag: tt.tunnel, "dnstm-reverse@" + tt.tag: tt.other}, map[string]*reversesvc.State{tt.tag: tt.state})
		r := GetReverseTunnel(reverseConfig("multi"), tt.tag)
		if r.Status() != tt.want || r.Symbol() != tt.symbol {
			t.Errorf("%s: %s %s, want %s %s", name, r.Symbol(), r.Status(), tt.symbol, tt.want)
		}
	}
	if GetReverseTunnel(reverseConfig("multi"), "plain") != nil {
		t.Error("an ordinary tunnel is a reverse one")
	}
}

func TestReverseInfo(t *testing.T) {
	up := service.State{Active: true}
	units := map[string]service.State{"dnstm-way-out": up, "dnstm-reverse@way-out": up, "dnstm-reverse@home": up}
	since := time.Date(2026, 12, 29, 21, 5, 0, 0, time.Local)
	text := func(cfg *config.Config, tag string) string {
		var b strings.Builder
		for _, s := range reverseInfo(cfg, GetReverseTunnel(cfg, tag)).Sections {
			fmt.Fprintln(&b, s.Title)
			for _, r := range s.Rows {
				fmt.Fprintf(&b, "%s=%s\n", r.Key, r.Value)
			}
		}
		return b.String()
	}
	fakeReverse(t, units, map[string]*reversesvc.State{
		"way-out": {Servers: []reverse.Server{{Number: 0xab, Since: since}, {Number: 0xcd, Since: since, Main: true}}},
		"home":    {Number: 0xcd, Since: since},
	})
	cfg := reverseConfig("multi")
	if got, want := text(cfg, "way-out"), `
This server=is restricted
Domain=way-out.example.com
Status=Connected
Proxy=socks5h://me:pw1@127.0.0.1:2003
Service=dnstm-way-out (Running)
Service=dnstm-reverse@way-out (Running)
Servers that are a way out
=00000000000000ab  stands by, since 2026-12-29 21:05
=00000000000000cd  in use, since 2026-12-29 21:05
`; got != want {
		t.Errorf("inside:%s", got)
	}
	if got, want := text(cfg, "home"), `
This server=is the way out
Domain=h.example.com
Status=Connected
Since=2026-12-29 21:05
Number=00000000000000cd, in the other server's list
Resolvers=8.8.8.8, 1.1.1.1
Service=dnstm-reverse@home (Running)
`; got != want {
		t.Errorf("outside:%s", got)
	}
	fakeReverse(t, units, map[string]*reversesvc.State{"home": {Hint: "an old client", Since: since}})
	if got := text(cfg, "home"); !strings.Contains(got, "Status=Connected\n") || !strings.Contains(got, "\nResolvers=8.8.8.8, 1.1.1.1\nNote=an old client\nService=") {
		t.Errorf("outside, with a hint:%s", got)
	}

	fakeReverse(t, units, map[string]*reversesvc.State{"way-out": {}, "home": {Number: 0xcd, Since: since, Problem: "no answer"}})
	if got := text(cfg, "home"); !strings.Contains(got, "\nStatus=Not connected\nProblem=no answer\nSince=2026-12-29 21:05\nResolvers=") || strings.Contains(got, "Number=") {
		t.Errorf("outside, does not work:%s", got)
	}
	if got := text(cfg, "way-out"); !strings.Contains(got, "'dnstm reverse share -t way-out'") {
		t.Errorf("inside, nobody there:%s", got)
	}
	fakeReverse(t, map[string]service.State{"dnstm-reverse@home": {Active: true, Age: time.Second}}, map[string]*reversesvc.State{"home": {Problem: "no answer", First: true}})
	if got := text(cfg, "home"); strings.Contains(got, "no answer") || !strings.Contains(got, "Status=Starting") {
		t.Errorf("outside, too early to say:%s", got)
	}
	// What an old file says does not count.
	fakeReverse(t, nil, map[string]*reversesvc.State{"way-out": {Servers: []reverse.Server{{Number: 1}}}, "home": {}})
	if got := text(cfg, "way-out"); !strings.HasSuffix(got, "\n=None\n") {
		t.Errorf("stopped, inside:%s", got)
	}
	if got := text(cfg, "home"); strings.Contains(got, "Since") {
		t.Errorf("stopped, outside:%s", got)
	}
	single := reverseConfig("single")
	single.Route.Active = "plain"
	if got := text(single, "way-out"); !strings.Contains(got, "another tunnel is active") {
		t.Errorf("not the active tunnel:%s", got)
	}
}

func TestReportExit(t *testing.T) {
	defer func(wait, delay time.Duration) { exitWait, healthCheckDelay = wait, delay }(exitWait, healthCheckDelay)
	exitWait, healthCheckDelay = 80*time.Millisecond, 0
	runs := true
	exit := &reverseConfig("multi").Exits[0]
	report := func(state *reversesvc.State, menu bool) (string, error) {
		fakeReverse(t, map[string]service.State{"dnstm-reverse@home": {Active: runs}}, map[string]*reversesvc.State{"home": state})
		out := &recorder{}
		err := reportExit(&actions.Context{Output: out, IsInteractive: menu}, exit)
		return strings.Join(out.calls, "\n"), err
	}
	if got, err := report(&reversesvc.State{Number: 0xcd}, false); err != nil || !strings.Contains(got, "success: The tunnel works. This server is now a way out for h.example.com") || !strings.Contains(got, "00000000000000cd") {
		t.Errorf("works: %s, %v", got, err)
	}
	broken := &reversesvc.State{Problem: "no answer"}
	got, err := report(broken, false)
	if err == nil || strings.Contains(got, "success") || !strings.Contains(err.Error(), "does not work yet: no answer\n") || !strings.Contains(err.Error(), "goes on trying through 8.8.8.8, 1.1.1.1. Check") ||
		!strings.Contains(err.Error(), "'dnstm reverse status -t home'") {
		t.Errorf("does not work: %s, %v", got, err)
	}
	exit.Resolvers = []string{"192.0.2.1"}
	heldLock = func() { heldLock = nil }
	if _, err := report(broken, false); !strings.Contains(err.Error(), "goes on trying through 192.0.2.1. Check") || heldLock != nil {
		t.Errorf("one resolver: %v, or other commands had to wait", err)
	}
	exit.Resolvers = nil
	if got, err := report(broken, true); err != nil || !strings.Contains(got, "error: Failed: the tunnel does not work yet: no answer") {
		t.Errorf("in the menu: %s, %v", got, err)
	}
	if _, err := report(nil, false); err == nil || !strings.Contains(err.Error(), "does not say why") {
		t.Errorf("no state: %v", err)
	}

	runs = false
	if got, err := report(&reversesvc.State{}, false); err == nil || got != "" || !strings.Contains(err.Error(), "did not stay running: dnstm-reverse@home") {
		t.Errorf("the service crashes: %s, %v", got, err)
	}

	// It waits for a tunnel that needs a moment.
	fakeReverse(t, nil, nil)
	calls := 0
	readReverseState = func(string) (*reversesvc.State, error) {
		if calls++; calls < 5 {
			return broken, nil
		}
		return &reversesvc.State{}, nil
	}
	if s := waitForExit("home"); s == nil || s.Problem != "" || calls != 5 {
		t.Errorf("after %d looks: %+v", calls, s)
	}
}

// The commands for other tunnels and backends refuse what belongs to a
// reverse tunnel, and those for reverse tunnels what does not.
func TestReverseRefusals(t *testing.T) {
	ctx := func(values map[string]any) *actions.Context {
		return &actions.Context{Config: reverseConfig("multi"), Values: values, Output: &recorder{}}
	}
	add := ctx(map[string]any{"transport": "vaydns", "backend": "own", "domain": "x.example.com"})
	if _, err := tunnelFromFlags(add, add.Config); err == nil || !strings.Contains(err.Error(), "'dnstm reverse add'") {
		t.Errorf("tunnel add: %v", err)
	}
	for _, o := range buildBackendOptions(add.Config, config.TransportVayDNS) {
		if o.Value == "own" {
			t.Error("tunnel add offers the backend in the menu")
		}
	}
	if len(buildBackendOptions(add.Config, config.TransportVayDNS)) != 1 {
		t.Error("tunnel add offers no other backend")
	}
	for name, want := range map[string]string{"-": "not a dnst:// link", "": "the link is required",
		"dnst://t.example.com/vaydns/socks?pubkey=" + hexKey: "for clients of a tunnel"} {
		if err := HandleReverseJoin(&actions.Context{Args: []string{name}}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("reverse join %q: %v, want %q", name, err, want)
		}
	}
	if err := HandleReverseAdd(ctx(nil)); err == nil || !strings.Contains(err.Error(), "--domain/-d is required") {
		t.Errorf("reverse add without a domain: %v", err)
	}
}

// A snapshot has the services of reverse tunnels as well.
func TestManagedUnitsReverse(t *testing.T) {
	defer func(old string) { service.UnitDir = old }(service.UnitDir)
	service.UnitDir = t.TempDir()
	if err := os.WriteFile(service.GetServicePath("dnstm-reverse@a"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if names, err := managedUnits(); err != nil || !slices.Equal(names, []string{"dnstm-reverse@a"}) {
		t.Errorf("%v, %v", names, err)
	}
}

// An exit's tag and those of tunnels do not make the same unit.
func TestReverseUnitNames(t *testing.T) {
	if router.GetServiceName("reverse") == reversesvc.ServiceName("reverse") || router.ValidateTag("reverse@home") == nil {
		t.Error("a tunnel can have the unit of a reverse tunnel")
	}
}
