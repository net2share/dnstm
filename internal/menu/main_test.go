package menu

import (
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/ui/uitest"
	"github.com/net2share/dnstm/internal/updater"
	"github.com/net2share/go-corelib/tui"
)

func TestFormatUpdateBanner(t *testing.T) {
	update := &updater.VersionInfo{Current: "v0.8.0", Latest: "v0.8.1"}
	tests := []struct {
		name   string
		report *updater.UpdateReport
		want   []string // one per line, as a part of it
	}{
		{"no report", nil, nil},
		{"nothing", &updater.UpdateReport{}, nil},
		{"update", &updater.UpdateReport{DnstmUpdate: update}, []string{"dnstm v0.8.0 -> v0.8.1"}},
		{"new major", &updater.UpdateReport{NewMajor: "v1.0.0"}, []string{"v1.0.0, a new major version"}},
		{"both", &updater.UpdateReport{DnstmUpdate: update, NewMajor: "v1.0.0"}, []string{"dnstm v0.8.0 -> v0.8.1", "v1.0.0, a new major version"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := formatUpdateBanner(tt.report)
			var lines []string
			if got != "" {
				lines = strings.Split(got, "\n")
			}
			if len(lines) != len(tt.want) {
				t.Fatalf("got %q", got)
			}
			for i, want := range tt.want {
				if !strings.Contains(lines[i], want) {
					t.Errorf("line %d is %q, want %q in it", i, lines[i], want)
				}
			}
		})
	}
}

func TestInstallNote(t *testing.T) {
	const refused = ". Until then, tunnels cannot be started"
	for _, tt := range []struct {
		missing    []string
		unfinished bool
		want       string
	}{
		{nil, false, ""},
		{[]string{"a", "b"}, false, "⚠ Missing: a, b\nInstall puts them back" + refused},
		{nil, true, "⚠ The installation did not finish: tunnels may not work\nInstall finishes it"},
		{[]string{"a"}, true, "⚠ Missing: a\n⚠ The installation did not finish: tunnels may not work\nInstall finishes it" + refused},
	} {
		if got := installNote(tt.missing, tt.unfinished); got != tt.want {
			t.Errorf("%v, %v: got %q", tt.missing, tt.unfinished, got)
		}
	}
}

func TestTunnelOptions(t *testing.T) {
	single, multi, none := config.RouteConfig{Mode: "single", Active: "a"}, config.RouteConfig{Mode: "multi"}, config.RouteConfig{Mode: "single"}
	for name, tt := range map[string]struct {
		route            config.RouteConfig
		tag              string
		running, failing bool
		want             string // the entries between Logs and Remove
	}{
		"active, running":     {single, "a", true, false, "Restart, Stop"},
		"active, stopped":     {single, "a", false, false, "Start"},
		"active, failing":     {single, "a", false, true, "Start, Stop"},
		"not active":          {single, "b", false, false, "Make active (replaces 'a')"},
		"none is active":      {none, "b", false, false, "Make active"},
		"multi mode, running": {multi, "b", true, false, "Restart, Stop"},
		"multi mode, stopped": {multi, "b", false, false, "Start"},
	} {
		var labels []string
		for _, o := range tunnelOptions(&config.Config{Route: tt.route}, tt.tag, tt.running, tt.failing) {
			labels = append(labels, o.Label)
		}
		if got, want := strings.Join(labels, ", "), "Status, Share, Logs, "+tt.want+", Remove, Back"; got != want {
			t.Errorf("%s: got %s, want %s", name, got, want)
		}
	}
}

// The backend of a reverse tunnel goes with its tunnel, so its page offers no
// Remove that would be refused. For others in use, the refusal names the tunnels.
func TestBackendPage(t *testing.T) {
	cfg := testContext("").Config
	cfg.Backends = append(cfg.Backends, config.BackendConfig{Tag: "way-out", Type: config.BackendReverse, Address: "127.0.0.1:2000"}, config.BackendConfig{Tag: "left", Type: config.BackendReverse, Address: "127.0.0.1:2001"},
		config.BackendConfig{Tag: "shad", Type: config.BackendShadowsocks})
	cfg.Tunnels = append(cfg.Tunnels, config.TunnelConfig{Tag: "rev", Transport: config.TransportVayDNS, Backend: "way-out", Domain: "r.example.com"})
	for tag, want := range map[string]string{
		"socks":   "127.0.0.1:1080: status auth back",
		"ssh":     "127.0.0.1:22: status back",
		"web":     "127.0.0.1:80: status remove back",
		"free":    "127.0.0.1:81: status remove back",
		"shad":    "SIP003 plugin mode: status remove back",
		"way-out": "127.0.0.1:2000\nBelongs to the reverse tunnel 'rev', and is removed with it.: status back",
		"left":    "127.0.0.1:2001: status remove back",
	} {
		got, options := backendPage(cfg, cfg.GetBackendByTag(tag))
		got += ":"
		for _, o := range options {
			got += " " + o.Value
		}
		if got != want {
			t.Errorf("%s: %q, want %q", tag, got, want)
		}
	}
}

// Enter pressed again after a change must not repeat it.
func TestCursorAfterAction(t *testing.T) {
	options := []tui.MenuOption{{Label: "First", Value: "x"}, {Separator: true}, {Label: "Second", Value: "y"}}
	for id, want := range map[string]int{
		actions.ActionTunnelStatus: 2, actions.ActionTunnelLogs: 2, actions.ActionRouterStatus: 2,
		actions.ActionTunnelRestart: 0, actions.ActionTunnelRemove: 0, actions.ActionRouterStart: 0, actions.ActionRouterStop: 0, actions.ActionRouterSwitch: 0, actions.ActionBackendRemove: 0,
	} {
		if got := indexOf(options, stay(id, "y")); got != want {
			t.Errorf("after %s the cursor is on %d, want %d", id, got, want)
		}
	}
	if got := indexOf(options, "gone"); got != 0 {
		t.Errorf("an entry that is gone: %d", got)
	}
}

func TestCursorOnMainMenu(t *testing.T) {
	for id, stays := range map[string]bool{
		actions.ActionTunnel: true, actions.ActionBackend: true, actions.ActionRouter: true,
		actions.ActionSSHUsers: false, actions.ActionUpdate: false, actions.ActionInstall: false, actions.ActionUninstall: false,
	} {
		if got := stayOnSubmenu(id); (got == id) != stays {
			t.Errorf("after %s the cursor is on %q", id, got)
		}
	}
}

// "Make active" switches to the tunnel of the page.
func TestMakeActive(t *testing.T) {
	uitest.Answer(t) // no question: the page has already named the tunnel
	action := actions.Get(actions.ActionRouterSwitch)
	old := *action
	defer func() { *action = old }()
	got := ""
	action.Exclusive, action.RequiresInstalled = false, false
	action.Handler = func(ctx *actions.Context) error {
		got = ctx.GetString("tag")
		return nil
	}
	if err := runTunnelAction(actions.ActionRouterSwitch, "b"); err != nil || got != "b" {
		t.Errorf("switched to %q, %v", got, err)
	}
}

func TestTunnelSummary(t *testing.T) {
	cfg := &config.Config{Route: config.RouteConfig{Mode: "single", Active: "a"}, Tunnels: make([]config.TunnelConfig, 3)}
	states := map[string]service.State{"a": {Active: true}, "b": {}, "c": {Active: true, Failing: true}}
	if got, want := tunnelSummary(cfg, states), "Tunnels: 3 | Running: 1 | Failing: 1 | Active: a"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	states["a"] = service.State{Failing: true} // short, for a phone
	if got, want := tunnelSummary(cfg, states), "Tunnels: 3 | Failing: 2 | Active: a"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	cfg.Route = config.RouteConfig{Mode: "multi"}
	if got, want := tunnelSummary(cfg, nil), "Tunnels: 3 | Running: 0"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got, want := tunnelSummary(cfg, map[string]service.State{"a": {Active: true}}), "Tunnels: 3 | Running: 1"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTunnelTitle(t *testing.T) {
	for want, tt := range map[string]struct {
		state   service.State
		canStop bool
	}{
		"a (Running)":              {service.State{Active: true}, false},
		"a (Failing)":              {service.State{Failing: true}, true},
		"a (Stopped)":              {service.State{}, false},
		"a (Stopped, but enabled)": {service.State{}, true},
	} {
		if got := tunnelTitle("a", tt.state, tt.canStop); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
