package socks

import (
	"net"
	"net/netip"
	"sync"
	"time"
)

// blockedPrefixes are special-purpose ranges not covered by netip.Addr's
// predicates (IANA special-purpose registries), plus Azure's host endpoint.
// IPv6 is further limited to global unicast (2000::/3).
var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),        // "this network"
	netip.MustParsePrefix("100.64.0.0/10"),    // carrier-grade NAT
	netip.MustParsePrefix("168.63.129.16/32"), // Azure host endpoint
	netip.MustParsePrefix("192.0.0.0/24"),     // IETF protocol assignments
	netip.MustParsePrefix("192.0.2.0/24"),     // documentation
	netip.MustParsePrefix("192.88.99.0/24"),   // deprecated 6to4 relay
	netip.MustParsePrefix("198.18.0.0/15"),    // benchmarking
	netip.MustParsePrefix("198.51.100.0/24"),  // documentation
	netip.MustParsePrefix("203.0.113.0/24"),   // documentation
	netip.MustParsePrefix("240.0.0.0/4"),      // reserved, broadcast
	netip.MustParsePrefix("2001::/23"),        // IETF protocol assignments, Teredo
	netip.MustParsePrefix("2001:db8::/32"),    // documentation
	netip.MustParsePrefix("3fff::/20"),        // documentation
}

var (
	globalUnicast6 = netip.MustParsePrefix("2000::/3")
	nat64          = netip.MustParsePrefix("64:ff9b::/96")
	sixToFour      = netip.MustParsePrefix("2002::/16")
)

// Allowed reports whether the proxy may connect to addr: not the server
// itself, and not a loopback, private, link-local (cloud metadata),
// multicast or other special-purpose address. NAT64 and 6to4 addresses are
// judged by the IPv4 address they embed.
func Allowed(addr netip.Addr) bool {
	// A zone (fe80::1%eth0, or any address with %lo) defeats prefix
	// matching; no public destination needs one.
	if !addr.IsValid() || addr.Zone() != "" {
		return false
	}
	addr = addr.Unmap()
	if addr.Is6() {
		b := addr.As16()
		switch {
		case nat64.Contains(addr):
			return Allowed(netip.AddrFrom4([4]byte(b[12:16])))
		case sixToFour.Contains(addr):
			return Allowed(netip.AddrFrom4([4]byte(b[2:6])))
		case !globalUnicast6.Contains(addr):
			return false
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
	err     error // of the last listing, if it failed
}

// has reports whether addr is one of the server's addresses. If they cannot
// be listed, the last list is kept; with none yet, every address counts as
// the server's, so nothing is allowed rather than everything.
func (c *addrCache) has(addr netip.Addr) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.addrs == nil || time.Since(c.fetched) > c.ttl {
		c.fetched = time.Now()
		addrs, err := interfaceAddrs()
		c.err = err
		if err == nil {
			c.addrs = addrs
		}
	}
	if c.addrs == nil {
		return true
	}
	return c.addrs[addr]
}

// lastError returns the error of the last failed listing, or nil.
func (c *addrCache) lastError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func interfaceAddrs() (map[netip.Addr]bool, error) {
	ifaddrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	addrs := make(map[netip.Addr]bool, len(ifaddrs))
	for _, a := range ifaddrs {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok {
				addrs[ip.Unmap()] = true
			}
		}
	}
	return addrs, nil
}
