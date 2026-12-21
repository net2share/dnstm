package network

import (
	"net"
	"testing"
)

func TestPickExternalIP(t *testing.T) {
	// on lists addresses as "iface=ip".
	on := func(s ...string) []ifaceAddr {
		var out []ifaceAddr
		for _, a := range s {
			for i := range a {
				if a[i] == '=' {
					out = append(out, ifaceAddr{a[:i], net.ParseIP(a[i+1:])})
					break
				}
			}
		}
		return out
	}
	tests := []struct {
		name    string
		addrs   []ifaceAddr
		defIfce string
		want    string
	}{
		{"public", on("eth0=203.0.113.7"), "eth0", "203.0.113.7"},
		{"tailscale listed before public", on("tailscale0=100.101.102.103", "eth0=203.0.113.7"), "eth0", "203.0.113.7"},
		{"private listed before public", on("docker0=172.17.0.1", "eth0=203.0.113.7"), "eth0", "203.0.113.7"},
		{"cloud NAT, tailscale listed first", on("tailscale0=100.64.0.1", "eth0=10.0.0.5"), "eth0", "10.0.0.5"},
		{"cloud NAT, tailscale listed last", on("eth0=10.0.0.5", "tailscale0=100.64.0.1"), "eth0", "10.0.0.5"},
		{"CGNAT uplink, bridge listed first", on("br-1=172.18.0.1", "eth0=100.70.0.5"), "eth0", "100.70.0.5"},
		{"no default route: first CGNAT", on("docker0=172.17.0.1", "eth0=100.70.0.5"), "", "100.70.0.5"},
		{"default route elsewhere: first CGNAT", on("docker0=172.17.0.1", "eth0=100.70.0.5"), "wg0", "100.70.0.5"},
		{"no CGNAT: first private, as before", on("docker0=172.17.0.1", "eth0=10.0.0.5"), "eth0", "172.17.0.1"},
		{"default route without IPv4", on("wg0=10.9.0.1"), "eth0", "10.9.0.1"},
		{"just below CGNAT is public", on("eth0=10.0.0.5", "eth1=100.63.255.255"), "eth0", "100.63.255.255"},
		{"just above CGNAT is public", on("eth0=10.0.0.5", "eth1=100.128.0.1"), "eth0", "100.128.0.1"},
		{"IPv6 and loopback skipped", on("eth0=2001:db8::1", "lo=127.0.0.1", "eth0=172.16.0.9"), "eth0", "172.16.0.9"},
		{"IPv4-mapped IPv6 is IPv4", on("eth0=::ffff:10.1.2.3", "eth1=::ffff:198.51.100.1"), "eth0", "198.51.100.1"},
		{"link-local is private", on("eth0=169.254.1.1", "eth1=198.51.100.1"), "eth0", "198.51.100.1"},
		{"nothing", on("lo=::1"), "", "<nil>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pickExternalIP(tt.addrs, tt.defIfce).String(); got != tt.want {
				t.Errorf("pickExternalIP = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestParseDefaultRoute(t *testing.T) {
	const table = `Iface	Destination	Gateway 	Flags	RefCnt	Use	Metric	Mask		MTU	Window	IRTT
eth1	00000000	0101A8C0	0003	0	0	200	00000000	0	0	0
eth0	00000000	0100000A	0003	0	0	100	00000000	0	0	0
eth0	0000000A	00000000	0001	0	0	100	00FFFFFF	0	0	0
eth2	00000000	00000000	0001	0	0	3000000000	00000000	0	0	0
`
	if got := parseDefaultRoute(table); got != "eth0" {
		t.Errorf("parseDefaultRoute = %q, want eth0 (lowest metric)", got)
	}
	if got := parseDefaultRoute("Iface\tDestination\n*\t00000000\t00000000\t0201\t0\t0\t0\t00000000\t0\t0\t0\n"); got != "" {
		t.Errorf("parseDefaultRoute of an unreachable default = %q, want none", got)
	}
	if got := parseDefaultRoute("Iface\tDestination\nppp0\t00000000\t00000000\t0001\t0\t0\t3000000000\t00000000\t0\t0\t0\n"); got != "ppp0" {
		t.Errorf("parseDefaultRoute with a metric over 2^31 = %q, want ppp0", got)
	}
	if got := parseDefaultRoute("Iface\tDestination\n"); got != "" {
		t.Errorf("parseDefaultRoute of an empty table = %q", got)
	}
}
