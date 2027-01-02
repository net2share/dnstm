package handlers

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/clientcfg"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/keys"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/service"
)

// domainServer is a server in multi mode with the tunnels main and side, of
// this transport. Those of active run.
func domainServer(t *testing.T, tr config.TransportType, domains, active, broken []string) (calls func() []string) {
	t.Helper()
	dir := t.TempDir()
	key, err := keys.GetOrCreateInDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Route:    config.RouteConfig{Mode: "multi"},
		Backends: []config.BackendConfig{{Tag: "web", Type: config.BackendCustom, Address: "127.0.0.1:2001"}},
	}
	for i, tag := range []string{"main", "side"} {
		cfg.Tunnels = append(cfg.Tunnels, config.TunnelConfig{Tag: tag, Transport: tr, Backend: "web", Domain: tag + ".example.org", Port: 5310 + i,
			DNSTT: &config.DNSTTConfig{PrivateKey: key.PrivateKeyPath}, VayDNS: &config.VayDNSConfig{PrivateKey: key.PrivateKeyPath}})
	}
	cfg.Tunnels[0].Domain, cfg.Tunnels[0].Domains = domains[0], domains[1:]
	fakePrograms(t)
	calls = reverseServer(t, cfg, []string{"dnstm-main", "dnstm-side", "dnstm-dnsrouter"}, active, broken)
	server := filepath.Join(dir, "server")
	if err := os.WriteFile(server, []byte("#!/bin/sh\n[ \"$1\" = -v ] && echo v0.4.3\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DNSTM_VAYDNS_SERVER_PATH", server)
	return calls
}

// written is what the config and the unit of main say.
func written(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(config.GetConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	unit, err := os.ReadFile(service.GetServicePath("dnstm-main"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data) + string(unit)
}

// The unit, the config and the DNS router follow; only what runs restarts.
func TestTunnelDomain(t *testing.T) {
	all := []string{"dnstm-main", "dnstm-side", "dnstm-dnsrouter"}
	addFirst := func(ctx *actions.Context) error {
		ctx.Values["first"] = true
		return HandleTunnelDomainAdd(ctx)
	}
	for name, tt := range map[string]struct {
		handler        actions.Handler
		before         []string
		domain         string
		active, broken []string
		after          []string // nil: nothing changes
		restarted      string
		says           []string // also the error
	}{
		"add": {HandleTunnelDomainAdd, []string{"m.example.com"}, " m.example.net. ", all, nil, []string{"m.example.com", "m.example.net"}, "dnstm-main dnstm-dnsrouter",
			[]string{"success: Tunnel 'main' now has the domain m.example.net too", "m.example.net.  NS  ns.example.net.", "info: Check the DNS records with 'dig +trace NS m.example.net'. When they are there, share the new link: 'dnstm tunnel share -t main'. Old links go on working",
				"info: vaydns-client v0.4.3 or later uses m.example.net too once it has the new link. Older clients and apps use only the first domain of a link, m.example.com. For them: 'dnstm tunnel domain add -t main -d m.example.net --first'"}},
		"add as the first": {addFirst, []string{"m.example.com"}, "m.example.net", all, nil, []string{"m.example.net", "m.example.com"}, "dnstm-main dnstm-dnsrouter",
			[]string{"success: Tunnel 'main' now has the domain m.example.net too, as the first one", "m.example.net.  NS  ns.example.net.", "'dig +trace NS m.example.net'", "info: Everybody with the new link uses m.example.net, also older clients and apps, which use only the first domain of a link"}},
		"make the first the first": {addFirst, []string{"m.example.com", "m.example.net"}, "M.example.com", all, nil, nil, "", []string{"M.example.com is the first domain of tunnel 'main' already"}},
		"add one of another first": {addFirst, []string{"m.example.com"}, "side.example.org", all, nil, nil, "", []string{"already used by side"}},
		"add to one that is off":   {HandleTunnelDomainAdd, []string{"m.example.com"}, "m.example.net", []string{"dnstm-side"}, nil, []string{"m.example.com", "m.example.net"}, "", nil},
		"add one below the same name": {HandleTunnelDomainAdd, []string{"m.example.com"}, "new.example.com", all, nil, []string{"m.example.com", "new.example.com"}, "dnstm-main dnstm-dnsrouter",
			[]string{"warning: Tunnel 'main' has several domains below example.com."}},
		"add one below that of another": {HandleTunnelDomainAdd, []string{"m.example.com"}, "long-name.example.org", all, nil, []string{"m.example.com", "long-name.example.org"}, "dnstm-main dnstm-dnsrouter",
			[]string{"warning: The tunnels 'main' and 'side' are both below example.org.", "warning: long-name.example.org has 21 characters, the longest until now 13.", "no longer works in networks that let only short names through (at most 14 characters)"}},
		"add twice":                {HandleTunnelDomainAdd, []string{"m.example.com"}, "M.example.com", all, nil, nil, "", []string{"tunnel 'main' has the domain M.example.com already"}},
		"add one of another":       {HandleTunnelDomainAdd, []string{"m.example.com"}, "side.example.org", all, nil, nil, "", []string{"already used by side"}},
		"add one that is too long": {HandleTunnelDomainAdd, []string{"m.example.com"}, strings.Repeat("a.", 110) + "example.com", all, nil, nil, "", []string{"too long for VayDNS"}},
		"add nothing":              {HandleTunnelDomainAdd, []string{"m.example.com"}, "", all, nil, nil, "", []string{"--domain/-d is required"}},
		"remove the first": {HandleTunnelDomainRemove, []string{"m.example.com", "m.example.net"}, "M.example.com", all, nil, []string{"m.example.net"}, "dnstm-main dnstm-dnsrouter",
			[]string{"success: Tunnel 'main' no longer has the domain M.example.com", "info: m.example.net is its first domain now", "warning: Clients whose link has only M.example.com stop working. So do older clients and apps", "info: The new link: 'dnstm tunnel share -t main'"}},
		"remove another":    {HandleTunnelDomainRemove, []string{"m.example.com", "m.example.net"}, "m.example.net", all, nil, []string{"m.example.com"}, "dnstm-main dnstm-dnsrouter", nil},
		"remove the last":   {HandleTunnelDomainRemove, []string{"m.example.com"}, "m.example.com", all, nil, nil, "", []string{"m.example.com is the only domain of tunnel 'main'"}},
		"remove a stranger": {HandleTunnelDomainRemove, []string{"m.example.com", "m.example.net"}, "x.example.net", all, nil, nil, "", []string{"does not have the domain x.example.net", "It has: m.example.com, m.example.net"}},
	} {
		t.Run(name, func(t *testing.T) {
			calls := domainServer(t, config.TransportVayDNS, tt.before, tt.active, tt.broken)
			before := written(t)
			ctx, out := reverseCommand("main")
			ctx.Values["domain"] = tt.domain
			err := tt.handler(ctx)
			var hint *actions.ActionError
			if errors.As(err, &hint) {
				out.calls = append(out.calls, hint.Hint)
			}
			said := fmt.Sprintf("%s\n%v", strings.Join(out.calls, "\n"), err)
			for _, s := range tt.says {
				if !strings.Contains(said, s) {
					t.Errorf("no %q in\n%s", s, said)
				}
			}
			var restarted []string
			for _, call := range calls() {
				if name, ok := strings.CutPrefix(call, "restart "); ok {
					restarted = append(restarted, name)
				} else if strings.HasPrefix(call, "start ") || strings.HasPrefix(call, "stop ") {
					t.Errorf("systemctl %s", call)
				}
			}
			if got := strings.Join(restarted, " "); got != tt.restarted {
				t.Errorf("restarted %q, want %q", got, tt.restarted)
			}
			if tt.after == nil {
				if err == nil || written(t) != before {
					t.Errorf("%v, and now there is\n%s", err, written(t))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load()
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.Tunnels[0].AllDomains(); !slices.Equal(got, tt.after) {
				t.Errorf("config: %q", got)
			}
			var flags []string
			for _, d := range tt.after {
				flags = append(flags, `"-domain" "`+d+`"`)
			}
			if want := strings.Join(flags, " ") + ` "-upstream"`; !strings.Contains(written(t), want) {
				t.Errorf("no %s in\n%s", want, written(t))
			}
		})
	}
}

// A domain that the tunnel has already moves to the front of the link. That
// means nothing to the services, so they go on as they are.
func TestTunnelDomainToTheFront(t *testing.T) {
	calls := domainServer(t, config.TransportVayDNS, []string{"m.example.com", "u.example.com", "M.example.net"}, []string{"dnstm-main", "dnstm-dnsrouter"}, nil)
	ctx, out := reverseCommand("main")
	ctx.Values["domain"], ctx.Values["first"] = "m.example.net", true
	if err := HandleTunnelDomainAdd(ctx); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Tunnels[0].AllDomains(); !slices.Equal(got, []string{"M.example.net", "m.example.com", "u.example.com"}) || ctx.Config.Tunnels[0].Domain != got[0] {
		t.Errorf("%q, in memory %q", got, ctx.Config.Tunnels[0].AllDomains())
	}
	if got := calls(); len(got) != 0 {
		t.Errorf("systemctl %q", got)
	}
	said := strings.Join(out.calls, "\n")
	if !strings.Contains(said, "success: M.example.net is the first domain of tunnel 'main' now") || !strings.Contains(said, "info: Everybody with the new link uses M.example.net") || strings.Contains(said, "warning") {
		t.Error(said)
	}
}

// The A record names the address on which the DNS router listens, if the admin
// has chosen one.
func TestTunnelDomainRecord(t *testing.T) {
	for listen, want := range map[string]string{"203.0.113.9:53": "ns.example.net.  A  203.0.113.9", "[2001:db8::9]:53": "ns.example.net.  AAAA  2001:db8::9"} {
		domainServer(t, config.TransportVayDNS, []string{"m.example.com"}, nil, nil)
		cfg, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		cfg.Listen.Address = listen
		if err := cfg.SaveToPath(config.GetConfigPath()); err != nil {
			t.Fatal(err)
		}
		ctx, out := reverseCommand("main")
		ctx.Values["domain"] = "m.example.net"
		if err := HandleTunnelDomainAdd(ctx); err != nil {
			t.Fatal(err)
		}
		if said := strings.Join(out.calls, "\n"); !strings.Contains(said, want+"\n") {
			t.Errorf("no %q in\n%s", want, said)
		}
	}
}

// If the tunnel does not start with its new unit, all is as before.
func TestTunnelDomainUndone(t *testing.T) {
	domainServer(t, config.TransportVayDNS, []string{"m.example.com"}, []string{"dnstm-main", "dnstm-dnsrouter"}, []string{"dnstm-main"})
	before := written(t)
	ctx, _ := reverseCommand("main")
	ctx.Values["domain"] = "m.example.net"
	if err := HandleTunnelDomainAdd(ctx); err == nil || written(t) != before {
		t.Errorf("%v, and now there is\n%s", err, written(t))
	}
	if t2 := ctx.Config.GetTunnelByTag("main"); len(t2.Domains) != 0 {
		t.Errorf("the menu would show %q", t2.AllDomains())
	}
}

// A reverse tunnel gets another domain in the same way, and the way out gets to
// know it with the link.
func TestTunnelDomainReverse(t *testing.T) {
	cfg := reverseConfig("multi")
	names := []string{"dnstm-way-out", "dnstm-reverse@way-out", "dnstm-dnsrouter"}
	calls := reverseServer(t, cfg, names, names, nil)
	fakePrograms(t)
	dir := t.TempDir()
	key, err := keys.GetOrCreateInDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	server := filepath.Join(dir, "server")
	if err := os.WriteFile(server, []byte("#!/bin/sh\necho v0.4.3\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DNSTM_VAYDNS_SERVER_PATH", server)
	cfg.Tunnels[1].VayDNS = &config.VayDNSConfig{PrivateKey: key.PrivateKeyPath}
	if err := cfg.SaveToPath(config.GetConfigPath()); err != nil {
		t.Fatal(err)
	}
	ctx, out := reverseCommand("way-out")
	ctx.Values["domain"] = "very-long-name.example.net"
	if err := HandleTunnelDomainAdd(ctx); err != nil {
		t.Fatal(err)
	}
	said := strings.Join(out.calls, "\n")
	if !strings.Contains(said, "info: Check the DNS records with 'dig +trace NS very-long-name.example.net'. When they are there, show the new link here: 'dnstm reverse share -t way-out'. Then join with it on each way out: 'dnstm reverse join'. Until then, a way out goes on with the domains that it has") || strings.Contains(said, "--first") || strings.Contains(said, "characters") || !slices.Contains(calls(), "restart dnstm-way-out") {
		t.Errorf("%s\n%q", said, calls())
	}
	link, _, err := shareLinks(ctx.Config.GetTunnelByTag("way-out"), ctx.Config.GetBackendByTag("own"), clientcfg.GenerateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if exit, err := actions.ParseReverseLink(link); err != nil || !slices.Equal(exit.AllDomains(), []string{"way-out.example.com", "very-long-name.example.net"}) {
		t.Errorf("%+v, %v", exit, err)
	}
	// On the way out, there is nothing to change.
	ctx, _ = reverseCommand("home")
	ctx.Values["domain"] = "h.example.net"
	if err := HandleTunnelDomainAdd(ctx); err == nil || !strings.Contains(err.Error(), "this server is the way out in 'home'") {
		t.Errorf("way out: %v", err)
	}
}

// DNSTT and Slipstream take one domain: the commands and a file with more are
// refused, and change nothing. A tunnel with one has no trace of the feature.
func TestOtherTransportsKeepOneDomain(t *testing.T) {
	for _, tr := range []config.TransportType{config.TransportDNSTT, config.TransportSlipstream} {
		t.Run(string(tr), func(t *testing.T) {
			calls := domainServer(t, tr, []string{"m.example.com"}, []string{"dnstm-main", "dnstm-dnsrouter"}, nil)
			before := written(t)
			for name, handler := range map[string]actions.Handler{"add": HandleTunnelDomainAdd, "remove": HandleTunnelDomainRemove} {
				ctx, _ := reverseCommand("main")
				ctx.Values["domain"] = "m.example.net"
				if err := handler(ctx); err == nil || !strings.Contains(err.Error(), "only VayDNS tunnels can have several domains") {
					t.Errorf("%s: %v", name, err)
				}
			}
			file := strings.Replace(string(fileConfig(tr, "null")), `"domain": "n.example.com"`, `"domain": "n.example.com", "domains": ["n.example.net"]`, 1)
			want := fmt.Sprintf("tunnel 'new': the transport %s takes only one domain", tr)
			if _, err := loadFile(t, []byte(file)); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("config load: %v", err)
			}
			path := filepath.Join(t.TempDir(), "new.json")
			if err := os.WriteFile(path, []byte(file), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, _ := reverseCommand("")
			ctx.Args = []string{path}
			if err := HandleConfigValidate(ctx); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("config validate: %v", err)
			}
			if got := calls(); len(got) != 0 || written(t) != before {
				t.Errorf("these changed something: %q\n%s", got, written(t))
			}
			if strings.Contains(before, "domains") {
				t.Errorf("the config has %s", before)
			}
			cfg, err := config.Load()
			if err != nil {
				t.Fatal(err)
			}
			encoded, readable, err := shareLinks(&cfg.Tunnels[0], &cfg.Backends[0], clientcfg.GenerateOptions{NoCert: true})
			if err != nil {
				t.Fatal(err)
			}
			if c, err := clientcfg.DecodeReverse(encoded); err != nil || c.Transport.Domains != nil || !strings.HasPrefix(readable, "dnst://m.example.com/"+string(tr)+"/custom") || strings.Contains(readable, "domains") {
				t.Errorf("the links: %+v, %s, %v", c, readable, err)
			}
			ctx, out := reverseCommand("main")
			if err := errors.Join(HandleTunnelList(ctx), HandleTunnelStatus(ctx)); err != nil {
				t.Fatal(err)
			}
			if said := strings.Join(out.calls, "\n"); !strings.Contains(said, "\nDomain:    m.example.com\n") || strings.Contains(said, "+1") || strings.Contains(said, "omains:") {
				t.Errorf("list and status:\n%s", said)
			}
		})
	}
}

// Lists have room for the first domain; the details name all.
func TestSeveralDomainsShown(t *testing.T) {
	domainServer(t, config.TransportVayDNS, []string{"m.example.com", "m.example.net"}, []string{"dnstm-main", "dnstm-dnsrouter"}, nil)
	for name, tt := range map[string]struct {
		handler actions.Handler
		want    []string
	}{
		"tunnel list":   {HandleTunnelList, []string{fmt.Sprintf("%-20s Running", "m.example.com +1")}},
		"tunnel status": {HandleTunnelStatus, []string{"Domains:   m.example.com, m.example.net\n"}},
	} {
		ctx, out := reverseCommand("main")
		if err := tt.handler(ctx); err != nil {
			t.Fatal(err)
		}
		for _, want := range tt.want {
			if said := strings.Join(out.calls, "\n"); !strings.Contains(said, want) {
				t.Errorf("%s: no %q in\n%s", name, want, said)
			}
		}
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := domainLines(cfg, &cfg.Tunnels[0]); !slices.Equal(got, []string{"└─ m.example.com → 127.0.0.1:5310", "└─ m.example.net → 127.0.0.1:5310"}) {
		t.Errorf("router status: %q", got)
	}
	exit := config.ExitConfig{Tag: "home", Domain: "h.example.com", Domains: []string{"h.example.net"}}
	r := &ReverseTunnel{Tag: "home", Domains: exit.AllDomains(), Exit: &exit, Units: []ReverseUnit{{Name: reversesvc.ServiceName("home")}}}
	if got := reverseInfo(cfg, r).Sections[0].Rows[1]; got.Key != "Domains" || got.Value != "h.example.com, h.example.net" {
		t.Errorf("reverse status: %+v", got)
	}
}
