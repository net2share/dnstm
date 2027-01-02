package actions

import (
	"fmt"
	"slices"

	"github.com/net2share/dnstm/internal/config"
)

// LongDomainWarning is what a new tunnel gets if its domain is too long for
// networks that let only short names through, or "".
func LongDomainWarning(t *config.TunnelConfig) string {
	domain, most, byID := longDomain(t)
	switch {
	case most == 0:
		return ""
	case byID:
		return fmt.Sprintf("In networks that let only short names through, this tunnel does not work with a client ID size of %d. Without --clientid-size, it works there with the domain %s.", t.VayDNS.ClientIDSize, domain)
	}
	return fmt.Sprintf("The domain %s has %d characters. In networks that let only short names through, VayDNS works with at most %d. If people there need this tunnel, take a shorter domain.", domain, len(domain), most)
}

// LongDomainNote says the same about a tunnel that is there already.
func LongDomainNote(t *config.TunnelConfig) string {
	domain, most, byID := longDomain(t)
	switch {
	case most == 0:
		return ""
	case byID:
		return fmt.Sprintf("Networks that let only short names through: this tunnel does not work there, as its client ID size is %d. Remove clientid_size from the config and share the link again. Its domain is short enough.", t.VayDNS.ClientIDSize)
	}
	its := "Its domain"
	if len(t.Domains) > 0 {
		its = "Its longest domain"
	}
	return fmt.Sprintf("Networks that let only short names through: this tunnel does not work there. %s has %d characters, and at most %d are possible.", its, len(domain), most)
}

// LongerDomainWarning says what one more domain does to the tunnel tag if it is
// longer than those it has, or "". All packets of vaydns-client have one size,
// which has to fit the longest domain.
func LongerDomainWarning(cfg *config.Config, tag, domain string) string {
	if cfg == nil || cfg.GetTunnelByTag(tag) == nil {
		return ""
	}
	before := cfg.GetTunnelByTag(tag)
	after, now := *before, longest(before)
	after.Domains = append(slices.Clone(before.Domains), config.NormalizeDomain(domain))
	_, wasLong, _ := longDomain(before)
	_, most, _ := longDomain(&after)
	shutOut := wasLong == 0 && most > 0
	// The client of a reverse tunnel sends longer names, and is not in the
	// restricted network.
	if cfg.IsReverse(before) || !shutOut && !config.MuchLessRoom(longest(&after), now) {
		return ""
	}
	// Short, as it has to fit on a phone.
	what := ""
	if shutOut {
		what = fmt.Sprintf(", and no longer works in networks that let only short names through (at most %d characters)", most)
	}
	return fmt.Sprintf("%s has %d characters, the longest until now %d. The longest one sets the size of all packets: the tunnel gets slower for everybody with the new link%s.", longest(&after), len(longest(&after)), len(now), what)
}

func longest(t *config.TunnelConfig) string {
	return slices.MaxFunc(config.NormalizeDomains(t.AllDomains()), func(a, b string) int { return len(a) - len(b) })
}

// longDomain returns the longest domain of a VayDNS tunnel, which decides for
// all of them, and how long it can be for such a network, or "", 0 if there is
// nothing to say: also if no domain at all would help. byID: it would be short
// enough without a client ID size.
func longDomain(t *config.TunnelConfig) (domain string, most int, byID bool) {
	if t.Transport != config.TransportVayDNS {
		return "", 0, false
	}
	domain = longest(t)
	most = t.VayDNS.MaxShortDomain()
	if len(domain) <= most {
		return "", 0, false
	}
	return domain, most, len(domain) <= (*config.VayDNSConfig)(nil).MaxShortDomain()
}
