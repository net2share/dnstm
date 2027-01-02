// Package clientcfg builds the dnst:// URLs that hand a tunnel's client
// settings to a client, as defined by dnst-url-spec v1.1
// (https://github.com/net2share/dnst-url-spec).
package clientcfg

// ClientConfig is the JSON object of the spec's base64-JSON form (§3.2).
// Certificates and keys are PEM strings.
type ClientConfig struct {
	Tag       string          `json:"tag,omitempty"`
	Transport TransportConfig `json:"transport"`
	Backend   BackendConfig   `json:"backend"`
}

// TransportConfig describes the DNS transport layer.
type TransportConfig struct {
	Type   string `json:"type"`   // "slipstream", "dnstt" or "vaydns"
	Domain string `json:"domain"` // NS domain
	// Domains are further ones of the same tunnel. Clients use all of them
	// together, and those that do not know the field only the first one.
	Domains []string `json:"domains,omitempty"`
	PubKey  string   `json:"pubkey,omitempty"` // 64-char hex (dnstt, vaydns)
	Cert    string   `json:"cert,omitempty"`   // PEM certificate (slipstream)

	// VayDNS settings the client must match.
	RecordType   string `json:"record_type,omitempty"`   // server -record-type (default txt)
	DnsttCompat  bool   `json:"dnstt_compat,omitempty"`  // server uses -dnstt-compat
	ClientIDSize int    `json:"clientid_size,omitempty"` // server -clientid-size
	IdleTimeout  string `json:"idle_timeout,omitempty"`  // server -idle-timeout
	KeepAlive    string `json:"keepalive,omitempty"`     // server -keepalive
}

// BackendConfig describes the backend service behind the tunnel.
type BackendConfig struct {
	Type     string `json:"type"`               // "socks", "ssh", "shadowsocks", "custom" or "reverse"
	User     string `json:"user,omitempty"`     // socks, ssh
	Password string `json:"password,omitempty"` // socks, ssh, shadowsocks
	PK       string `json:"pk,omitempty"`       // ssh: PEM private key
	Method   string `json:"method,omitempty"`   // shadowsocks
	Secret   string `json:"secret,omitempty"`   // reverse: 64-char hex
}
