package config

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// maxTagLen leaves room for the tag in the names of the tunnel's unit file
// and its temporary copy, which can have 255 characters.
const maxTagLen = 200

// CheckUsable refuses values that pass Validate but can never work. It is for
// configs that come in, not in Validate: that also runs on every save, and a
// server that has such a value already must stay changeable.
func (c *Config) CheckUsable() error {
	if c.IsMultiMode() {
		if err := checkListenAddress(c.Listen.Address); err != nil {
			return fmt.Errorf("invalid listen.address: %w", err)
		}
	}
	if c.Proxy.Port < 0 || c.Proxy.Port > 65535 {
		return fmt.Errorf("proxy.port must be between 0 and 65535")
	}
	for i := range c.Tunnels {
		if err := c.CheckTunnelUsable(&c.Tunnels[i]); err != nil {
			return fmt.Errorf("tunnel '%s': %w", c.Tunnels[i].Tag, err)
		}
	}
	for _, e := range c.Exits {
		if len(e.Tag) > maxTagLen {
			return fmt.Errorf("exit '%s': tag is longer than %d characters", e.Tag, maxTagLen)
		}
	}
	return nil
}

// CheckTunnelUsable is CheckUsable for one tunnel, which need not be in c.
func (c *Config) CheckTunnelUsable(t *TunnelConfig) error {
	if err := t.CheckUsable(); err != nil {
		return err
	}
	// In multi mode, tunnels listen on 127.0.0.1 and their port. vaydns-server
	// from v0.3.0 on does not start with that as its fallback.
	if c.IsMultiMode() && t.Transport == TransportVayDNS && t.VayDNS != nil {
		if host, port, err := net.SplitHostPort(t.VayDNS.Fallback); err == nil && port == strconv.Itoa(t.Port) && (host == "127.0.0.1" || host == "localhost") {
			return fmt.Errorf("vaydns.fallback %s is the port of the tunnel itself: change one of them", t.VayDNS.Fallback)
		}
	}
	return nil
}

// CheckUsable checks what does not depend on the rest of the config.
func (t *TunnelConfig) CheckUsable() error {
	if len(t.Tag) > maxTagLen {
		return fmt.Errorf("tag is longer than %d characters", maxTagLen)
	}
	if t.Transport != TransportVayDNS || t.VayDNS == nil {
		return nil
	}
	for _, d := range t.AllDomains() {
		if err := t.VayDNS.checkRoom(d); err != nil {
			return err
		}
	}
	switch t.VayDNS.RecordType {
	case "a":
		if t.VayDNS.MTU != 0 && t.VayDNS.MTU < MinMTURecordTypeA {
			return fmt.Errorf("vaydns.mtu must be at least %d with the record type a", MinMTURecordTypeA)
		}
	case "cname", "ns", "mx", "srv":
		for _, d := range t.AllDomains() {
			if len(strings.TrimSuffix(d, ".")) > maxDomainNameRecords {
				return fmt.Errorf("the domain %s is too long for the record type %s: it can have at most %d characters", d, t.VayDNS.RecordType, maxDomainNameRecords)
			}
		}
	}
	if t.VayDNS.KCPWindowSize > maxKCPWindow {
		return fmt.Errorf("vaydns.kcp_window_size must be at most %d", maxKCPWindow)
	}
	if t.VayDNS.KCPWindowSize == 0 && t.VayDNS.QueueSize/2 > maxKCPWindow {
		return fmt.Errorf("vaydns.queue_size %d needs a vaydns.kcp_window_size of at most %d: the default is half the queue", t.VayDNS.QueueSize, maxKCPWindow)
	}
	if err := CheckInterval(t.VayDNS.ResolvedVayDNSIdleTimeout()); err != nil {
		return fmt.Errorf("invalid vaydns.idle_timeout: %w", err)
	}
	if err := CheckInterval(t.VayDNS.ResolvedVayDNSKeepAlive()); err != nil {
		return fmt.Errorf("invalid vaydns.keep_alive: %w", err)
	}
	return nil
}

// maxDomainDNSTT is the longest domain with which dnstt-client starts: it
// wants room for 80 bytes of data in a DNS name.
const maxDomainDNSTT = 101

// maxDomainSlipstream is the longest domain with which slipstream-client gets
// any data through. With a longer one it starts, and connections stand still.
const maxDomainSlipstream = 33

// CheckClientDomain refuses a domain that is too long for the client of the
// transport. It is not in CheckUsable, as vaydns-client can use such a DNSTT
// tunnel, with -dnstt-compat and a longer -max-qname-len.
func (t *TunnelConfig) CheckClientDomain() error {
	most := map[TransportType]int{TransportDNSTT: maxDomainDNSTT, TransportSlipstream: maxDomainSlipstream}[t.Transport]
	for _, d := range t.AllDomains() {
		if most > 0 && len(strings.TrimSuffix(d, ".")) > most {
			return fmt.Errorf("the domain %s is too long for %s-client: it can have at most %d characters", d, t.Transport, most)
		}
	}
	return nil
}

// MinMTURecordTypeA is the smallest MTU with which vaydns-server starts with
// the record type a from v0.3.0 on; up to v0.2.9 it was 618. The other types
// need less than Validate allows.
const MinMTURecordTypeA = 730

// maxDomainNameRecords is the longest domain with which vaydns-server starts
// with record types that hold a name. The data shares that name with the domain.
const maxDomainNameRecords = 118

// maxKCPWindow: KCP sends the window in 16 bits. A window of 65536 reads as 0,
// and no client gets any data.
const maxKCPWindow = 65535

// maxVayDNSClientIDSize is the larger of the sizes that clients choose from.
const maxVayDNSClientIDSize = 4

// minData is the least data in a VayDNS query.
const minData = 25

// nameRoom returns how many bytes a query's DNS name of at most length
// characters holds besides the domain, in base32: the client ID, the framing
// and at least minData (vaydns client.DNSNameCapacity and
// WireConfig.DataOverhead).
func nameRoom(length int, domain string) int {
	return (length - len(strings.TrimSuffix(domain, ".")) - 1) * 63 / 64 * 5 / 8
}

// checkRoom refuses a client ID or domain too long for any client.
func (v *VayDNSConfig) checkRoom(domain string) error {
	room := nameRoom(253, domain)
	id, framing := v.VayDNSClientIDSizeForFlag(), 1
	switch {
	case v.DnsttCompat:
		id, framing = 8, 5
	case v.AcceptsBothClientIDSizes():
		id = oldVayDNSClientIDSize
	}
	most := room - framing - minData
	switch {
	case id <= most:
		return nil
	case most < 1 || v.DnsttCompat || v.ClientIDSize == 0:
		return fmt.Errorf("the domain %s is too long for VayDNS: a DNS name has no room left for data", domain)
	default:
		return fmt.Errorf("vaydns.clientid_size must be at most %d with the domain %s: a DNS name has no room for more", most, domain)
	}
}

// shortNames is the -max-qname-len with which clients work in networks that let
// only names of up to about 60 characters through.
const shortNames = 61

// MaxShortDomain returns how many characters the domain of a VayDNS tunnel can
// have to work in such a network, or 0 if it never works there.
func (v *VayDNSConfig) MaxShortDomain() int {
	id := oldVayDNSClientIDSize
	if !v.AcceptsBothClientIDSizes() {
		if v.DnsttCompat {
			return 0
		}
		id = v.ClientIDSize
	}
	for n := shortNames; n > 0; n-- {
		if nameRoom(shortNames, strings.Repeat("a", n))-1-id >= minData {
			return n
		}
	}
	return 0
}

// defaultNames is the -max-qname-len of clients that do not set it.
const defaultNames = 101

// MuchLessRoom reports whether the queries of clients have much less room for
// data with this domain than with another one. It is the same share as in
// vaydns-client, which then warns.
func MuchLessRoom(domain, other string) bool {
	data := func(d string) int { return nameRoom(defaultNames, d) - 1 - maxVayDNSClientIDSize - (minData - 1) }
	return float64(data(domain)) < 0.85*float64(data(other))
}

// CheckInterval checks a VayDNS timeout: with one of zero or less every
// session fails, though the server starts.
func CheckInterval(s string) error {
	d, err := time.ParseDuration(s)
	if err != nil {
		return errors.New("invalid duration format (e.g. 10s, 2m)")
	}
	if d <= 0 {
		return errors.New("must be more than 0")
	}
	return nil
}

func checkListenAddress(s string) error {
	_, port, err := net.SplitHostPort(s)
	if err != nil {
		return err
	}
	if n, err := net.LookupPort("udp", port); err != nil || n == 0 {
		return fmt.Errorf("%q: the port must be between 1 and 65535", s)
	}
	return nil
}
