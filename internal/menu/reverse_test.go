package menu

import (
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/handlers"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/testutil"
	"github.com/net2share/dnstm/internal/ui/uitest"
	"github.com/net2share/go-corelib/tui"
)

var hexKey, otherKey = strings.Repeat("0a", 32), strings.Repeat("0b", 32)

func reverseContext(tag string) *actions.Context {
	ctx := testContext(tag)
	ctx.Config.Route.Mode = "multi"
	ctx.Config.Backends = append(ctx.Config.Backends, config.BackendConfig{Tag: "own", Type: config.BackendReverse, Address: "127.0.0.1:2000",
		Reverse: &config.ReverseConfig{Secret: hexKey, Proxy: "127.0.0.1:2001"}})
	ctx.Config.Tunnels = append(ctx.Config.Tunnels, config.TunnelConfig{Tag: "way-out", Transport: config.TransportVayDNS, Backend: "own", Domain: "r.example.com"})
	ctx.Config.Exits = []config.ExitConfig{{Tag: "home", Domain: "h.example.com", PubKey: hexKey, Secret: hexKey}}
	return ctx
}

// The forms check each answer at once, and offer what is free.
func TestReverseForms(t *testing.T) {
	port := strconv.Itoa(reverseContext("").Config.FreeProxyPort())
	link := "dnst://n.example.com/vaydns/reverse?pubkey=" + otherKey + "&secret=" + hexKey + "#way-out"
	newer := strings.Replace(link, otherKey, hexKey, 1)
	domain := []uitest.Step{enter("Domain", ""), enter("Domain", "example").Shows("Domain is required"), enter("Domain", "R.example.com").Shows("at least two labels").Has("example"),
		enter("Domain", strings.Repeat("a.", 110)+"example.com").Shows("already used by way-out"), enter("Domain", "n.example.net").Shows("too long for VayDNS")}
	tag := []uitest.Step{enter("Tag", "way-out"), enter("Tag", "HOME").Shows("the tag 'way-out' is already in use"), enter("Tag", "New_One").Shows("the tag 'home' is already in use")}
	proxy := []uitest.Step{enter("Proxy Port", "80").Has(port), enter("Proxy Port", "2001").Shows("between 1024 and 65535"), enter("Proxy Port", port).Shows("port 2001 is already in use")}
	n, _ := strconv.Atoi(port)
	for name, tt := range map[string]struct {
		action string
		steps  [][]uitest.Step
		want   map[string]any
	}{
		"add": {actions.ActionReverseAdd, [][]uitest.Step{domain, tag, proxy, {accept("Advanced options?").Offers("No", "Yes")}},
			map[string]any{"domain": "n.example.net", "tag": "New_One", "proxy-port": n, "advanced": "no"}},
		"add, advanced": {actions.ActionReverseAdd, [][]uitest.Step{{enter("Domain", "n.example.net"), enter("Tag", "new"), accept("Proxy Port"), choose("Advanced options?", "Yes"),
			choose("DNS Record Type", "A").Offers("TXT", "CNAME", "A", "AAAA", "MX", "NS", "SRV"), enter("MTU", "1500").Has("1232"), enter("MTU", "700").Shows("between 512 and 1400"), enter("MTU", "730").Shows("at least 730")}},
			map[string]any{"domain": "n.example.net", "tag": "new", "proxy-port": n, "advanced": "yes", "record-type": "a", "mtu": 730}},
		"join": {actions.ActionReverseJoin, [][]uitest.Step{{enter("Link", ""), enter("Link", "way-out").Shows("Link is required"),
			enter("Link", "dnst://t.example.com/vaydns/socks?pubkey="+hexKey).Shows("not a dnst:// link"), enter("Link", strings.Replace(link, "n.", "h.", 1)).Shows("for clients of a tunnel"),
			enter("Link", " "+link+" ").Shows("already joined h.example.com, as 'home'"),
			enter("Tag", "home").Has("way-out-2"), enter("Tag", "way-out-2").Shows("the tag 'home' is already in use"),
			enter("DNS Resolvers", "x://y").Has("8.8.8.8, 1.1.1.1"), enter("DNS Resolvers", "9.9.9.9 tls://1.1.1.1").Shows("unknown kind x://")}},
			map[string]any{"link": link, "tag": "way-out-2", "resolver": "9.9.9.9 tls://1.1.1.1"}},
		"join again, with a newer link": {actions.ActionReverseJoin, [][]uitest.Step{{enter("Link", newer)}}, map[string]any{"link": newer}},
	} {
		t.Run(name, func(t *testing.T) {
			var steps []uitest.Step
			for _, s := range tt.steps {
				steps = append(steps, s...)
			}
			uitest.Answer(t, steps...)
			ctx := reverseContext("")
			delete(ctx.Values, "tag")
			if err := collectInputs(ctx, actions.Get(tt.action)); err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(ctx.Values, tt.want) {
				t.Errorf("got %v, want %v", ctx.Values, tt.want)
			}
		})
	}
}

// A domain below one that is in use already: the menu asks, and goes back to the
// domain, on, or out of the form.
func TestReverseFormAdvisesAnotherDomain(t *testing.T) {
	const advice = "example.com is in use already"
	taken := enter("Domain", " n.example.com ")
	for name, tt := range map[string]struct {
		mode  string
		steps []uitest.Step
		want  string
	}{
		"another": {"multi", []uitest.Step{taken, accept(advice).Shows("3 tunnels are below it, such as 'over-ssh'").Offers("Use another domain", "Use this one anyway"),
			enter("Domain", "n.example.net").Has(" n.example.com "), cancel("Tag")}, "n.example.net"},
		"anyway":      {"multi", []uitest.Step{taken, choose(advice, "Use this one anyway"), cancel("Tag")}, "n.example.com"},
		"esc":         {"multi", []uitest.Step{taken, cancel(advice)}, ""},
		"single mode": {"single", []uitest.Step{taken, choose(advice, "Use this one anyway").Shows("If they run and are busy"), cancel("Tag")}, "n.example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			uitest.Answer(t, tt.steps...)
			ctx := reverseContext("")
			ctx.Config.Route.Mode = tt.mode
			if err := collectInputs(ctx, actions.Get(actions.ActionReverseAdd)); err != errCancelled || ctx.GetString("domain") != tt.want {
				t.Errorf("got %q, %v", ctx.GetString("domain"), err)
			}
		})
	}
}

func TestReverseFormsCancel(t *testing.T) {
	const add, join = actions.ActionReverseAdd, actions.ActionReverseJoin
	link := enter("Link", "dnst://n.example.com/vaydns/reverse?pubkey="+otherKey+"&secret="+hexKey)
	domain := enter("Domain", "n.example.net")
	yes := choose("Advanced options?", "Yes")
	for _, tt := range []struct {
		action string
		steps  []uitest.Step
	}{
		{add, []uitest.Step{cancel("Domain")}},
		{add, []uitest.Step{domain, cancel("Tag")}},
		{add, []uitest.Step{domain, accept("Tag"), cancel("Proxy Port")}},
		{add, []uitest.Step{domain, accept("Tag"), accept("Proxy Port"), cancel("Advanced options?")}},
		{add, []uitest.Step{domain, accept("Tag"), accept("Proxy Port"), yes, cancel("DNS Record Type")}},
		{add, []uitest.Step{domain, accept("Tag"), accept("Proxy Port"), yes, accept("DNS Record Type"), cancel("MTU")}},
		{join, []uitest.Step{cancel("Link")}},
		{join, []uitest.Step{link, cancel("Tag")}},
		{join, []uitest.Step{link, accept("Tag"), cancel("DNS Resolvers")}},
	} {
		uitest.Answer(t, tt.steps...)
		if err := collectInputs(reverseContext(""), actions.Get(tt.action)); err != errCancelled {
			t.Errorf("%s after %d: %v", tt.action, len(tt.steps)-1, err)
		}
	}
}

// Remove says what it means on this side, and Enter removes nothing.
func TestReverseRemoveQuestion(t *testing.T) {
	const inside, outside = "deletes the key and the secret: the link no longer works", "can join again with the same link"
	for _, tt := range []struct{ action, tag, question, text string }{
		{actions.ActionReverseRemove, "way-out", "Remove reverse tunnel 'way-out'?", inside},
		{actions.ActionReverseRemove, "home", "Remove reverse tunnel 'home'?", outside},
		{actions.ActionTunnelRemove, "way-out", "Remove tunnel 'way-out'?", inside},
		{actions.ActionTunnelRemove, "over-web", "Remove tunnel 'over-web'?", "key or certificate in the tunnel's folder"},
	} {
		uitest.Answer(t, accept(tt.question).Shows(tt.text))
		if err := handleConfirmation(reverseContext(tt.tag), actions.Get(tt.action), tt.tag); err != errCancelled {
			t.Errorf("%s: %v", tt.question, err)
		}
	}
}

func TestReversePages(t *testing.T) {
	up := service.State{Active: true}
	multi := &config.Config{Route: config.RouteConfig{Mode: "multi"}}
	single := func(active string) *config.Config {
		return &config.Config{Route: config.RouteConfig{Mode: "single", Active: active}}
	}
	inside := handlers.ReverseTunnel{Tag: "way-out", Units: []handlers.ReverseUnit{{State: up}, {State: up}}, State: &reversesvc.State{}}
	stopped := handlers.ReverseTunnel{Tag: "way-out", Units: []handlers.ReverseUnit{{}, {}}}
	outside := handlers.ReverseTunnel{Tag: "home", Exit: &config.ExitConfig{}, Units: []handlers.ReverseUnit{{}}}
	stray := handlers.ReverseTunnel{Tag: "old", Stray: true, Units: []handlers.ReverseUnit{{State: up}}}
	const share = "Status=status|Share (link for the other server)=share|Domains=domains|Logs=logs|"
	for name, tt := range map[string]struct {
		options []tui.MenuOption
		want    string
	}{
		"list": {reverseMenu([]handlers.ReverseTunnel{inside, outside, stray}), "This server is restricted=reverse.add|This server is the way out=reverse.join||" +
			"✗ way-out (restricted side)=reverse:way-out|○ home (is the way out)=reverse:home|● old (not in the config)=reverse:old||Back=back"},
		"empty list":               {reverseMenu(nil), "This server is restricted=reverse.add|This server is the way out=reverse.join||Back=back"},
		"runs":                     {reverseOptions(multi, &inside), share + "Restart=start|Stop=stop|Remove=remove|Back=back"},
		"stopped":                  {reverseOptions(multi, &stopped), share + "Start=start|Remove=remove|Back=back"},
		"active in single mode":    {reverseOptions(single("way-out"), &stopped), share + "Start=start|Remove=remove|Back=back"},
		"another is active":        {reverseOptions(single("web"), &stopped), share + "Make active (replaces 'web')=activate|Remove=remove|Back=back"},
		"none is active":           {reverseOptions(single(""), &stopped), share + "Make active=activate|Remove=remove|Back=back"},
		"way out, stopped":         {reverseOptions(single("web"), &outside), "Status=status|Logs=logs|Start=start|Remove=remove|Back=back"},
		"only its service is left": {reverseOptions(multi, &stray), "Remove=remove|Back=back"},
	} {
		var got []string
		for _, o := range tt.options {
			if o.Separator {
				got = append(got, "")
			} else {
				got = append(got, o.Label+"="+o.Value)
			}
		}
		if got := strings.Join(got, "|"); got != tt.want {
			t.Errorf("%s:\ngot  %s\nwant %s", name, got, tt.want)
		}
	}
}

// fakeActions replaces what the actions do, and returns what was run.
func fakeActions(t *testing.T, ids ...string) *[]string {
	t.Helper()
	var ran []string
	for _, id := range ids {
		action := actions.Get(id)
		old := *action
		t.Cleanup(func() { *action = old })
		action.RequiresInstalled = false
		action.Handler = func(ctx *actions.Context) error {
			ran = append(ran, id+" "+ctx.GetString("tag"))
			return nil
		}
	}
	return &ran
}

// From the main menu to the pages of the reverse tunnels and back.
func TestReverseMenu(t *testing.T) {
	testutil.FakeServer(t, []string{"dnstm-reverse@home"}, nil)
	updateCheckDone = true // no look at GitHub
	cfg := reverseContext("").Config
	cfg.Route = config.RouteConfig{Mode: "single", Active: "over-web"}
	if err := cfg.SaveToPath(config.GetConfigPath()); err != nil {
		t.Fatal(err)
	}
	ran := fakeActions(t, actions.ActionRouterSwitch, actions.ActionReverseStart, actions.ActionReverseStop, actions.ActionReverseShare, actions.ActionReverseRemove)
	page := []string{"Status", "Share (link for the other server)", "Domains", "Logs", "Make active (replaces 'over-web')", "Remove", "Back"}
	uitest.Answer(t,
		choose("DNSTM", "Reverse tunnels"),
		choose("Reverse tunnels", "○ way-out").Shows("Begin on the restricted server"),
		choose("way-out (Stopped)", "Make active").Shows("This server is restricted\nr.example.com\nSOCKS5 proxy: 127.0.0.1:2001").Offers(page...),
		choose("way-out (Stopped)", "Share").Has("status"),
		choose("way-out (Stopped)", "Remove").Has("share"),
		choose("Remove reverse tunnel 'way-out'?", "No"),
		choose("way-out (Stopped)", "Remove").Has("status"),
		choose("Remove reverse tunnel 'way-out'?", "Yes"), // closes the page
		choose("Reverse tunnels", "○ home").Has("reverse:way-out"),
		choose("home (Starting)", "Restart").Shows("This server is the way out\nh.example.com"),
		choose("home (Starting)", "Stop"),
		choose("home (Starting)", "Back"),
		choose("Reverse tunnels", "Back").Has("reverse:home"),
		choose("DNSTM", "Exit").Has(actions.ActionReverse))
	if err := runMainMenu(); err != nil {
		t.Error(err)
	}
	if want := []string{"router.switch way-out", "reverse.share way-out", "reverse.remove way-out", "reverse.start home", "reverse.stop home"}; !slices.Equal(*ran, want) {
		t.Errorf("ran %q, want %q", *ran, want)
	}
}

// The page of the tunnel itself counts its other service too.
func TestTunnelPageReverse(t *testing.T) {
	testutil.FakeServer(t, []string{"dnstm-way-out"}, nil)
	if err := reverseContext("").Config.SaveToPath(config.GetConfigPath()); err != nil {
		t.Fatal(err)
	}
	uitest.Answer(t, choose("way-out (Failing)", "Back"))
	if err := runTunnelManageMenu("way-out"); err != errCancelled {
		t.Error(err)
	}
}

// While the menu asks about a service that was left, another session joins with
// that tag: the answer was not about the new reverse tunnel.
func TestReverseRemoveChangedMeanwhile(t *testing.T) {
	ctx := reverseContext("new")
	fresh := *ctx.Config
	remove := actions.Get(actions.ActionReverseRemove)
	if err := refresh(remove, ctx, &fresh); err != nil {
		t.Errorf("nothing changed: %v", err)
	}
	fresh.Exits = append(slices.Clone(fresh.Exits), config.ExitConfig{Tag: "new"})
	if err := refresh(remove, ctx, &fresh); err == nil {
		t.Error("the change was not noticed")
	}
}

func TestReverseMenuStray(t *testing.T) {
	testutil.FakeServer(t, nil, nil)
	if err := reverseContext("").Config.SaveToPath(config.GetConfigPath()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(service.GetServicePath("dnstm-reverse@old"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	ran := fakeActions(t, actions.ActionReverseRemove)
	uitest.Answer(t, choose("old (Stopped)", "Remove").Shows("Not in the config: only its service is left"),
		choose("Remove reverse tunnel 'old'?", "Yes").Shows("Its service is all that is left of it"))
	if err := runReverseManageMenu("old"); err != errCancelled || !slices.Equal(*ran, []string{"reverse.remove old"}) {
		t.Errorf("%v, ran %q", err, *ran)
	}
	uitest.Answer(t, accept("error").Shows("'gone' not found"))
	if err := runReverseManageMenu("gone"); err != errCancelled {
		t.Error(err)
	}
}
