package menu

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/testutil"
	"github.com/net2share/dnstm/internal/ui/uitest"
)

// Only tunnels that can have several domains have the entry.
func TestDomainsEntry(t *testing.T) {
	for _, tr := range testutil.Transports(t) {
		cfg := &config.Config{Route: config.RouteConfig{Mode: "multi"}, Tunnels: []config.TunnelConfig{{Tag: "a", Transport: tr}}}
		if got := slices.Contains(tunnelOptions(cfg, "a", true, false), domainsEntry); got != (tr == config.TransportVayDNS) {
			t.Errorf("%s: %v", tr, got)
		}
	}
}

// From the page of a tunnel to its domains: adding one checks the answer and
// advises. Each has a page, to make it the first or to remove it, which asks.
func TestDomainsMenu(t *testing.T) {
	testutil.FakeServer(t, nil, nil)
	cfg := testContext("").Config
	cfg.Route = config.RouteConfig{Mode: "multi"}
	cfg.Tunnels = append(cfg.Tunnels, config.TunnelConfig{Tag: "main", Transport: config.TransportVayDNS, Backend: "web", Domain: "t.example.org", Domains: []string{"t.example.net"}, VayDNS: &config.VayDNSConfig{}})
	if err := cfg.SaveToPath(config.GetConfigPath()); err != nil {
		t.Fatal(err)
	}
	var ran []string
	fakeActions(t, actions.ActionTunnelDomainAdd, actions.ActionTunnelDomainRemove)
	for _, id := range []string{actions.ActionTunnelDomainAdd, actions.ActionTunnelDomainRemove} {
		actions.Get(id).Handler = func(ctx *actions.Context) error {
			ran = append(ran, strings.TrimSpace(fmt.Sprintln(id, ctx.GetString("tag"), ctx.GetString("domain"), ctx.GetBool("first"))))
			return nil
		}
	}
	const page, list, add = "main (Stopped, but enabled)", "Domains (main)", "Add"
	another := choose("example.org is in use already", "Use another domain").Shows("This tunnel has t.example.org").Offers("Use another domain", "Use this one anyway")
	uitest.Answer(t,
		choose(page, "Domains").Shows("VayDNS → t.example.org +1").Offers("Status", "Share", "Domains", "Logs", "Start", "Stop", "Remove", "Back"),
		choose(list, add).Shows("if one is blocked").Offers("Add", "", "t.example.org", "t.example.net", "", "Back"),
		enter("Domain", "x"), enter("Domain", "T.example.net").Shows("at least two labels"), enter("Domain", "b.example.com").Shows("has the domain T.example.net already"),
		enter("Domain", "u.example.org").Shows("already used by over-web"), another, cancel("Domain").Has("u.example.org"),
		choose(list, add), enter("Domain", "u.example.org"), choose("example.org is in use already", "Use this one anyway"),
		choose(list, add), enter("Domain", "another.example.info"),
		choose("Add a longer domain to 'main'?", "No").Shows("another.example.info has 20 characters, the longest until now 13"),
		choose(list, "t.example.net"), choose("t.example.net", "Remove").Offers("Make it the first", "Remove", "Back").Shows("A domain of the tunnel 'main'"),
		choose("Remove the domain 't.example.net'?", "No").Has("no").Shows("Clients whose link has only t.example.net stop working."),
		choose("t.example.net", "Make it the first"),
		choose(list, "t.example.org"), choose("t.example.org", "Remove").Offers("Remove", "Back"), choose("Remove the domain 't.example.org'?", "Yes").Has("no").Shows("older clients"),
		choose(list, "t.example.org"), choose("t.example.org", "Back"),
		choose(list, "Back"),
		choose(page, "Back").Has("domains"))
	if err := runTunnelManageMenu("main"); err != errCancelled {
		t.Error(err)
	}
	if want := []string{"tunnel.domain.add main u.example.org false", "tunnel.domain.add main t.example.net true", "tunnel.domain.remove main t.example.org true"}; !slices.Equal(ran, want) {
		t.Errorf("ran %q, want %q", ran, want)
	}
}
