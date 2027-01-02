package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ReverseConfig holds the settings of a reverse backend: the way out through
// a server that opens the tunnel from outside. The backend's address is where
// the tunnel's streams arrive.
type ReverseConfig struct {
	// Secret is what the outside server must know, in hex.
	Secret string `json:"secret"`
	// Proxy is the address of the SOCKS proxy for programs on this server, a
	// loopback address.
	Proxy string `json:"proxy"`
	// User and Password are the proxy's login, which 'reverse add' makes: an
	// SSH tunnel user, or a user of another proxy here, may reach loopback
	// addresses too. Without both, the proxy needs none.
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
}

// ProxyURL returns the proxy with its login, for programs. Its scheme lets the
// proxy look up the names.
func (r *ReverseConfig) ProxyURL() string {
	u := url.URL{Scheme: "socks5h", Host: r.Proxy}
	if r.User != "" {
		u.User = url.UserPassword(r.User, r.Password)
	}
	return u.String()
}

// NewReverseLogin returns a random user and password for the proxy, of letters
// and digits, so that they need no escaping anywhere. The password has 100
// bits, and ProxyURL still fits on one line of the menu.
func NewReverseLogin() (user, password string) {
	return strings.ToLower(rand.Text()[:8]), rand.Text()[:20]
}

// ExitConfig is a reverse tunnel for which this server is the way out: it
// opens the tunnel and connects to the destinations.
type ExitConfig struct {
	Tag     string   `json:"tag"`
	Enabled *bool    `json:"enabled,omitempty"`
	Domain  string   `json:"domain"`
	Domains []string `json:"domains,omitempty"` // further ones, see AllDomains
	PubKey  string   `json:"pubkey"`
	Secret  string   `json:"secret"`
	// Resolvers are used together; see ParseResolver. Without any,
	// DefaultResolvers are.
	Resolvers   []string `json:"resolvers,omitempty"`
	MaxQnameLen int      `json:"max_qname_len,omitempty"`
	RecordType  string   `json:"record_type,omitempty"`
	IdleTimeout string   `json:"idle_timeout,omitempty"`
	KeepAlive   string   `json:"keep_alive,omitempty"`
}

// DefaultResolvers are used by an exit that names none.
var DefaultResolvers = []string{"8.8.8.8", "1.1.1.1"}

// DefaultExitQnameLen is the longest DNS name that an exit sends unless its
// config says otherwise. What users of the inside server download travels in
// the names, and resolvers outside take the longest ones.
const DefaultExitQnameLen = 253

// minExitKeepAlive is the shortest keepalive of an exit. It comes with the
// link, and each one costs DNS queries all the time.
const minExitKeepAlive = 500 * time.Millisecond

// keyHexLen is the length of a key or secret of 32 bytes in hex.
const keyHexLen = 64

// ResolvedResolvers returns the resolvers to use.
func (e *ExitConfig) ResolvedResolvers() []string {
	if len(e.Resolvers) == 0 {
		return DefaultResolvers
	}
	return e.Resolvers
}

// ResolvedMaxQnameLen returns the longest DNS name to send.
func (e *ExitConfig) ResolvedMaxQnameLen() int {
	if e.MaxQnameLen == 0 {
		return DefaultExitQnameLen
	}
	return e.MaxQnameLen
}

// IsEnabled reports whether the exit runs.
func (e *ExitConfig) IsEnabled() bool {
	return e.Enabled == nil || *e.Enabled
}

// SecretBytes returns the secret, which Validate has checked.
func (e *ExitConfig) SecretBytes() []byte { return secretBytes(e.Secret) }

// SecretBytes returns the secret, which Validate has checked.
func (r *ReverseConfig) SecretBytes() []byte { return secretBytes(r.Secret) }

func secretBytes(s string) []byte {
	b, _ := hex.DecodeString(s)
	return b
}

// ParseResolver returns vaydns-client's option for a resolver and its value.
// It can be an address with or without a port (UDP), one with tcp:// or
// tls:// (DoT) before it, or an https:// URL (DoH).
func ParseResolver(s string) (option, value string, err error) {
	scheme, rest, ok := strings.Cut(s, "://")
	if !ok {
		scheme, rest = "udp", s
	}
	port := "53"
	switch scheme {
	case "https":
		u, err := url.Parse(s)
		if err != nil || u.Hostname() == "" || strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' }) {
			return "", "", fmt.Errorf("resolver '%s' is not a URL such as https://dns.google/dns-query", s)
		}
		return "-doh", s, nil
	case "tls":
		port = "853"
	case "udp", "tcp":
	default:
		return "", "", fmt.Errorf("resolver '%s': unknown kind %s:// (use an address, tcp://, tls:// or https://)", s, scheme)
	}
	address := rest
	if ip, err := netip.ParseAddr(strings.Trim(rest, "[]")); err == nil {
		address = net.JoinHostPort(ip.String(), port)
	} else if !strings.Contains(rest, ":") {
		address = net.JoinHostPort(rest, port)
	}
	if err := ValidateHostPort(address); err != nil {
		return "", "", fmt.Errorf("resolver '%s': %w", s, err)
	}
	option = map[string]string{"udp": "-udp", "tcp": "-tcp", "tls": "-dot"}[scheme]
	return option, address, nil
}

// CheckResolverPort finds what ParseResolver lets pass, because a config may
// have it: a URL with a port that cannot exist, with which vaydns-client does
// not start.
func CheckResolverPort(resolver string) error {
	u, err := url.Parse(resolver)
	if err != nil || u.Port() == "" {
		return nil
	}
	if port, err := strconv.Atoi(u.Port()); err != nil || port < 1 || port > 65535 {
		return errors.New("its port must be a number between 1 and 65535")
	}
	return nil
}

// validateReverse checks a reverse backend.
func (b *BackendConfig) validateReverse() error {
	if b.Reverse == nil {
		return errors.New("reverse config is required for type reverse")
	}
	if err := checkHexKey("reverse.secret", b.Reverse.Secret); err != nil {
		return err
	}
	if err := checkLoopback(b.Address); err != nil {
		return fmt.Errorf("invalid address: %w", err)
	}
	if err := checkLoopback(b.Reverse.Proxy); err != nil {
		return fmt.Errorf("invalid reverse.proxy: %w", err)
	}
	if b.Reverse.User == "" && b.Reverse.Password == "" {
		return nil
	}
	if err := CheckSocksLogin("reverse.user", b.Reverse.User); err != nil {
		return err
	}
	return CheckSocksLogin("reverse.password", b.Reverse.Password)
}

func checkHexKey(name, s string) error {
	if _, err := hex.DecodeString(s); err != nil || len(s) != keyHexLen {
		return fmt.Errorf("%s must be %d hex digits", name, keyHexLen)
	}
	return nil
}

func checkLoopback(s string) error {
	ap, err := netip.ParseAddrPort(s)
	if err != nil || !ap.Addr().IsLoopback() || ap.Port() == 0 {
		return fmt.Errorf("'%s' must be a loopback address and a port, such as 127.0.0.1:1080", s)
	}
	return nil
}

// validateExits checks the exits, and that no two services of dnstm get the
// same address.
func (c *Config) validateExits() error {
	addresses := make(map[string]string)
	for _, b := range c.Backends {
		var listens []string
		if b.IsBuiltinSocks() {
			listens = []string{b.Address}
		} else if b.Type == BackendReverse {
			listens = []string{b.Address, b.Reverse.Proxy}
		}
		for _, a := range listens {
			if ap, err := netip.ParseAddrPort(a); err == nil { // it can be written in several ways
				a = netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port()).String()
			}
			if other, ok := addresses[a]; ok {
				return fmt.Errorf("backend '%s': address %s is already used by '%s'", b.Tag, a, other)
			}
			addresses[a] = b.Tag
		}
	}
	tags := make(map[string]bool)
	for i, e := range c.Exits {
		if e.Tag == "" {
			return fmt.Errorf("exits[%d]: tag is required", i)
		}
		if err := e.Check(); err != nil {
			return fmt.Errorf("exit '%s': %w", e.Tag, err)
		}
		if tags[e.Tag] {
			return fmt.Errorf("duplicate exit tag: %s", e.Tag)
		}
		tags[e.Tag] = true
	}
	return nil
}

// Check checks an exit, which need not be in a config yet.
func (e *ExitConfig) Check() error {
	if !tagRegex.MatchString(e.Tag) {
		return errors.New("tag must start with a letter and contain only alphanumeric characters, underscores, and hyphens")
	}
	if err := checkDomains(e.AllDomains()); err != nil {
		return err
	}
	if err := errors.Join(checkHexKey("pubkey", e.PubKey), checkHexKey("secret", e.Secret)); err != nil {
		return err
	}
	for _, r := range e.Resolvers {
		if _, _, err := ParseResolver(r); err != nil {
			return err
		}
	}
	if e.MaxQnameLen != 0 && (e.MaxQnameLen < 60 || e.MaxQnameLen > 253) {
		return errors.New("max_qname_len must be between 60 and 253")
	}
	for _, d := range e.AllDomains() {
		if nameRoom(e.ResolvedMaxQnameLen(), d) < oldVayDNSClientIDSize+1+minData {
			return fmt.Errorf("the domain %s is too long for DNS names of %d characters: they have no room left for data", d, e.ResolvedMaxQnameLen())
		}
	}
	if e.RecordType != "" && !slices.Contains(ValidVayDNSRecordTypes, e.RecordType) {
		return fmt.Errorf("record_type must be one of: %s", strings.Join(ValidVayDNSRecordTypes, ", "))
	}
	times := VayDNSConfig{IdleTimeout: e.IdleTimeout, KeepAlive: e.KeepAlive}
	idle, keep := times.ResolvedVayDNSIdleTimeout(), times.ResolvedVayDNSKeepAlive()
	if err := CheckInterval(idle); err != nil {
		return fmt.Errorf("invalid idle_timeout: %w", err)
	}
	if err := CheckInterval(keep); err != nil {
		return fmt.Errorf("invalid keep_alive: %w", err)
	}
	i, _ := time.ParseDuration(idle)
	k, _ := time.ParseDuration(keep)
	if k >= i {
		return errors.New("keep_alive must be less than idle_timeout")
	}
	if k < minExitKeepAlive {
		return fmt.Errorf("keep_alive must be at least %s", minExitKeepAlive)
	}
	return nil
}
