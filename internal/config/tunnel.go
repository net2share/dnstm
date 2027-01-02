package config

import (
	"cmp"
	"fmt"
	"path/filepath"
	"strings"
)

// TransportType defines the type of transport.
type TransportType string

const (
	TransportSlipstream TransportType = "slipstream"
	TransportDNSTT      TransportType = "dnstt"
	TransportVayDNS     TransportType = "vaydns"
)

// TunnelConfig configures a DNS tunnel.
type TunnelConfig struct {
	Tag        string            `json:"tag"`
	Enabled    *bool             `json:"enabled,omitempty"`
	Transport  TransportType     `json:"transport"`
	Backend    string            `json:"backend"`
	Domain     string            `json:"domain"`
	Domains    []string          `json:"domains,omitempty"` // further ones, see AllDomains
	Port       int               `json:"port,omitempty"`
	Slipstream *SlipstreamConfig `json:"slipstream,omitempty"`
	DNSTT      *DNSTTConfig      `json:"dnstt,omitempty"`
	VayDNS     *VayDNSConfig     `json:"vaydns,omitempty"`
}

// SlipstreamConfig holds Slipstream-specific configuration.
type SlipstreamConfig struct {
	Cert string `json:"cert,omitempty"`
	Key  string `json:"key,omitempty"`
}

// DNSTTConfig holds DNSTT-specific configuration.
type DNSTTConfig struct {
	MTU        int    `json:"mtu,omitempty"`
	PrivateKey string `json:"private_key,omitempty"`
}

// VayDNSConfig holds VayDNS-specific configuration.
type VayDNSConfig struct {
	MTU           int    `json:"mtu,omitempty"`
	PrivateKey    string `json:"private_key,omitempty"`
	IdleTimeout   string `json:"idle_timeout,omitempty"`
	KeepAlive     string `json:"keep_alive,omitempty"`
	Fallback      string `json:"fallback,omitempty"`
	DnsttCompat   bool   `json:"dnstt_compat,omitempty"`
	ClientIDSize  int    `json:"clientid_size,omitempty"`
	QueueSize     int    `json:"queue_size,omitempty"`
	KCPWindowSize int    `json:"kcp_window_size,omitempty"`
	QueueOverflow string `json:"queue_overflow,omitempty"`
	LogLevel      string `json:"log_level,omitempty"`
	RecordType    string `json:"record_type,omitempty"`
}

// ValidVayDNSRecordTypes returns the valid record types for VayDNS.
var ValidVayDNSRecordTypes = []string{"txt", "cname", "a", "aaaa", "mx", "ns", "srv"}

// ResolvedVayDNSIdleTimeout returns the idle-timeout string for vaydns-server, applying defaults when empty.
func (v *VayDNSConfig) ResolvedVayDNSIdleTimeout() string {
	if v == nil {
		return "10s"
	}
	if v.IdleTimeout != "" {
		return v.IdleTimeout
	}
	if v.DnsttCompat {
		return "2m"
	}
	return "10s"
}

// ResolvedVayDNSKeepAlive returns the keepalive string for vaydns-server, applying defaults when empty.
func (v *VayDNSConfig) ResolvedVayDNSKeepAlive() string {
	if v == nil {
		return "2s"
	}
	if v.KeepAlive != "" {
		return v.KeepAlive
	}
	if v.DnsttCompat {
		return "10s"
	}
	return "2s"
}

// oldVayDNSClientIDSize is the size that every tunnel got up to dnstm v0.8.0,
// so it does not tell whether somebody chose it.
const oldVayDNSClientIDSize = 2

// AcceptsBothClientIDSizes reports whether clients may use 2 or 4 bytes: so
// it is without a size, and with one of 2. vaydns-server then runs without
// -clientid-size; up to v0.2.9 that meant 2 bytes only.
func (v *VayDNSConfig) AcceptsBothClientIDSizes() bool {
	return v == nil || !v.DnsttCompat && (v.ClientIDSize <= 0 || v.ClientIDSize == oldVayDNSClientIDSize)
}

// VayDNSClientIDSizeForFlag returns the value for -clientid-size, or 0 if the
// flag must be omitted, on the server and on clients: with -dnstt-compat, and
// if clients may use either size.
func (v *VayDNSConfig) VayDNSClientIDSizeForFlag() int {
	if v.AcceptsBothClientIDSizes() || v.DnsttCompat {
		return 0
	}
	return v.ClientIDSize
}

// ClientIDSizeText is the client ID size as shown to people.
func (v *VayDNSConfig) ClientIDSizeText() string {
	switch {
	case v.AcceptsBothClientIDSizes():
		return "2 or 4 bytes"
	case v.DnsttCompat:
		return "8 bytes"
	}
	return fmt.Sprintf("%d bytes", v.ClientIDSize)
}

// Deprecated tells about each of the settings that still work, but go away
// with VayDNS 0.5, and what to do instead.
func (v *VayDNSConfig) Deprecated() []string {
	if v == nil {
		return nil
	}
	var out []string
	if v.DnsttCompat {
		out = append(out, "The dnstt-compatible format (dnstt_compat) is deprecated and goes away with VayDNS 0.5. For clients with dnstt-client, use the transport dnstt. For vaydns-client, turn it off on both sides. See https://github.com/net2share/dnstm/blob/main/docs/CONFIGURATION.md#deprecated-vaydns-settings")
	}
	switch v.VayDNSClientIDSizeForFlag() {
	case 0:
	case 4: // set by v0.8.1 and v0.8.2 for every new tunnel
		out = append(out, "The client ID size (clientid_size) is deprecated. With vaydns-server v0.3.0 or later, you can remove it: the clients keep working, and those with 2 bytes can connect too.")
	default:
		out = append(out, "The client ID size (clientid_size) is deprecated and goes away with VayDNS 0.5. Keep it as long as clients set it.")
	}
	return out
}

// minGoodKCPWindow is the smallest KCP window with which vaydns-server v0.4.1
// and later keep fast downloads fast.
const minGoodKCPWindow = 128

// QueueAdvice tells to remove the settings of the queue that are not the
// default, or returns "". They go away with VayDNS 0.5, and a small window slows
// downloads down already: VayDNS v0.4.0 recommended 64 packets.
func (v *VayDNSConfig) QueueAdvice() string {
	if v == nil {
		return ""
	}
	var set []string
	queue := cmp.Or(v.QueueSize, DefaultVayDNSQueueSize)
	if queue != DefaultVayDNSQueueSize { // dnstm itself writes the default
		set = append(set, "queue_size")
	}
	if v.KCPWindowSize != 0 {
		set = append(set, "kcp_window_size")
	}
	if v.QueueOverflow != "" && v.QueueOverflow != "drop" {
		set = append(set, "queue_overflow")
	}
	if len(set) == 0 {
		return ""
	}
	remove := fmt.Sprintf("Remove %s from the config (config export, config load)", strings.Join(set, " and "))
	if window := cmp.Or(v.KCPWindowSize, queue/2); window < minGoodKCPWindow { // half the queue is vaydns-server's default
		return fmt.Sprintf("The KCP window of %d packets makes fast downloads much slower with vaydns-server v0.4.1 or later. %s", window, remove)
	}
	return fmt.Sprintf("The settings of the packet queue are deprecated and go away with VayDNS 0.5. %s: the defaults are best", remove)
}

// IsEnabled returns true if the tunnel is enabled.
func (t *TunnelConfig) IsEnabled() bool {
	return t.Enabled == nil || *t.Enabled
}

// Dir returns the directory dnstm manages for the tunnel's key material.
func (t *TunnelConfig) Dir() string {
	return filepath.Join(TunnelsDir, t.Tag)
}

// PrivateKeyPath returns the private key path of a DNSTT or VayDNS tunnel,
// falling back to the managed location when the config does not set one.
func (t *TunnelConfig) PrivateKeyPath() string {
	var p string
	switch t.Transport {
	case TransportDNSTT:
		if t.DNSTT != nil {
			p = t.DNSTT.PrivateKey
		}
	case TransportVayDNS:
		if t.VayDNS != nil {
			p = t.VayDNS.PrivateKey
		}
	}
	if p == "" {
		p = filepath.Join(t.Dir(), "server.key")
	}
	return p
}

// CertPath returns the certificate path of a Slipstream tunnel, falling back
// to the managed location when the config does not set one.
func (t *TunnelConfig) CertPath() string {
	if t.Slipstream != nil && t.Slipstream.Cert != "" {
		return t.Slipstream.Cert
	}
	return filepath.Join(t.Dir(), "cert.pem")
}

// GetTransportTypeDisplayName returns a human-readable name for a transport type.
func GetTransportTypeDisplayName(t TransportType) string {
	switch t {
	case TransportSlipstream:
		return "Slipstream"
	case TransportDNSTT:
		return "DNSTT"
	case TransportVayDNS:
		return "VayDNS"
	default:
		return string(t)
	}
}
