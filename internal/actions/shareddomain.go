package actions

import (
	"fmt"
	"slices"
	"strings"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/go-corelib/tui"
)

// All texts about tunnels below one registered domain are in this file. In our
// tests with a large public DNS resolver and two busy tunnels below one
// domain, it stopped answering for both for about 15 minutes.

// SharedDomainNote says in one line which tunnels share a registered domain,
// and what can happen to them.
func SharedDomainNote(s config.SharedDomain) string {
	how, whom := "both", "both"
	if len(s.Tunnels) > 2 {
		how, whom = "all", "all of them"
	}
	return fmt.Sprintf("Tunnels %s are %s below %s: if they are busy, DNS resolvers can stop answering for %s", tagList(s.Tunnels), how, s.Domain, whom)
}

// WithSharedDomains adds a line for each registered domain that these tunnels
// share to the text of a question.
func WithSharedDomains(text string, tunnels []config.TunnelConfig) string {
	for _, s := range config.SharedDomains(tunnels) {
		text += "\n" + SharedDomainNote(s)
	}
	return text
}

// NewSharedDomainWarning is the warning about the domain of a new tunnel on
// the command line, or "".
func NewSharedDomainWarning(cfg *config.Config, t *config.TunnelConfig) string {
	s := cfg.SharedWith(t.Domain)
	if len(s.Tunnels) == 0 {
		return ""
	}
	how := "both"
	if len(s.Tunnels) > 1 {
		how = "all"
	}
	return fmt.Sprintf("The tunnels %s are %s below %s. Large DNS resolvers count all queries below it together. %s",
		tagList(append([]config.TunnelConfig{*t}, s.Tunnels...)), how, s.Domain, whySharedDomain(cfg, s))
}

// AdviseDomain is what the menu asks about the domain of a new tunnel, or nil.
// Yes is to use another one. The text has room on a screen of 40x20.
func AdviseDomain(cfg *config.Config, domain string) *tui.ConfirmConfig {
	if cfg == nil {
		return nil
	}
	s := cfg.SharedWith(domain)
	if len(s.Tunnels) == 0 {
		return nil
	}
	first := s.Tunnels[0]
	who := fmt.Sprintf("Tunnel '%s' has %s. Large DNS resolvers count the queries for both together.", first.Tag, first.DomainBelow(s.Domain))
	if n := len(s.Tunnels); n > 1 {
		who = fmt.Sprintf("%d tunnels are below it, such as '%s'. Large DNS resolvers count the queries for all of them together.", n, first.Tag)
	}
	return askForAnotherDomain(s.Domain, who+" "+whySharedDomain(cfg, s))
}

func askForAnotherDomain(registered, why string) *tui.ConfirmConfig {
	return &tui.ConfirmConfig{
		Title:       registered + " is in use already",
		Description: why,
		Affirmative: "Use another domain",
		Negative:    "Use this one anyway",
		Default:     true,
	}
}

// AdviseFurtherDomain is AdviseDomain for one more domain of the tunnel tag.
func AdviseFurtherDomain(cfg *config.Config, tag, domain string) *tui.ConfirmConfig {
	if cfg == nil || cfg.GetTunnelByTag(tag) == nil {
		return nil
	}
	registered := config.RegisteredDomain(domain)
	if own := cfg.GetTunnelByTag(tag).DomainBelow(registered); own != "" {
		return askForAnotherDomain(registered, fmt.Sprintf("This tunnel has %s. Large DNS resolvers count the queries for both together, and both can be blocked together. Better use another domain that you have registered. Another name below %s helps little.", own, registered))
	}
	return AdviseDomain(otherTunnels(cfg, tag), domain)
}

// FurtherDomainWarnings are the warnings about one more domain of the tunnel tag
// on the command line.
func FurtherDomainWarnings(cfg *config.Config, tag, domain string) (warnings []string) {
	if registered := config.RegisteredDomain(domain); cfg.GetTunnelByTag(tag).DomainBelow(registered) != "" {
		warnings = append(warnings, DoubledDomainNote(tag, registered))
	}
	if w := NewSharedDomainWarning(otherTunnels(cfg, tag), &config.TunnelConfig{Tag: tag, Domain: domain}); w != "" {
		warnings = append(warnings, w)
	}
	if w := LongerDomainWarning(cfg, tag, domain); w != "" {
		warnings = append(warnings, w)
	}
	return warnings
}

// DoubledDomainNote says that several domains of one tunnel are below one
// registered domain.
func DoubledDomainNote(tag, registered string) string {
	return fmt.Sprintf("Tunnel '%s' has several domains below %s. Large DNS resolvers count the queries for them together, and they can be blocked together. Better use domains that you have registered separately", tag, registered)
}

// otherTunnels returns cfg without the tunnel tag.
func otherTunnels(cfg *config.Config, tag string) *config.Config {
	others := *cfg
	others.Tunnels = slices.DeleteFunc(slices.Clone(cfg.Tunnels), func(t config.TunnelConfig) bool { return t.Tag == tag })
	return &others
}

// whySharedDomain says what can happen to a new tunnel and those in s, and
// what to do instead.
func whySharedDomain(cfg *config.Config, s config.SharedDomain) string {
	busy, whom := "both tunnels are busy", "both"
	many, single := len(s.Tunnels) > 1, cfg.IsSingleMode() // where they do not run together yet
	switch {
	case many && single:
		busy, whom = "they run and are busy", "all of them"
	case many:
		busy, whom = "they are busy", "all of them"
	case single:
		busy = "both run and are busy"
	}
	return fmt.Sprintf("If %s, a resolver can stop answering for %s, in our tests for about 15 minutes. Better use another domain that you have registered. Another name below %s does not help.", busy, whom, s.Domain)
}

// tagList names tunnels in a sentence: 'a', 'b' and 'c'.
func tagList(tunnels []config.TunnelConfig) string {
	var tags []string
	for _, t := range tunnels {
		tags = append(tags, "'"+t.Tag+"'")
	}
	last := len(tags) - 1
	return strings.Join(tags[:last], ", ") + " and " + tags[last]
}
