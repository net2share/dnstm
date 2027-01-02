package handlers

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/ui/uitest"
)

const sharedNote = "warning: Tunnels 'first' and 'second' are both below example.com: if they are busy, DNS resolvers can stop answering for both"

// sharingServer is a fake server where these tunnels and the DNS router run.
// Each has the domain TAG.example.com.
func sharingServer(t *testing.T, mode string, tags ...string) *config.Config {
	t.Helper()
	cfg := reverseConfig(mode)
	cfg.Tunnels, cfg.Backends, cfg.Exits, cfg.Route.Active = nil, cfg.Backends[:1], nil, tags[0]
	running := []string{"dnstm-new", "dnstm-reverse@new", "dnstm-dnsrouter"}
	for i, tag := range tags {
		tunnel := vaydnsTunnel(tag)
		tunnel.Backend, tunnel.Port, tunnel.VayDNS = "web", 5310+i, &config.VayDNSConfig{}
		cfg.Tunnels = append(cfg.Tunnels, tunnel)
		running = append(running, "dnstm-"+tag)
	}
	reverseServer(t, cfg, running[2:], running, nil)
	server := filepath.Join(t.TempDir(), "server")
	if err := os.WriteFile(server, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"DNSTM_DNSTT_SERVER_PATH", "DNSTM_SLIPSTREAM_SERVER_PATH", "DNSTM_SSSERVER_PATH", "DNSTM_SSHTUN_USER_PATH", "DNSTM_VAYDNS_SERVER_PATH"} {
		t.Setenv(name, server)
	}
	return cfg
}

func shared(calls []string) (found []string) {
	for _, call := range calls {
		if strings.HasPrefix(call, "warning: ") && strings.Contains(call, "stop answering") {
			found = append(found, call)
		}
	}
	return found
}

// The commands that add a tunnel warn, and go on.
func TestAddWarnsOfSharedDomain(t *testing.T) {
	for name, tt := range map[string]struct {
		mode, domain string
		want         bool
	}{
		"multi":                 {"multi", "N.example.com", true},
		"multi, another domain": {"multi", "n.example.net", false},
		"single":                {"single", "n.example.com", true},
	} {
		for _, kind := range []string{"tunnel", "reverse"} {
			t.Run(name+" "+kind, func(t *testing.T) {
				sharingServer(t, tt.mode, "first")
				ctx, out := reverseCommand("new")
				ctx.Values["domain"], ctx.Values["transport"], ctx.Values["backend"] = tt.domain, "vaydns", "web"
				add := HandleTunnelAdd
				if kind == "reverse" {
					add = HandleReverseAdd
				}
				if err := add(ctx); err != nil {
					t.Fatal(err)
				}
				if cfg, err := config.Load(); err != nil || cfg.GetTunnelByTag("new") == nil {
					t.Errorf("not added: %v", err)
				}
				got := shared(out.calls)
				if len(got) != 0 != tt.want || tt.want && (len(got) != 1 || !strings.HasPrefix(got[0], "warning: The tunnels 'new' and 'first' are both below example.com.")) {
					t.Errorf("warned %q", got)
				}
			})
		}
	}
}

// One line for each group where the setup is shown or checked, and none where
// only one of the tunnels runs.
func TestSharedDomainNotes(t *testing.T) {
	status := func(tag string) actions.Handler {
		return func(ctx *actions.Context) error { ctx.Values["tag"] = tag; return HandleTunnelStatus(ctx) }
	}
	validate := func(ctx *actions.Context) error {
		ctx.Args = []string{config.GetConfigPath()}
		return HandleConfigValidate(ctx)
	}
	load := func(ctx *actions.Context) error {
		ctx.Args = []string{config.GetConfigPath()}
		return HandleConfigLoad(ctx)
	}
	switched := func(mode string) actions.Handler {
		return func(ctx *actions.Context) error {
			cfg, err := LoadConfig(ctx)
			showSwitched(ctx, cfg, mode)
			return err
		}
	}
	for name, tt := range map[string]struct {
		run    actions.Handler
		mode   string
		domain string // of the second tunnel
		want   []string
	}{
		"list":              {HandleTunnelList, "multi", "u.example.com", []string{sharedNote}},
		"list, single":      {HandleTunnelList, "single", "u.example.com", nil},
		"list, two domains": {HandleTunnelList, "multi", "u.example.net", nil},
		"status":            {status("second"), "multi", "u.example.com", []string{sharedNote}},
		"status, single":    {status("second"), "single", "u.example.com", nil},
		"status of another": {status("other"), "multi", "u.example.com", nil},
		"validate":          {validate, "multi", "u.example.com", []string{sharedNote}},
		"validate, single":  {validate, "single", "u.example.com", nil},
		"load":              {load, "multi", "u.example.com", []string{sharedNote}},
		"switch to multi":   {switched("multi"), "multi", "u.example.com", []string{sharedNote}},
		"switch to single":  {switched("single"), "single", "u.example.com", nil},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := sharingServer(t, tt.mode, "first", "second", "other")
			cfg.Tunnels[1].Domain, cfg.Tunnels[2].Domain = tt.domain, "t.example.org"
			if err := cfg.SaveToPath(config.GetConfigPath()); err != nil {
				t.Fatal(err)
			}
			ctx, out := reverseCommand("")
			if err := tt.run(ctx); err != nil {
				t.Fatal(err)
			}
			if got := shared(out.calls); !slices.Equal(got, tt.want) {
				t.Errorf("got %q", got)
			}
		})
	}
}

// The menu asks right after the domain, and the answer leads back to it, on,
// or out of the whole add.
func TestMenuAdvisesAnotherDomain(t *testing.T) {
	const advice = "example.net is in use already"
	first := []uitest.Step{choose("Transport Type", "VayDNS"), choose("Backend", "socks"), enter("Tunnel Tag", "new"), enter("Domain", "n.example.net")}
	about := accept(advice).Shows("Tunnel 'old' has old.example.net").Offers("Use another domain", "Use this one anyway")
	for name, tt := range map[string]struct {
		steps []uitest.Step
		want  string
	}{
		"another":        {[]uitest.Step{about, enter("Domain", "n.example.com").Has("n.example.net").Shows("NS record")}, "n.example.com"},
		"another, twice": {[]uitest.Step{about, enter("Domain", "m.example.net").Has("n.example.net"), about, enter("Domain", "n.example.com").Has("m.example.net")}, "n.example.com"},
		"anyway":         {[]uitest.Step{choose(advice, "Use this one anyway")}, "n.example.net"},
	} {
		t.Run(name, func(t *testing.T) {
			rest := []uitest.Step{accept("MTU"), accept("Idle Timeout"), accept("Keepalive Interval"), accept("Queue Size"), accept("DNS Record Type"), accept("Advanced options?")}
			uitest.Answer(t, slices.Concat(first, tt.steps, rest)...)
			got, err := askTunnel(&actions.Context{Values: map[string]any{}}, menuConfig())
			if err != nil || got == nil || got.Domain != tt.want {
				t.Errorf("got %+v, %v", got, err)
			}
		})
	}
	t.Run("esc", func(t *testing.T) {
		uitest.Answer(t, append(first, cancel(advice))...)
		if got, err := askTunnel(&actions.Context{Values: map[string]any{}}, menuConfig()); got != nil || err != nil {
			t.Errorf("got %+v, %v", got, err)
		}
	})
	t.Run("single mode", func(t *testing.T) {
		cfg := menuConfig()
		cfg.Route.Mode = "single"
		off := false // the switch to multi mode starts it
		cfg.Tunnels[0].Enabled = &off
		uitest.Answer(t, append(first, cancel(advice).Shows("If both run and are busy"))...)
		if got, err := askTunnel(&actions.Context{Values: map[string]any{}}, cfg); got != nil || err != nil {
			t.Errorf("got %+v, %v", got, err)
		}
	})
}

// The menu has asked already, so its progress view does not warn again. The
// page of a tunnel has the note.
func TestMenuSaysItOnce(t *testing.T) {
	for name, run := range map[string]func(*actions.Context, *config.Config) error{
		"add": func(ctx *actions.Context, cfg *config.Config) error {
			tunnel := vaydnsTunnel("new")
			tunnel.Backend, tunnel.VayDNS = "web", &config.VayDNSConfig{}
			return createTunnel(ctx, &tunnel, cfg)
		},
		"mode": func(ctx *actions.Context, cfg *config.Config) error { showSwitched(ctx, cfg, "multi"); return nil },
	} {
		t.Run(name, func(t *testing.T) {
			cfg := sharingServer(t, "multi", "first", "second")
			ctx, out := reverseCommand("")
			ctx.IsInteractive = true
			if err := run(ctx, cfg); err != nil {
				t.Fatal(err)
			}
			if got := shared(out.calls); got != nil {
				t.Errorf("warned %q", got)
			}
		})
	}
	sharingServer(t, "multi", "first", "second")
	ctx, _ := reverseCommand("second")
	page := &infoPage{}
	ctx.IsInteractive, ctx.Output = true, page
	if err := HandleTunnelStatus(ctx); err != nil {
		t.Fatal(err)
	}
	if want := (actions.InfoRow{Key: "Note", Value: strings.TrimPrefix(sharedNote, "warning: ")}); !slices.ContainsFunc(page.cfg.Sections[0].Rows, func(r actions.InfoRow) bool { return r.Key == want.Key && r.Value == want.Value }) {
		t.Errorf("no note: %+v", page.cfg)
	}
}

// infoPage remembers what it was asked to show.
type infoPage struct {
	actions.OutputWriter
	cfg actions.InfoConfig
}

func (p *infoPage) ShowInfo(cfg actions.InfoConfig) error { p.cfg = cfg; return nil }
