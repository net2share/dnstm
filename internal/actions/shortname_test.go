package actions

import (
	"testing"

	"github.com/net2share/dnstm/internal/config"
)

func TestLongDomain(t *testing.T) {
	const warning = "The domain t.mysite.example has 16 characters. In networks that let only short names through, VayDNS works with at most 14. If people there need this tunnel, take a shorter domain."
	const note = "Networks that let only short names through: this tunnel does not work there. Its domain has 16 characters, and at most 14 are possible."
	const note11 = "Networks that let only short names through: this tunnel does not work there. Its domain has 16 characters, and at most 11 are possible."
	const byID = "Networks that let only short names through: this tunnel does not work there, as its client ID size is 4. Remove clientid_size from the config and share the link again. Its domain is short enough."
	const warningByID = "In networks that let only short names through, this tunnel does not work with a client ID size of 4. Without --clientid-size, it works there with the domain t.example.com."
	for name, tt := range map[string]struct {
		transport config.TransportType
		domain    string
		settings  *config.VayDNSConfig
		want      string
	}{
		"long":          {config.TransportVayDNS, "t.mysite.example", &config.VayDNSConfig{}, note},
		"no settings":   {config.TransportVayDNS, "t.mysite.example", nil, note},
		"14":            {config.TransportVayDNS, "tt.example.com", &config.VayDNSConfig{}, ""},
		"client ID 4":   {config.TransportVayDNS, "t.example.com", &config.VayDNSConfig{ClientIDSize: 4}, byID},
		"both too long": {config.TransportVayDNS, "t.mysite.example", &config.VayDNSConfig{ClientIDSize: 4}, note11},
		"11":            {config.TransportVayDNS, "t.short.com", &config.VayDNSConfig{ClientIDSize: 4}, ""},
		"never works":   {config.TransportVayDNS, "tunnel.my-domain.example", &config.VayDNSConfig{DnsttCompat: true}, ""},
		"another kind":  {config.TransportDNSTT, "t.mysite.example", nil, ""},
		"one more kind": {config.TransportSlipstream, "t.mysite.example", nil, ""},
	} {
		tunnel := &config.TunnelConfig{Transport: tt.transport, Domain: tt.domain, VayDNS: tt.settings}
		if got := LongDomainNote(tunnel); got != tt.want {
			t.Errorf("%s: %q", name, got)
		}
		if got := LongDomainWarning(tunnel); (got != "") != (tt.want != "") || name == "long" && got != warning || name == "client ID 4" && got != warningByID {
			t.Errorf("%s: %q", name, got)
		}
	}
}
