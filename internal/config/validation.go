package config

import (
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/net2share/dnstm/internal/service"
)

var (
	tagRegex           = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]*$`)
	interfaceNameRegex = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,15}$`)
)

// Validate checks the configuration for errors.
func (c *Config) Validate() error {
	if err := c.validateTagUniqueness(); err != nil {
		return err
	}

	if err := c.validateBackends(); err != nil {
		return err
	}

	if err := c.validateTunnels(); err != nil {
		return err
	}

	if err := c.validateRoute(); err != nil {
		return err
	}

	if err := c.validateExits(); err != nil {
		return err
	}

	return c.validateReverseTags()
}

// reservedTags cannot name a tunnel. Tunnel units are dnstm-<tag>, and
// dnstm-dnsrouter and dnstm-socks are dnstm's own services.
var reservedTags = []string{"dnsrouter", "socks", "router", "default", "all", "none"}

// IsReservedTag reports whether tag is reserved.
func IsReservedTag(tag string) bool {
	return slices.Contains(reservedTags, strings.ToLower(tag))
}

// validateTagUniqueness ensures all tags are unique within their scope.
func (c *Config) validateTagUniqueness() error {
	// Check backend tags
	backendTags := make(map[string]bool)
	for i, b := range c.Backends {
		if b.Tag == "" {
			return fmt.Errorf("backends[%d]: tag is required", i)
		}
		if !tagRegex.MatchString(b.Tag) {
			return fmt.Errorf("backend '%s': tag must start with a letter and contain only alphanumeric characters, underscores, and hyphens", b.Tag)
		}
		if backendTags[b.Tag] {
			return fmt.Errorf("duplicate backend tag: %s", b.Tag)
		}
		backendTags[b.Tag] = true
	}

	// Check tunnel tags
	tunnelTags := make(map[string]bool)
	for i, t := range c.Tunnels {
		if t.Tag == "" {
			return fmt.Errorf("tunnels[%d]: tag is required", i)
		}
		if !tagRegex.MatchString(t.Tag) {
			return fmt.Errorf("tunnel '%s': tag must start with a letter and contain only alphanumeric characters, underscores, and hyphens", t.Tag)
		}
		if IsReservedTag(t.Tag) {
			return fmt.Errorf("tunnel '%s': tag is reserved", t.Tag)
		}
		if tunnelTags[t.Tag] {
			return fmt.Errorf("duplicate tunnel tag: %s", t.Tag)
		}
		tunnelTags[t.Tag] = true
	}

	return nil
}

// validateBackends validates all backend configurations.
func (c *Config) validateBackends() error {
	for _, b := range c.Backends {
		if b.Type == "" {
			return fmt.Errorf("backend '%s': type is required", b.Tag)
		}

		switch b.Type {
		case BackendSOCKS, BackendSSH, BackendCustom:
			if b.Address == "" {
				return fmt.Errorf("backend '%s': address is required for type %s", b.Tag, b.Type)
			}
			if b.IsBuiltinSocks() {
				if err := b.CheckBuiltinSocks(); err != nil {
					return err
				}
			}
			if err := ValidateHostPort(b.Address); err != nil {
				return fmt.Errorf("backend '%s': invalid address: %w", b.Tag, err)
			}
			if b.Type == BackendSOCKS {
				if err := checkSocksAuth(b.Socks); err != nil {
					return fmt.Errorf("backend '%s': %w", b.Tag, err)
				}
			}
		case BackendShadowsocks:
			if b.Shadowsocks == nil {
				return fmt.Errorf("backend '%s': shadowsocks config is required for type %s", b.Tag, b.Type)
			}
			if b.Shadowsocks.Password == "" {
				return fmt.Errorf("backend '%s': shadowsocks.password is required", b.Tag)
			}
			if err := validateCredential("shadowsocks.password", b.Shadowsocks.Password); err != nil {
				return fmt.Errorf("backend '%s': %w", b.Tag, err)
			}
			if err := validateShadowsocksMethod(b.Shadowsocks.Method); err != nil {
				return fmt.Errorf("backend '%s': %w", b.Tag, err)
			}
		case BackendReverse:
			if err := b.validateReverse(); err != nil {
				return fmt.Errorf("backend '%s': %w", b.Tag, err)
			}
		default:
			return fmt.Errorf("backend '%s': unknown type %s", b.Tag, b.Type)
		}
	}

	return nil
}

// validateTunnels validates all tunnel configurations.
func (c *Config) validateTunnels() error {
	usedPorts := make(map[int]string)

	for i, t := range c.Tunnels {
		if t.Transport == "" {
			return fmt.Errorf("tunnel '%s': transport is required", t.Tag)
		}

		if t.Transport != TransportSlipstream && t.Transport != TransportDNSTT && t.Transport != TransportVayDNS {
			return fmt.Errorf("tunnel '%s': unknown transport %s", t.Tag, t.Transport)
		}

		if t.Backend == "" {
			return fmt.Errorf("tunnel '%s': backend is required", t.Tag)
		}

		if t.Domain == "" {
			return fmt.Errorf("tunnel '%s': domain is required", t.Tag)
		}
		if len(t.Domains) > 0 && !TakesSeveralDomains(t.Transport) {
			return fmt.Errorf("tunnel '%s': the transport %s takes only one domain, so domains must be empty", t.Tag, t.Transport)
		}
		if err := checkDomains(t.AllDomains()); err != nil {
			return fmt.Errorf("tunnel '%s': %w", t.Tag, err)
		}
		if err := validateKeyPaths(&t); err != nil {
			return fmt.Errorf("tunnel '%s': %w", t.Tag, err)
		}

		// Check backend reference
		backend := c.GetBackendByTag(t.Backend)
		if backend == nil {
			return fmt.Errorf("tunnel '%s': backend '%s' not found", t.Tag, t.Backend)
		}

		// Check transport-backend compatibility
		if err := CheckTransportBackend(t.Transport, backend.Type); err != nil {
			return fmt.Errorf("tunnel '%s': %w", t.Tag, err)
		}
		if backend.Type == BackendReverse && t.VayDNS != nil {
			// Its link has the same value, which 'reverse join' would refuse.
			if k, err := time.ParseDuration(t.VayDNS.ResolvedVayDNSKeepAlive()); err == nil && k < minExitKeepAlive {
				return fmt.Errorf("tunnel '%s': vaydns.keep_alive must be at least %s with a reverse backend", t.Tag, minExitKeepAlive)
			}
		}
		if backend.Type == BackendReverse && t.VayDNS != nil && t.VayDNS.DnsttCompat {
			return fmt.Errorf("tunnel '%s': vaydns.dnstt_compat cannot be set with a reverse backend", t.Tag)
		}
		if backend.Type == BackendReverse && t.VayDNS != nil && t.VayDNS.ClientIDSize != 0 {
			return fmt.Errorf("tunnel '%s': vaydns.clientid_size cannot be set with a reverse backend", t.Tag)
		}

		// Check port uniqueness (if port is set)
		if t.Port != 0 {
			if t.Port < 1024 || t.Port > 65535 {
				return fmt.Errorf("tunnel '%s': port must be between 1024 and 65535", t.Tag)
			}
			if existing, ok := usedPorts[t.Port]; ok {
				return fmt.Errorf("tunnel '%s': port %d already used by %s", t.Tag, t.Port, existing)
			}
			usedPorts[t.Port] = t.Tag
		}

		// Check domain uniqueness (only in multi mode — single mode allows duplicates
		// since only one tunnel is active at a time). DNS names are
		// case-insensitive: the DNS router would send both to one tunnel.
		if c.IsMultiMode() {
			for _, d := range t.AllDomains() {
				if err := checkDomainFree(c.Tunnels[:i], d); err != nil {
					return fmt.Errorf("tunnel '%s': %w", t.Tag, err)
				}
			}
		}

		// Validate DNSTT-specific config
		if t.Transport == TransportDNSTT && t.DNSTT != nil {
			if t.DNSTT.MTU != 0 && (t.DNSTT.MTU < 512 || t.DNSTT.MTU > 1400) {
				return fmt.Errorf("tunnel '%s': dnstt.mtu must be between 512 and 1400", t.Tag)
			}
		}

		// Validate VayDNS-specific config
		if t.Transport == TransportVayDNS && t.VayDNS != nil {
			if t.VayDNS.MTU != 0 && (t.VayDNS.MTU < 512 || t.VayDNS.MTU > 1400) {
				return fmt.Errorf("tunnel '%s': vaydns.mtu must be between 512 and 1400", t.Tag)
			}
			if t.VayDNS.Fallback != "" {
				if err := ValidateHostPort(t.VayDNS.Fallback); err != nil {
					return fmt.Errorf("tunnel '%s': invalid vaydns.fallback: %w", t.Tag, err)
				}
			}
			if t.VayDNS.DnsttCompat && t.VayDNS.ClientIDSize != 0 {
				return fmt.Errorf("tunnel '%s': vaydns.clientid_size cannot be set with dnstt_compat (compat mode forces 8-byte client IDs)", t.Tag)
			}
			if !t.VayDNS.DnsttCompat && t.VayDNS.ClientIDSize < 0 {
				return fmt.Errorf("tunnel '%s': vaydns.clientid_size must not be negative", t.Tag)
			}
			idleStr := t.VayDNS.ResolvedVayDNSIdleTimeout()
			keepStr := t.VayDNS.ResolvedVayDNSKeepAlive()
			idle, err := time.ParseDuration(idleStr)
			if err != nil {
				return fmt.Errorf("tunnel '%s': invalid vaydns.idle_timeout: %w", t.Tag, err)
			}
			keep, err := time.ParseDuration(keepStr)
			if err != nil {
				return fmt.Errorf("tunnel '%s': invalid vaydns.keep_alive: %w", t.Tag, err)
			}
			if keep >= idle {
				return fmt.Errorf("tunnel '%s': vaydns.keep_alive must be less than vaydns.idle_timeout", t.Tag)
			}
			if t.VayDNS.QueueSize != 0 && t.VayDNS.QueueSize < 32 {
				return fmt.Errorf("tunnel '%s': vaydns.queue_size must be at least 32", t.Tag)
			}
			if t.VayDNS.KCPWindowSize < 0 {
				return fmt.Errorf("tunnel '%s': vaydns.kcp_window_size must not be negative", t.Tag)
			}
			queueSize := t.VayDNS.QueueSize
			if queueSize == 0 {
				queueSize = DefaultVayDNSQueueSize
			}
			if t.VayDNS.KCPWindowSize > queueSize {
				return fmt.Errorf("tunnel '%s': vaydns.kcp_window_size must be <= vaydns.queue_size", t.Tag)
			}
			if t.VayDNS.QueueOverflow != "" && t.VayDNS.QueueOverflow != "drop" && t.VayDNS.QueueOverflow != "block" {
				return fmt.Errorf("tunnel '%s': vaydns.queue_overflow must be 'drop' or 'block'", t.Tag)
			}
			if t.VayDNS.LogLevel != "" {
				switch t.VayDNS.LogLevel {
				case "debug", "info", "warning", "error":
				default:
					return fmt.Errorf("tunnel '%s': vaydns.log_level must be debug, info, warning, or error", t.Tag)
				}
			}
			if t.VayDNS.RecordType != "" {
				validRT := false
				for _, rt := range ValidVayDNSRecordTypes {
					if t.VayDNS.RecordType == rt {
						validRT = true
						break
					}
				}
				if !validRT {
					return fmt.Errorf("tunnel '%s': vaydns.record_type must be one of: txt, cname, a, aaaa, mx, ns, srv", t.Tag)
				}
				if t.VayDNS.DnsttCompat && t.VayDNS.RecordType != "txt" {
					return fmt.Errorf("tunnel '%s': vaydns.record_type must be txt when dnstt_compat is enabled", t.Tag)
				}
			}
		}
	}

	return nil
}

// validateRoute validates route configuration.
func (c *Config) validateRoute() error {
	// Validate mode
	if c.Route.Mode != "" && c.Route.Mode != "single" && c.Route.Mode != "multi" {
		return fmt.Errorf("route.mode must be 'single' or 'multi'")
	}

	// In single mode, validate active tunnel exists
	if c.IsSingleMode() && c.Route.Active != "" {
		if c.GetTunnelByTag(c.Route.Active) == nil {
			return fmt.Errorf("route.active: tunnel '%s' does not exist", c.Route.Active)
		}
	}

	// Validate default route exists
	if c.Route.Default != "" {
		if c.GetTunnelByTag(c.Route.Default) == nil {
			return fmt.Errorf("route.default: tunnel '%s' does not exist", c.Route.Default)
		}
	}

	return nil
}

// CheckTransportBackend reports whether a transport can carry a backend type.
func CheckTransportBackend(transport TransportType, backend BackendType) error {
	if backend == BackendReverse && transport != TransportVayDNS {
		return fmt.Errorf("a reverse backend needs the vaydns transport")
	}
	// DNSTT doesn't support shadowsocks (no SIP003 plugin support)
	if transport == TransportDNSTT && backend == BackendShadowsocks {
		return fmt.Errorf("dnstt transport does not support shadowsocks backend (no SIP003 plugin support)")
	}
	// VayDNS doesn't support shadowsocks (no SIP003 plugin support)
	if transport == TransportVayDNS && backend == BackendShadowsocks {
		return fmt.Errorf("vaydns transport does not support shadowsocks backend (no SIP003 plugin support)")
	}
	return nil
}

// validateShadowsocksMethod validates the shadowsocks encryption method.
func validateShadowsocksMethod(method string) error {
	if method == "" {
		return nil // Default will be applied
	}
	validMethods := []string{
		"aes-256-gcm",
		"aes-128-gcm",
		"chacha20-ietf-poly1305",
	}
	for _, m := range validMethods {
		if method == m {
			return nil
		}
	}
	return fmt.Errorf("invalid shadowsocks method '%s', must be one of: aes-256-gcm, aes-128-gcm, chacha20-ietf-poly1305", method)
}

// CheckNewDomain checks the domain of a tunnel to be added: its form and, in
// multi mode, that no other tunnel has it.
func (c *Config) CheckNewDomain(domain string) error {
	if err := ValidateDomain(domain); err != nil {
		return err
	}
	if c.IsMultiMode() {
		return checkDomainFree(c.Tunnels, domain)
	}
	return nil
}

func checkDomainFree(tunnels []TunnelConfig, domain string) error {
	by, as := domainOwner(tunnels, domain)
	switch {
	case by == nil:
		return nil
	case as != domain:
		return fmt.Errorf("domain '%s' already used by %s as '%s' (DNS names ignore case)", domain, by.Tag, as)
	}
	return fmt.Errorf("domain '%s' already used by %s", domain, by.Tag)
}

// ValidateDomain checks that s is a DNS name with at least two labels, written
// without a trailing dot.
func ValidateDomain(s string) error {
	if len(s) > 253 {
		return fmt.Errorf("%q is longer than 253 characters", s)
	}
	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return fmt.Errorf("%q must have at least two labels (e.g. t.example.com)", s)
	}
	for _, l := range labels {
		if err := validateLabel(l); err != nil {
			return fmt.Errorf("%q: %w", s, err)
		}
	}
	return nil
}

// validateLabel checks one DNS label: 1-63 letters, digits, hyphens or
// underscores, not starting or ending with a hyphen.
func validateLabel(l string) error {
	if l == "" {
		return fmt.Errorf("empty label")
	}
	if len(l) > 63 {
		return fmt.Errorf("label %q is longer than 63 characters", l)
	}
	if l[0] == '-' || l[len(l)-1] == '-' {
		return fmt.Errorf("label %q must not start or end with a hyphen", l)
	}
	for i := 0; i < len(l); i++ {
		c := l[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return fmt.Errorf("label %q may contain only letters, digits, hyphens and underscores", l)
		}
	}
	return nil
}

// ValidateHostPort checks a host:port address. The host is an IP address or a
// host name; the port is 1-65535.
func ValidateHostPort(s string) error {
	host, portStr, err := net.SplitHostPort(s)
	if err != nil {
		return fmt.Errorf("%q: %w", s, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 || strings.Trim(portStr, "0123456789") != "" {
		return fmt.Errorf("%q: port must be a number between 1 and 65535", s)
	}
	if host == "" {
		return fmt.Errorf("%q: host is required", s)
	}
	// An IPv6 address may carry a zone naming an interface (fe80::1%eth0).
	addr, zone, hasZone := strings.Cut(host, "%")
	if ip := net.ParseIP(addr); ip != nil {
		if hasZone && (ip.To4() != nil || !interfaceNameRegex.MatchString(zone)) {
			return fmt.Errorf("%q: invalid IPv6 zone", s)
		}
		return nil
	}
	for _, l := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if err := validateLabel(l); err != nil {
			return fmt.Errorf("%q: invalid host: %w", s, err)
		}
	}
	return nil
}

// CheckBuiltinSocks checks what 'dnstm socks serve' needs of the built-in
// socks backend: a loopback address, since it is the only thing keeping a
// proxy without a password from the outside, and valid credentials.
func (b *BackendConfig) CheckBuiltinSocks() error {
	if ap, err := netip.ParseAddrPort(b.Address); err != nil || !ap.Addr().IsLoopback() {
		return fmt.Errorf("backend '%s': the built-in SOCKS proxy needs a loopback address (127.0.0.1:PORT), not %q", b.Tag, b.Address)
	}
	if err := checkSocksAuth(b.Socks); err != nil {
		return fmt.Errorf("backend '%s': %w", b.Tag, err)
	}
	return nil
}

// CheckSocksLogin checks a user or a password of a SOCKS5 login.
func CheckSocksLogin(what, v string) error {
	if v == "" {
		return fmt.Errorf("%s is required", what)
	}
	if len(v) > 255 {
		return fmt.Errorf("%s must be at most 255 bytes", what)
	}
	return validateCredential(what, v)
}

// checkSocksAuth checks SOCKS5 credentials, if set: a user and a password,
// each at most 255 bytes (RFC 1929).
func checkSocksAuth(a *SocksConfig) error {
	if a == nil {
		return nil
	}
	if a.User == "" || a.Password == "" {
		return fmt.Errorf("socks auth requires both user and password")
	}
	for field, v := range map[string]string{"socks.user": a.User, "socks.password": a.Password} {
		if err := CheckSocksLogin(field, v); err != nil {
			return err
		}
	}
	return nil
}

// validateCredential rejects credentials that systemd cannot carry in a unit:
// invalid UTF-8, Unicode noncharacters, and control characters.
func validateCredential(field, s string) error {
	if !service.IsUnitSafeUTF8(s) {
		return fmt.Errorf("%s must be valid UTF-8 without noncharacters", field)
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c == 0x7f {
			return fmt.Errorf("%s must not contain control characters", field)
		}
	}
	return nil
}

// validateKeyPaths checks the cert/key paths a tunnel sets. Unset paths are
// filled in by dnstm.
func validateKeyPaths(t *TunnelConfig) error {
	var paths map[string]string
	switch t.Transport {
	case TransportSlipstream:
		if t.Slipstream != nil {
			if (t.Slipstream.Cert == "") != (t.Slipstream.Key == "") {
				return fmt.Errorf("set both slipstream.cert and slipstream.key, or neither")
			}
			paths = map[string]string{"slipstream.cert": t.Slipstream.Cert, "slipstream.key": t.Slipstream.Key}
		}
	case TransportDNSTT:
		if t.DNSTT != nil {
			paths = map[string]string{"dnstt.private_key": t.DNSTT.PrivateKey}
		}
	case TransportVayDNS:
		if t.VayDNS != nil {
			paths = map[string]string{"vaydns.private_key": t.VayDNS.PrivateKey}
		}
	}
	for field, p := range paths {
		if p == "" {
			continue
		}
		if err := service.CheckUnitPath(p); err != nil {
			return fmt.Errorf("%s: %w", field, err)
		}
	}
	return nil
}
