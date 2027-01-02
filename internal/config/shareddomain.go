package config

import (
	"slices"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// RegisteredDomain returns the part of a name that somebody has registered: its
// public ending and one label more, such as example.co.uk for t.example.co.uk.
// The endings of providers that give names to their customers, such as
// github.io, count as public ones. The names below them belong to different
// people, and a resolver that counted them together would let one of these
// people stop the others. A name that is itself an ending stands for itself.
func RegisteredDomain(name string) string {
	name = strings.ToLower(NormalizeDomain(name))
	if domain, err := publicsuffix.EffectiveTLDPlusOne(name); err == nil {
		return domain
	}
	return name
}

// SharedDomain is a registered domain with several tunnels below it. Large
// public DNS resolvers count the queries for all of them together, and can stop
// answering for the whole domain when there are too many.
type SharedDomain struct {
	Domain  string
	Tunnels []TunnelConfig
}

// registered returns the registered domain of each domain of the tunnel.
func (t *TunnelConfig) registered() (names []string) {
	for _, d := range t.AllDomains() {
		names = append(names, RegisteredDomain(d))
	}
	return names
}

// DomainBelow returns the first domain of the tunnel that is below this
// registered one, or "".
func (t *TunnelConfig) DomainBelow(registered string) string {
	if i := slices.Index(t.registered(), registered); i >= 0 {
		return t.AllDomains()[i]
	}
	return ""
}

// DoubledDomains returns the registered domains below which the tunnel itself
// has several domains.
func (t *TunnelConfig) DoubledDomains() (doubled []string) {
	names := t.registered()
	for i, name := range names {
		if slices.Contains(names[:i], name) && !slices.Contains(doubled, name) {
			doubled = append(doubled, name)
		}
	}
	return doubled
}

// SharedDomains returns the registered domains that these tunnels share.
func SharedDomains(tunnels []TunnelConfig) []SharedDomain {
	var all []SharedDomain
	for _, t := range tunnels {
		names := t.registered()
		for n, domain := range names {
			if slices.Contains(names[:n], domain) {
				continue
			}
			i := slices.IndexFunc(all, func(s SharedDomain) bool { return s.Domain == domain })
			if i < 0 {
				i = len(all)
				all = append(all, SharedDomain{Domain: domain})
			}
			all[i].Tunnels = append(all[i].Tunnels, t)
		}
	}
	return slices.DeleteFunc(all, func(s SharedDomain) bool { return len(s.Tunnels) < 2 })
}

// SharedDomains returns the registered domains that tunnels share which run at
// the same time. In single mode, only one runs.
func (c *Config) SharedDomains() []SharedDomain {
	if !c.IsMultiMode() {
		return nil
	}
	return SharedDomains(c.together())
}

// SharedWith returns the tunnels that share the registered domain of a new one
// with this domain. One with the very same domain never runs beside it.
func (c *Config) SharedWith(domain string) SharedDomain {
	shared := SharedDomain{Domain: RegisteredDomain(domain)}
	for _, t := range c.together() {
		if t.DomainBelow(shared.Domain) != "" && !HasDomain(t.AllDomains(), NormalizeDomain(domain)) {
			shared.Tunnels = append(shared.Tunnels, t)
		}
	}
	return shared
}

// together returns the tunnels that run together in multi mode. In single mode
// these are all, as a switch to multi mode also starts those that are off.
func (c *Config) together() []TunnelConfig {
	return slices.DeleteFunc(slices.Clone(c.Tunnels), func(t TunnelConfig) bool { return c.IsMultiMode() && !t.IsEnabled() })
}
