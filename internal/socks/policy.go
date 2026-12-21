package socks

import (
	"net"
	"net/netip"
	"sync"
	"time"
)

// blockedPrefixes are special-purpose ranges not covered by netip.Addr's
// predicates (RFC 6890 and successors).
var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // "this network"
	netip.MustParsePrefix("100.64.0.0/10"),   // carrier-grade NAT
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments
	netip.MustParsePrefix("192.0.2.0/24"),    // documentation
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // documentation
	netip.MustParsePrefix("203.0.113.0/24"),  // documentation
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved, broadcast
	netip.MustParsePrefix("64:ff9b:1::/48"),  // local-use NAT64
	netip.MustParsePrefix("100::/64"),        // discard
	netip.MustParsePrefix("2001:db8::/32"),   // documentation
	netip.MustParsePrefix("fec0::/10"),       // deprecated site-local
}

var (
	nat64     = netip.MustParsePrefix("64:ff9b::/96")
	sixToFour = netip.MustParsePrefix("2002::/16")
)

// Allowed reports whether the proxy may connect to addr: not the server
// itself, and not a loopback, private, link-local (cloud metadata),
// multicast or other special-purpose address. NAT64 and 6to4 addresses are
// judged by the IPv4 address they embed.
func Allowed(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return false
	}
	if addr.Is6() {
		b := addr.As16()
		switch {
		case nat64.Contains(addr):
			return Allowed(netip.AddrFrom4([4]byte(b[12:16])))
		case sixToFour.Contains(addr):
			return Allowed(netip.AddrFrom4([4]byte(b[2:6])))
		}
	}
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsUnspecified() ||
		addr.IsLinkLocalUnicast() || addr.IsMulticast() {
		return false
	}
	for _, p := range blockedPrefixes {
		if p.Contains(addr) {
			return false
		}
	}
	return !localAddrs.has(addr)
}

// localAddrs caches the server's own interface addresses: services bound
// to all addresses but firewalled from outside must not be reachable
// through the proxy either.
var localAddrs = &addrCache{ttl: 10 * time.Second}

type addrCache struct {
	ttl     time.Duration
	mu      sync.Mutex
	addrs   map[netip.Addr]bool
	fetched time.Time
}

func (c *addrCache) has(addr netip.Addr) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.addrs == nil || time.Since(c.fetched) > c.ttl {
		c.addrs = make(map[netip.Addr]bool)
		if ifaddrs, err := net.InterfaceAddrs(); err == nil {
			for _, a := range ifaddrs {
				if n, ok := a.(*net.IPNet); ok {
					if ip, ok := netip.AddrFromSlice(n.IP); ok {
						c.addrs[ip.Unmap()] = true
					}
				}
			}
		}
		c.fetched = time.Now()
	}
	return c.addrs[addr]
}
