package actions

import (
	"fmt"

	"github.com/net2share/dnstm/internal/config"
)

// LongDomainWarning is what a new tunnel gets if its domain is too long for
// networks that let only short names through, or "".
func LongDomainWarning(t *config.TunnelConfig) string {
	length, most, byID := longDomain(t)
	switch {
	case most == 0:
		return ""
	case byID:
		return fmt.Sprintf("In networks that let only short names through, this tunnel does not work with a client ID size of %d. Without --clientid-size, it works there with the domain %s.", t.VayDNS.ClientIDSize, t.Domain)
	}
	return fmt.Sprintf("The domain %s has %d characters. In networks that let only short names through, VayDNS works with at most %d. If people there need this tunnel, take a shorter domain.", t.Domain, length, most)
}

// LongDomainNote says the same about a tunnel that is there already.
func LongDomainNote(t *config.TunnelConfig) string {
	length, most, byID := longDomain(t)
	switch {
	case most == 0:
		return ""
	case byID:
		return fmt.Sprintf("Networks that let only short names through: this tunnel does not work there, as its client ID size is %d. Remove clientid_size from the config and share the link again. Its domain is short enough.", t.VayDNS.ClientIDSize)
	}
	return fmt.Sprintf("Networks that let only short names through: this tunnel does not work there. Its domain has %d characters, and at most %d are possible.", length, most)
}

// longDomain returns how long the domain of a VayDNS tunnel is, and can be for
// such a network, or 0, 0 if there is nothing to say: also if no domain at all
// would help. byID: it would be short enough without a client ID size.
func longDomain(t *config.TunnelConfig) (length, most int, byID bool) {
	if t.Transport != config.TransportVayDNS {
		return 0, 0, false
	}
	length, most = len(config.NormalizeDomain(t.Domain)), t.VayDNS.MaxShortDomain()
	if length <= most {
		return 0, 0, false
	}
	return length, most, length <= (*config.VayDNSConfig)(nil).MaxShortDomain()
}
