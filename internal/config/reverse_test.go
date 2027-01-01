package config

import (
	"bytes"
	"strings"
	"testing"
)

var testKey = strings.Repeat("0a", 32)

func TestParseResolver(t *testing.T) {
	for in, want := range map[string]string{
		"8.8.8.8":                   "-udp 8.8.8.8:53",
		"udp://8.8.8.8":             "-udp 8.8.8.8:53",
		"8.8.8.8:5353":              "-udp 8.8.8.8:5353",
		"tcp://1.1.1.1":             "-tcp 1.1.1.1:53",
		"tls://1.1.1.1":             "-dot 1.1.1.1:853",
		"tls://dns.example":         "-dot dns.example:853",
		"tls://dns.example:8853":    "-dot dns.example:8853",
		"2001:db8::1":               "-udp [2001:db8::1]:53",
		"tcp://[2001:db8::1]":       "-tcp [2001:db8::1]:53",
		"tls://[2001:db8::1]:8853":  "-dot [2001:db8::1]:8853",
		"https://dns.example/query": "-doh https://dns.example/query",
		"https://dns.example:0/q":   "-doh https://dns.example:0/q", // see CheckResolverPort
		"":                          "",
		"tcp://":                    "",
		"8.8.8.8:0":                 "",
		"8.8.8.8:dns":               "",
		"a b":                       "",
		"-listen":                   "",
		"quic://8.8.8.8":            "",
		"https://":                  "",
		"https:///query":            "",
		"https://dns.example/a b":   "",
	} {
		option, value, err := ParseResolver(in)
		if got := strings.TrimSpace(option + " " + value); got != want || (err != nil) != (want == "") {
			t.Errorf("%q: %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestCheckResolverPort(t *testing.T) {
	for resolver, want := range map[string]bool{
		"8.8.8.8": true, "8.8.8.8:53": true, "[2001:db8::1]:53": true, "tls://dns.example:853": true, "https://dns.example/query": true,
		"https://dns.example:/query": true, "https://dns.example:65535/query": true, "https://[2001:db8::1]:0443/query": true,
		"https://dns.example:0/query": false, "https://dns.example:65536": false, "https://dns.example:99999999999999999999/query": false,
	} {
		if err := CheckResolverPort(resolver); (err == nil) != want {
			t.Errorf("%s: %v", resolver, err)
		}
	}
}

func TestExitDefaults(t *testing.T) {
	yes, no := true, false
	var e ExitConfig
	if strings.Join(e.ResolvedResolvers(), " ") != "8.8.8.8 1.1.1.1" || e.ResolvedMaxQnameLen() != 253 || !e.IsEnabled() {
		t.Errorf("defaults: %v, %d, %v", e.ResolvedResolvers(), e.ResolvedMaxQnameLen(), e.IsEnabled())
	}
	e = ExitConfig{Resolvers: []string{"9.9.9.9"}, MaxQnameLen: 101, Enabled: &no, Secret: testKey}
	if strings.Join(e.ResolvedResolvers(), " ") != "9.9.9.9" || e.ResolvedMaxQnameLen() != 101 || e.IsEnabled() {
		t.Errorf("own values: %v, %d, %v", e.ResolvedResolvers(), e.ResolvedMaxQnameLen(), e.IsEnabled())
	}
	e.Enabled = &yes
	secret := bytes.Repeat([]byte{10}, 32)
	if !e.IsEnabled() || !bytes.Equal(e.SecretBytes(), secret) || !bytes.Equal((&ReverseConfig{Secret: testKey}).SecretBytes(), secret) {
		t.Errorf("enabled %v, secret %x", e.IsEnabled(), e.SecretBytes())
	}
}

func TestValidateReverse(t *testing.T) {
	for _, c := range []struct {
		name    string
		change  func(c *Config, b *BackendConfig, e *ExitConfig)
		wantErr string
	}{
		{"valid", func(*Config, *BackendConfig, *ExitConfig) {}, ""},
		{"no config", func(_ *Config, b *BackendConfig, _ *ExitConfig) { b.Reverse = nil }, "reverse config is required"},
		{"short secret", func(_ *Config, b *BackendConfig, _ *ExitConfig) { b.Reverse.Secret = testKey[2:] }, "reverse.secret must be 64 hex digits"},
		{"no hex", func(_ *Config, b *BackendConfig, _ *ExitConfig) { b.Reverse.Secret = "x" + testKey[1:] }, "reverse.secret must be"},
		{"open proxy", func(_ *Config, b *BackendConfig, _ *ExitConfig) { b.Reverse.Proxy = "0.0.0.0:1080" }, "invalid reverse.proxy"},
		{"proxy with a name", func(_ *Config, b *BackendConfig, _ *ExitConfig) { b.Reverse.Proxy = "localhost:1080" }, "invalid reverse.proxy"},
		{"proxy without a port", func(_ *Config, b *BackendConfig, _ *ExitConfig) { b.Reverse.Proxy = "127.0.0.1:0" }, "invalid reverse.proxy"},
		{"open streams", func(_ *Config, b *BackendConfig, _ *ExitConfig) { b.Address = "192.0.2.1:2000" }, "invalid address"},
		{"login", func(_ *Config, b *BackendConfig, _ *ExitConfig) { b.Reverse.User, b.Reverse.Password = "me", "p w:@" }, ""},
		{"user only", func(_ *Config, b *BackendConfig, _ *ExitConfig) { b.Reverse.User = "me" }, "reverse.password is required"},
		{"password only", func(_ *Config, b *BackendConfig, _ *ExitConfig) { b.Reverse.Password = "x" }, "reverse.user is required"},
		{"long password", func(_ *Config, b *BackendConfig, _ *ExitConfig) {
			b.Reverse.User, b.Reverse.Password = "me", strings.Repeat("x", 256)
		}, "reverse.password must be at most 255 bytes"},
		{"control character", func(_ *Config, b *BackendConfig, _ *ExitConfig) { b.Reverse.User, b.Reverse.Password = "m\ne", "x" }, "reverse.user must not contain control characters"},
		{"one address for both", func(_ *Config, b *BackendConfig, _ *ExitConfig) { b.Reverse.Proxy = b.Address }, "address 127.0.0.1:2000 is already used by 'way-out'"},
		{"the same, written differently", func(_ *Config, b *BackendConfig, _ *ExitConfig) { b.Reverse.Proxy = "[::ffff:127.0.0.1]:02000" }, "is already used by 'way-out'"},
		{"address of the SOCKS proxy", func(c *Config, b *BackendConfig, _ *ExitConfig) {
			b.Reverse.Proxy = "127.0.0.1:1080"
		}, "backend 'socks': address 127.0.0.1:1080 is already used by 'way-out'"},
		{"address of another service", func(c *Config, b *BackendConfig, _ *ExitConfig) {
			c.Backends = append(c.Backends, BackendConfig{Tag: "own", Type: BackendCustom, Address: b.Reverse.Proxy})
		}, ""},
		{"wrong transport", func(c *Config, _ *BackendConfig, _ *ExitConfig) { c.Tunnels[0].Transport = TransportDNSTT }, "needs the vaydns transport"},
		{"dnstt mode", func(c *Config, _ *BackendConfig, _ *ExitConfig) {
			c.Tunnels[0].VayDNS = &VayDNSConfig{DnsttCompat: true}
		}, "dnstt_compat cannot be set"},

		{"too many keepalives inside", func(c *Config, _ *BackendConfig, _ *ExitConfig) {
			c.Tunnels[0].VayDNS = &VayDNSConfig{KeepAlive: "100ms"}
		}, "vaydns.keep_alive must be at least 500ms"},

		{"no tag", func(_ *Config, _ *BackendConfig, e *ExitConfig) { e.Tag = "" }, "exits[0]: tag is required"},
		{"bad tag", func(_ *Config, _ *BackendConfig, e *ExitConfig) { e.Tag = "a/b" }, "tag must start with a letter"},
		{"same tag", func(c *Config, _ *BackendConfig, e *ExitConfig) { c.Exits = append(c.Exits, *e) }, "duplicate exit tag"},
		{"bad domain", func(_ *Config, _ *BackendConfig, e *ExitConfig) { e.Domain = "a b" }, "invalid domain"},
		{"no key", func(_ *Config, _ *BackendConfig, e *ExitConfig) { e.PubKey = "" }, "pubkey must be 64 hex digits"},
		{"no secret", func(_ *Config, _ *BackendConfig, e *ExitConfig) { e.Secret = "" }, "secret must be 64 hex digits"},
		{"bad resolver", func(_ *Config, _ *BackendConfig, e *ExitConfig) { e.Resolvers = []string{"8.8.8.8", "x://y"} }, "unknown kind x://"},
		{"short names", func(_ *Config, _ *BackendConfig, e *ExitConfig) { e.MaxQnameLen = 59 }, "max_qname_len"},
		{"no room in short names", func(_ *Config, _ *BackendConfig, e *ExitConfig) { e.Domain = "reverse.example.com" }, "too long for DNS names of 60 characters"},
		{"long names", func(_ *Config, _ *BackendConfig, e *ExitConfig) { e.MaxQnameLen = 254 }, "max_qname_len"},
		{"bad record type", func(_ *Config, _ *BackendConfig, e *ExitConfig) { e.RecordType = "soa" }, "record_type must be one of"},
		{"bad idle timeout", func(_ *Config, _ *BackendConfig, e *ExitConfig) { e.IdleTimeout = "10" }, "invalid idle_timeout"},
		{"bad keepalive", func(_ *Config, _ *BackendConfig, e *ExitConfig) { e.KeepAlive = "0s" }, "invalid keep_alive"},
		{"too many keepalives", func(_ *Config, _ *BackendConfig, e *ExitConfig) { e.KeepAlive = "499ms" }, "keep_alive must be at least 500ms"},
		{"many keepalives", func(_ *Config, _ *BackendConfig, e *ExitConfig) { e.KeepAlive = "500ms" }, ""},
		{"rare keepalive", func(_ *Config, _ *BackendConfig, e *ExitConfig) { e.KeepAlive = "10s" }, "keep_alive must be less"},
	} {
		cfg := &Config{
			Backends: []BackendConfig{
				{Tag: "way-out", Type: BackendReverse, Address: "127.0.0.1:2000", Reverse: &ReverseConfig{Secret: testKey, Proxy: "[::1]:1080"}},
				{Tag: BuiltinSocksTag, Type: BackendSOCKS, Address: "127.0.0.1:1080"},
			},
			Tunnels: []TunnelConfig{{Tag: "t", Transport: TransportVayDNS, Backend: "way-out", Domain: "t.example.com"}},
			Exits:   []ExitConfig{{Tag: "home", Domain: "r.example.com", PubKey: testKey, Secret: testKey, RecordType: "cname", MaxQnameLen: 60}},
		}
		c.change(cfg, &cfg.Backends[0], &cfg.Exits[0])
		err := cfg.Validate()
		if c.wantErr == "" && err != nil || c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)) {
			t.Errorf("%s: got %v, want %q", c.name, err, c.wantErr)
		}
	}
}

func TestReverseLogin(t *testing.T) {
	seen := map[string]bool{}
	for range 20 {
		user, password := NewReverseLogin()
		if len(user) != 8 || len(password) != 20 || strings.Trim(strings.ToLower(user+password), "abcdefghijklmnopqrstuvwxyz0123456789") != "" || seen[user] || seen[password] {
			t.Fatalf("login %s %s", user, password)
		}
		seen[user], seen[password] = true, true
	}
	for want, r := range map[string]ReverseConfig{
		"socks5h://me:pw1@127.0.0.1:1080":        {Proxy: "127.0.0.1:1080", User: "me", Password: "pw1"},
		"socks5h://127.0.0.1:1080":               {Proxy: "127.0.0.1:1080"},
		"socks5h://me:p%20w%3A%40%2F@[::1]:1080": {Proxy: "[::1]:1080", User: "me", Password: "p w:@/"}, // an admin's own
	} {
		if got := r.ProxyURL(); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
}
