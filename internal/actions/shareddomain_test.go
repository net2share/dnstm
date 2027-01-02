package actions

import (
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/go-corelib/tui"
)

// sharing is a config in multi mode with these tunnels below example.com.
func sharing(tags ...string) *config.Config {
	cfg := &config.Config{Route: config.RouteConfig{Mode: "multi"}}
	for _, tag := range tags {
		cfg.Tunnels = append(cfg.Tunnels, config.TunnelConfig{Tag: tag, Domain: tag + ".example.com"})
	}
	return cfg
}

func TestSharedDomainNote(t *testing.T) {
	for want, cfg := range map[string]*config.Config{
		"Tunnels 'a' and 'b' are both below example.com: if they are busy, DNS resolvers can stop answering for both":            sharing("a", "b"),
		"Tunnels 'a', 'b' and 'c' are all below example.com: if they are busy, DNS resolvers can stop answering for all of them": sharing("a", "b", "c"),
	} {
		if got := SharedDomainNote(cfg.SharedDomains()[0]); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}

func TestNewSharedDomainWarning(t *testing.T) {
	const end = ", in our tests for about 15 minutes. Better use another domain that you have registered. Another name below example.com does not help."
	tunnel := &config.TunnelConfig{Tag: "new", Domain: "n.example.com"}
	for want, cfg := range map[string]*config.Config{
		"The tunnels 'new' and 'a' are both below example.com. Large DNS resolvers count all queries below it together. If both tunnels are busy, a resolver can stop answering for both" + end:    sharing("a"),
		"The tunnels 'new', 'a' and 'b' are all below example.com. Large DNS resolvers count all queries below it together. If they are busy, a resolver can stop answering for all of them" + end: sharing("a", "b"),
		"": sharing(),
	} {
		if got := NewSharedDomainWarning(cfg, tunnel); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}

// The question fits on a screen of 40x20: below its title, there is room for 10
// lines of 34 characters. It is not asked without need.
func TestAdviseDomain(t *testing.T) {
	ordinary := sharing("tunnel-1", "tunnel-2", "tunnel-3")
	for i := range ordinary.Tunnels {
		ordinary.Tunnels[i].Domain = ordinary.Tunnels[i].Tag + ".my-domain.co.uk"
	}
	for _, tt := range []struct {
		cfg          *config.Config
		domain       string
		title, start string
	}{
		{sharing("t"), "n.example.com", "example.com is in use already", "Tunnel 't' has t.example.com. Large DNS resolvers count the queries for both together. If both tunnels are busy"},
		{sharing("t", "u", "v"), "n.example.com", "example.com is in use already", "3 tunnels are below it, such as 't'. Large DNS resolvers count the queries for all of them together. If they are busy"},
		{ordinary, "n.my-domain.co.uk", "my-domain.co.uk is in use already", "3 tunnels"},
		{&config.Config{Route: ordinary.Route, Tunnels: ordinary.Tunnels[:1]}, "n.my-domain.co.uk", "my-domain.co.uk is in use already", "Tunnel 'tunnel-1' has tunnel-1.my-domain.co.uk."},
		{&config.Config{Tunnels: ordinary.Tunnels[:1]}, "n.my-domain.co.uk", "my-domain.co.uk is in use already", "Tunnel 'tunnel-1' has tunnel-1.my-domain.co.uk. Large DNS resolvers count the queries for both together. If both run and are busy"},
		{&config.Config{Tunnels: ordinary.Tunnels}, "n.my-domain.co.uk", "my-domain.co.uk is in use already", "3 tunnels are below it, such as 'tunnel-1'. Large DNS resolvers count the queries for all of them together. If they run and are busy"},
	} {
		got := AdviseDomain(tt.cfg, tt.domain)
		if got == nil || got.Title != tt.title || !strings.HasPrefix(got.Description, tt.start) || !got.Default {
			t.Errorf("%s: %+v", tt.domain, got)
			continue
		}
		if lines := strings.Count(tui.WarnStyle.Width(34).Render(got.Description), "\n") + 1; lines > 10 {
			t.Errorf("%d lines: %s", lines, got.Description)
		}
	}
	for _, got := range []*tui.ConfirmConfig{AdviseDomain(sharing("t"), "n.example.net"), AdviseDomain(nil, "n.example.com")} {
		if got != nil {
			t.Errorf("asked without need: %+v", got)
		}
	}
}
