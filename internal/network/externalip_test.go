package network

import (
	"net"
	"testing"
)

func TestPickExternalIP(t *testing.T) {
	ips := func(s ...string) []net.IP {
		var out []net.IP
		for _, a := range s {
			out = append(out, net.ParseIP(a))
		}
		return out
	}
	tests := []struct {
		name string
		ips  []net.IP
		want string
	}{
		{"public", ips("203.0.113.7"), "203.0.113.7"},
		{"tailscale before public", ips("100.101.102.103", "203.0.113.7"), "203.0.113.7"},
		{"tailscale before private (cloud NAT)", ips("100.64.0.1", "10.0.0.5"), "10.0.0.5"},
		{"private before public", ips("192.168.1.2", "203.0.113.7"), "203.0.113.7"},
		{"only tailscale", ips("100.127.255.254"), "100.127.255.254"},
		{"just outside CGNAT", ips("100.128.0.1"), "100.128.0.1"},
		{"IPv6 and loopback skipped", ips("2001:db8::1", "127.0.0.1", "172.16.0.9"), "172.16.0.9"},
		{"link-local is private", ips("169.254.1.1", "198.51.100.1"), "198.51.100.1"},
		{"nothing", ips("::1"), "<nil>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pickExternalIP(tt.ips).String(); got != tt.want {
				t.Errorf("pickExternalIP = %s, want %s", got, tt.want)
			}
		})
	}
}
