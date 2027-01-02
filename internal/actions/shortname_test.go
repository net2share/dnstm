package actions

import (
	"strings"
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
		// With several domains, the longest one decides for all.
		tunnel.Domain, tunnel.Domains = "t.co", []string{tt.domain, "u.co"}
		if got := LongDomainNote(tunnel); got != strings.Replace(tt.want, "Its domain has", "Its longest domain has", 1) {
			t.Errorf("%s, second of three: %q", name, got)
		}
		if got := LongDomainWarning(tunnel); (got != "") != (tt.want != "") || name == "long" && got != warning || name == "client ID 4" && got != warningByID {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// One more domain that is longer makes the whole tunnel slower, or shuts it out
// of some networks. What it already has is no news.
func TestLongerDomainWarning(t *testing.T) {
	const slower = "u.my-long-name.example has 22 characters, the longest until now 16. The longest one sets the size of all packets: the tunnel gets slower for everybody with the new link."
	for name, tt := range map[string]struct {
		domain, further, want string
		backend               config.BackendType
	}{
		"slower":              {"t.mysite.example", "u.my-long-name.example", slower, config.BackendSOCKS},
		"about as long":       {"t.mysite.example", "u.mysites.example", "", config.BackendSOCKS},
		"shorter":             {"t.my-long-name.example", "t.example.com", "", config.BackendSOCKS},
		"short, and as long":  {"t.example.com", "u.example.net", "", config.BackendSOCKS},
		"too long for some":   {"tt.example.com", "ttt.example.net", "no longer works in networks that let only short names through (at most 14 characters)", config.BackendSOCKS},
		"of a reverse tunnel": {"t.example.com", "u.my-long-name.example", "", config.BackendReverse},
	} {
		cfg := &config.Config{Backends: []config.BackendConfig{{Tag: "b", Type: tt.backend}}, Tunnels: []config.TunnelConfig{{Tag: "a", Transport: config.TransportVayDNS, Backend: "b", Domain: tt.domain}}}
		if got := LongerDomainWarning(cfg, "a", tt.further); tt.want == "" && got != "" || !strings.Contains(got, tt.want) {
			t.Errorf("%s: %q", name, got)
		}
	}
}
