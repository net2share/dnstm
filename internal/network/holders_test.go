package network

import "testing"

func TestProcessNames(t *testing.T) {
	cases := map[string]string{
		`users:(("systemd-resolve",pid=581,fd=14))`:                "(systemd-resolve)",
		`users:(("dnsmasq",pid=1,fd=4),("dnsmasq",pid=2,fd=4))`:    "(dnsmasq)",
		`users:(("named",pid=1,fd=4),("tmux: server",pid=2,fd=4))`: "(named, tmux: server)",
		`users:(("dnstm",pid=900,fd=7)) ino:123`:                   "(dnstm)",
		``:                                                         "",
	}
	for in, want := range cases {
		if got := processNames(in); got != want {
			t.Errorf("processNames(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestConflicts(t *testing.T) {
	cases := []struct {
		local, ip string
		want      bool
	}{
		{"0.0.0.0:53", "203.0.113.5", true},
		{"*:53", "203.0.113.5", true},
		{"[::]:53", "203.0.113.5", false}, // IPv6-only wildcard
		{"[::]:53", "2001:db8::5", true},
		{"0.0.0.0:53", "2001:db8::5", false},
		{"[::ffff:203.0.113.5]:53", "203.0.113.5", true},
		{"[fe80::1%eth0]:53", "203.0.113.5", false},
		{"203.0.113.5:53", "203.0.113.5", true},
		{"127.0.0.53%lo:53", "203.0.113.5", false},
		{"127.0.0.1:53", "203.0.113.5", false},
		{"127.0.0.1:53", "", true},
	}
	for _, c := range cases {
		if got := conflicts(c.local, c.ip); got != c.want {
			t.Errorf("conflicts(%q, %q) = %v, want %v", c.local, c.ip, got, c.want)
		}
	}
}

func TestParseHolders(t *testing.T) {
	out := `UNCONN 0      0       127.0.0.53%lo:53         0.0.0.0:*    users:(("systemd-resolve",pid=581,fd=14))
UNCONN 0      0             0.0.0.0:53         0.0.0.0:*    users:(("dnsmasq",pid=1,fd=4),("dnsmasq",pid=2,fd=4))
UNCONN 0      0                [::]:53            [::]:*    users:(("named",pid=9,fd=5))
UNCONN 0      0         203.0.113.5:53         0.0.0.0:*
`
	if got, want := parseHolders(out, "203.0.113.5"), "0.0.0.0:53 (dnsmasq), 203.0.113.5:53"; got != want {
		t.Errorf("parseHolders = %q, want %q", got, want)
	}
	if got := parseHolders("", "203.0.113.5"); got != "" {
		t.Errorf("parseHolders of nothing = %q", got)
	}
}
