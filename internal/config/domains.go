package config

import (
	"fmt"
	"slices"
	"strings"
)

// MaxDomains is how many domains one tunnel can have.
const MaxDomains = 8

// TakesSeveralDomains reports whether a tunnel of this transport can have more
// than one domain.
func TakesSeveralDomains(t TransportType) bool { return t == TransportVayDNS }

// AllDomains returns every domain of the tunnel, the first one first.
func (t *TunnelConfig) AllDomains() []string { return append([]string{t.Domain}, t.Domains...) }

// AllDomains returns every domain of the tunnel, the first one first.
func (e *ExitConfig) AllDomains() []string { return append([]string{e.Domain}, e.Domains...) }

// ShortDomains names the domains of a tunnel where there is no room for all.
func ShortDomains(domains []string) string {
	if len(domains) > 1 {
		return fmt.Sprintf("%s +%d", domains[0], len(domains)-1)
	}
	return domains[0]
}

// NormalizeDomains is NormalizeDomain for a list.
func NormalizeDomains(domains []string) (out []string) {
	for _, d := range domains {
		out = append(out, NormalizeDomain(d))
	}
	return out
}

// HasDomain reports whether the name is in the list. DNS names ignore case.
func HasDomain(domains []string, name string) bool {
	return slices.ContainsFunc(domains, func(d string) bool { return strings.EqualFold(d, name) })
}

// checkDomains checks the domains of one tunnel.
func checkDomains(domains []string) error {
	if len(domains) > MaxDomains {
		return fmt.Errorf("it has %d domains, and can have at most %d", len(domains), MaxDomains)
	}
	for i, d := range domains {
		if err := ValidateDomain(d); err != nil {
			return fmt.Errorf("invalid domain: %w", err)
		}
		if HasDomain(domains[:i], d) {
			return fmt.Errorf("it has the domain %s twice", d)
		}
		for _, other := range domains[:i] {
			lower, upper := d, other
			if len(lower) < len(upper) {
				lower, upper = upper, lower
			}
			// Resolvers send the queries for both to the server of the upper
			// one, and vaydns-server cannot always tell them apart.
			if strings.HasSuffix(strings.ToLower(lower), "."+strings.ToLower(upper)) {
				return fmt.Errorf("the domain %s is below %s, which the tunnel has too: use only one of them, or names beside each other", lower, upper)
			}
		}
	}
	return nil
}

// domainOwner returns the tunnel that has this domain, and how it is written
// there, or nil.
func domainOwner(tunnels []TunnelConfig, domain string) (owner *TunnelConfig, as string) {
	for i := range tunnels {
		for _, d := range tunnels[i].AllDomains() {
			if strings.EqualFold(d, domain) {
				return &tunnels[i], d
			}
		}
	}
	return nil, ""
}

// SameDomain returns two tunnels that have the same domain, or nil. Multi mode
// routes by domain, so they cannot run together there.
func SameDomain(tunnels []TunnelConfig) (first, second *TunnelConfig, domain string) {
	for i := range tunnels {
		for _, d := range tunnels[i].AllDomains() {
			if other, _ := domainOwner(tunnels[:i], d); other != nil {
				return other, &tunnels[i], d
			}
		}
	}
	return nil, nil, ""
}

// WithDomains returns a copy of c in which the tunnel tag has these domains. It
// refuses what is not valid or can never work.
func (c *Config) WithDomains(tag string, domains []string) (*Config, error) {
	updated := *c
	updated.Tunnels = slices.Clone(c.Tunnels)
	t := updated.GetTunnelByTag(tag)
	t.Domain, t.Domains = domains[0], slices.Clone(domains[1:])
	if err := updated.Validate(); err != nil {
		return nil, err
	}
	// One with another such value already must stay changeable.
	if err := updated.CheckTunnelUsable(t); err != nil && c.CheckTunnelUsable(c.GetTunnelByTag(tag)) == nil {
		return nil, err
	}
	return &updated, nil
}
