package config

import (
	"fmt"
	"strings"
	"testing"
)

func TestRegisteredDomain(t *testing.T) {
	for name, want := range map[string]string{
		"t.example.com":            "example.com",
		"a.b.example.com":          "example.com",
		"example.com":              "example.com",
		" T.Example.COM. ":         "example.com",
		"t.example.co.uk":          "example.co.uk",
		"t.co.uk":                  "t.co.uk",
		"co.uk":                    "co.uk",
		"com":                      "com",
		"localhost":                "localhost",
		"":                         "",
		"t.home.github.io":         "home.github.io",
		"home.github.io":           "home.github.io",
		"github.io":                "github.io",
		"t.mine.dyndns.org":        "mine.dyndns.org",
		"t.tunnel.internal":        "tunnel.internal",
		"t.xn--d1acpjx3f.xn--p1ai": "xn--d1acpjx3f.xn--p1ai",
	} {
		if got := RegisteredDomain(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

// domains are tunnels with these domains, and the tags a, b, c, ... One with a
// minus before it is off.
func domains(names ...string) []TunnelConfig {
	var tunnels []TunnelConfig
	for i, name := range names {
		name, off := strings.CutPrefix(name, "-")
		on := !off
		tunnels = append(tunnels, TunnelConfig{Tag: string(rune('a' + i)), Domain: name, Enabled: &on})
	}
	return tunnels
}

func groups(list []SharedDomain) string {
	var out []string
	for _, s := range list {
		tags := ""
		for _, t := range s.Tunnels {
			tags += t.Tag
		}
		out = append(out, fmt.Sprintf("%s:%s", s.Domain, tags))
	}
	return strings.Join(out, " ")
}

// Only tunnels that run at the same time count: not in single mode, not one
// that is off, and not the exits, whose domains belong to other servers.
func TestSharedDomains(t *testing.T) {
	for name, tt := range map[string]struct {
		mode    string
		tunnels []TunnelConfig
		want    string
	}{
		"two":              {"multi", domains("t.example.com", "u.example.com"), "example.com:ab"},
		"three":            {"multi", domains("t.example.com", "U.Example.com", "example.com"), "example.com:abc"},
		"two domains":      {"multi", domains("t.example.com", "t.example.net"), ""},
		"two groups":       {"multi", domains("t.example.com", "t.example.net", "x.example.org", "u.example.net", "u.example.com"), "example.com:ae example.net:bd"},
		"one is off":       {"multi", domains("t.example.com", "-u.example.com"), ""},
		"one of three":     {"multi", domains("-t.example.com", "u.example.com", "v.example.com"), "example.com:bc"},
		"same ending only": {"multi", domains("one.co.uk", "two.co.uk"), ""},
		"customers' names": {"multi", domains("one.github.io", "two.github.io"), ""},
		"single":           {"single", domains("t.example.com", "u.example.com"), ""},
		"mode not set":     {"", domains("t.example.com", "u.example.com"), ""},
		"none":             {"multi", nil, ""},
	} {
		cfg := &Config{Route: RouteConfig{Mode: tt.mode, Active: "a"}, Tunnels: tt.tunnels, Exits: []ExitConfig{{Tag: "x", Domain: "x.example.com"}, {Tag: "y", Domain: "y.example.com"}}}
		if got := groups(cfg.SharedDomains()); got != tt.want {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
}

func TestSharedWith(t *testing.T) {
	tunnels := domains("t.example.com", "-u.example.com", "t.example.net", "v.example.com")
	for _, tt := range []struct{ mode, domain, want string }{
		{"multi", "New.Example.com.", "example.com:ad"},
		{"multi", "n.example.net", "example.net:c"},
		{"multi", "n.example.org", "example.org:"},
		{"single", "n.example.com", "example.com:abd"},
		{"single", "T.example.com.", "example.com:bd"}, // a has the same one
	} {
		cfg := &Config{Route: RouteConfig{Mode: tt.mode}, Tunnels: tunnels}
		if got := groups([]SharedDomain{cfg.SharedWith(tt.domain)}); got != tt.want {
			t.Errorf("%s, %s: %q, want %q", tt.mode, tt.domain, got, tt.want)
		}
	}
	if len(tunnels) != 4 || tunnels[3].Tag != "d" {
		t.Errorf("the config changed: %+v", tunnels)
	}
}
