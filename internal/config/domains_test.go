package config

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// severalDomains is a config with a tunnel that has these domains, beside one
// that has t.example.org and u.example.org.
func severalDomains(tr TransportType, domains ...string) *Config {
	return &Config{
		Listen:   ListenConfig{Address: DefaultListenAddress},
		Route:    RouteConfig{Mode: "multi"},
		Backends: []BackendConfig{{Tag: "socks", Type: BackendSOCKS, Address: "127.0.0.1:1080"}},
		Tunnels: []TunnelConfig{
			{Tag: "other", Transport: TransportVayDNS, Backend: "socks", Domain: "t.example.org", Domains: []string{"u.example.org"}, Port: 5310},
			{Tag: "main", Transport: tr, Backend: "socks", Domain: domains[0], Domains: domains[1:], Port: 5311, VayDNS: &VayDNSConfig{}},
		},
	}
}

func TestSeveralDomains(t *testing.T) {
	long := strings.Repeat("b.", 110) + "example.com"
	many := []string{"m.example.com"}
	for i := range MaxDomains {
		many = append(many, fmt.Sprintf("m%d.example.com", i))
	}
	for name, tt := range map[string]struct {
		domains []string
		want    string // the error, or ""
	}{
		"good":                        {[]string{"a.example.com", "b.example.com", "a.example.net", "ba.example.com"}, ""},
		"as many as possible":         {many[:MaxDomains], ""},
		"too many":                    {many, "it has 9 domains, and can have at most 8"},
		"not a name":                  {[]string{"a.example.com", "b"}, "invalid domain: \"b\""},
		"empty":                       {[]string{"a.example.com", ""}, "invalid domain: \"\""},
		"twice":                       {[]string{"a.example.com", "b.example.com", "A.example.com"}, "it has the domain A.example.com twice"},
		"below another":               {[]string{"a.example.com", "b.A.example.com"}, "the domain b.A.example.com is below a.example.com"},
		"above another":               {[]string{"b.a.example.com", "a.example.com"}, "the domain b.a.example.com is below a.example.com"},
		"the first of another":        {[]string{"a.example.com", "T.example.org"}, "domain 'T.example.org' already used by other as 't.example.org'"},
		"a further one of another":    {[]string{"a.example.com", "u.example.org"}, "domain 'u.example.org' already used by other"},
		"first one, one of another's": {[]string{"u.example.org"}, "domain 'u.example.org' already used by other"},
		"too long":                    {[]string{"a.example.com", long}, "is too long for VayDNS"},
	} {
		cfg := severalDomains(TransportVayDNS, tt.domains...)
		err := cfg.Validate()
		if err == nil {
			err = cfg.CheckUsable()
		}
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), "tunnel 'main': ") || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s: %v", name, err)
		}
		// The same for a way out, which has no other tunnels beside it.
		exit := ExitConfig{Tag: "x", Domain: tt.domains[0], Domains: tt.domains[1:], PubKey: strings.Repeat("0a", 32), Secret: strings.Repeat("0a", 32)}
		if err := exit.Check(); (err != nil) != (tt.want != "" && !strings.Contains(tt.want, "already used")) {
			t.Errorf("%s, way out: %v", name, err)
		}
	}
	// In single mode, tunnels may have the same domain, and go together in
	// multi mode only without it.
	cfg := severalDomains(TransportVayDNS, "a.example.com", "u.example.org")
	cfg.Route.Mode = "single"
	if err := cfg.Validate(); err != nil {
		t.Error(err)
	}
	if a, b, domain := SameDomain(cfg.Tunnels); a == nil || a.Tag != "other" || b.Tag != "main" || domain != "u.example.org" {
		t.Errorf("SameDomain: %v, %v, %s", a, b, domain)
	}
	// The record types that hold a name have a limit of their own.
	cfg = severalDomains(TransportVayDNS, "a.example.com", strings.Repeat("a.", 55)+"example.com")
	cfg.Tunnels[1].VayDNS.RecordType = "cname"
	if err := cfg.CheckUsable(); err == nil || !strings.Contains(err.Error(), "too long for the record type cname") {
		t.Errorf("cname: %v", err)
	}
}

func TestMuchLessRoom(t *testing.T) {
	// Bytes of data in a query, from the documentation of VayDNS: 26 with 10
	// characters, 23 with 14, 22 with 15, 19 with 20, 13 with 30.
	for _, tt := range []struct {
		domain, other int
		want          bool
	}{{14, 10, false}, {15, 10, true}, {20, 15, false}, {30, 20, true}, {10, 10, false}, {10, 30, false}, {80, 60, true}} {
		if got := MuchLessRoom(strings.Repeat("a", tt.domain), strings.Repeat("a", tt.other)); got != tt.want {
			t.Errorf("%d after %d characters: %v", tt.domain, tt.other, got)
		}
	}
}

// The other transports take one domain, and nothing about them changes.
func TestOneDomainForOtherTransports(t *testing.T) {
	for _, tr := range []TransportType{TransportDNSTT, TransportSlipstream} {
		err := severalDomains(tr, "a.example.com", "b.example.com").Validate()
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("tunnel 'main': the transport %s takes only one domain", tr)) {
			t.Errorf("%s: %v", tr, err)
		}
		cfg := severalDomains(tr, "a.example.com")
		data, _ := json.Marshal(cfg.Tunnels[1])
		if err := cfg.Validate(); err != nil || strings.Contains(string(data), "domains") {
			t.Errorf("%s: %v, %s", tr, err, data)
		}
	}
}

func TestNormalizeDomains(t *testing.T) {
	cfg, err := Parse([]byte(`{"tunnels": [{"domain": "a.example.com.", "domains": [" b.example.com. "]}, {"domain": "c.example.com", "domains": []}], "exits": [{"domain": "d.example.com", "domains": ["e.example.com."]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Concat(cfg.Tunnels[0].AllDomains(), cfg.Tunnels[1].AllDomains(), cfg.Exits[0].AllDomains()); !slices.Equal(got, []string{"a.example.com", "b.example.com", "c.example.com", "d.example.com", "e.example.com"}) {
		t.Errorf("%q", got)
	}
}

// Every domain counts for the advice about registered domains.
func TestRegisteredDomainsOfSeveral(t *testing.T) {
	cfg := severalDomains(TransportVayDNS, "a.example.com", "b.example.net", "c.example.net", "d.example.org")
	all := cfg.SharedDomains()
	if len(all) != 1 || all[0].Domain != "example.org" || len(all[0].Tunnels) != 2 {
		t.Errorf("SharedDomains: %+v", all)
	}
	if s := cfg.SharedWith("x.example.net"); len(s.Tunnels) != 1 || s.Tunnels[0].DomainBelow(s.Domain) != "b.example.net" {
		t.Errorf("SharedWith: %+v", s)
	}
	if s := cfg.SharedWith("C.example.net"); len(s.Tunnels) != 0 {
		t.Errorf("SharedWith one that is in use: %+v", s)
	}
	if got := cfg.Tunnels[1].DoubledDomains(); !slices.Equal(got, []string{"example.net"}) {
		t.Errorf("DoubledDomains: %q", got)
	}
}
