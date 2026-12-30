package config

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
)

// BackendType defines the type of backend.
type BackendType string

const (
	BackendSOCKS       BackendType = "socks"
	BackendSSH         BackendType = "ssh"
	BackendShadowsocks BackendType = "shadowsocks"
	BackendCustom      BackendType = "custom"
	BackendReverse     BackendType = "reverse"
)

// BackendConfig configures a backend service.
type BackendConfig struct {
	Tag         string             `json:"tag"`
	Type        BackendType        `json:"type"`
	Address     string             `json:"address,omitempty"`
	Shadowsocks *ShadowsocksConfig `json:"shadowsocks,omitempty"`
	Socks       *SocksConfig       `json:"socks,omitempty"`
	Reverse     *ReverseConfig     `json:"reverse,omitempty"`
}

// SocksConfig holds SOCKS5 authentication configuration.
type SocksConfig struct {
	User     string `json:"user"`
	Password string `json:"password"`
}

// ShadowsocksConfig holds Shadowsocks-specific configuration.
type ShadowsocksConfig struct {
	Method   string `json:"method,omitempty"`
	Password string `json:"password"`
	// BlockPrivate has the tunnels connect out through the built-in SOCKS
	// proxy, which refuses destinations on the server and in private ranges.
	// 'backend add' sets it; backends from before it have it off.
	BlockPrivate bool `json:"block_private,omitempty"`
}

// BlocksPrivate reports whether b's tunnels connect out through the built-in
// SOCKS proxy.
func (b *BackendConfig) BlocksPrivate() bool {
	return b.Type == BackendShadowsocks && b.Shadowsocks != nil && b.Shadowsocks.BlockPrivate
}

// ProxyLogin returns the login ssserver uses at the built-in SOCKS proxy,
// which accepts it besides User and Password. It is derived from those, as
// ssserver takes a login only in a URL, without decoding it, so it cannot
// carry every password.
func (a *SocksConfig) ProxyLogin() (user, password string) {
	mac := hmac.New(sha256.New, []byte(a.Password))
	mac.Write([]byte("dnstm shadowsocks\x00" + a.User))
	return "shadowsocks", hex.EncodeToString(mac.Sum(nil))
}

// IsBuiltinSocks reports whether b is the built-in SOCKS backend, served by
// 'dnstm socks serve'.
func (b *BackendConfig) IsBuiltinSocks() bool {
	return b.Tag == BuiltinSocksTag && b.Type == BackendSOCKS
}

// HasSocksAuth returns true if SOCKS5 authentication is configured.
func (b *BackendConfig) HasSocksAuth() bool {
	return b.Socks != nil && b.Socks.User != "" && b.Socks.Password != ""
}

// IsManaged returns true if dnstm runs this backend's service: the
// built-in SOCKS proxy, a Shadowsocks server, or a reverse tunnel's service.
// Another SOCKS backend is a proxy of the user's own.
func (b *BackendConfig) IsManaged() bool {
	return b.IsBuiltinSocks() || b.Type == BackendShadowsocks || b.Type == BackendReverse
}

// IsBuiltIn returns true for the two backends dnstm always has, which
// cannot be removed: the SOCKS proxy "socks" and the system SSH server
// "ssh". A backend of the same type under another tag is the user's own.
func (b *BackendConfig) IsBuiltIn() bool {
	return b.IsBuiltinSocks() || (b.Tag == BuiltinSSHTag && b.Type == BackendSSH)
}

// BackendCategory defines the management category of a backend type.
type BackendCategory string

const (
	CategoryBuiltIn BackendCategory = "builtin" // Always installed (socks, shadowsocks)
	CategorySystem  BackendCategory = "system"  // External system service (ssh)
	CategoryCustom  BackendCategory = "custom"  // User-provided
)

// BackendTypeInfo provides metadata about a backend type.
type BackendTypeInfo struct {
	Type        BackendType
	Name        string
	Description string
	Category    BackendCategory
	Binary      string
}

// BackendTypeRegistry maps backend types to their metadata.
var BackendTypeRegistry = map[BackendType]BackendTypeInfo{
	BackendSOCKS: {
		Type:        BackendSOCKS,
		Name:        "SOCKS5",
		Description: "Built-in SOCKS5 proxy",
		Category:    CategoryBuiltIn,
		Binary:      "/usr/local/bin/dnstm", // dnstm socks serve
	},
	BackendSSH: {
		Type:        BackendSSH,
		Name:        "SSH",
		Description: "System SSH server",
		Category:    CategorySystem,
	},
	BackendShadowsocks: {
		Type:        BackendShadowsocks,
		Name:        "Shadowsocks",
		Description: "Shadowsocks proxy (SIP003)",
		Category:    CategoryBuiltIn,
		Binary:      "/usr/local/bin/ssserver",
	},
	BackendCustom: {
		Type:        BackendCustom,
		Name:        "Custom",
		Description: "Custom TCP service",
		Category:    CategoryCustom,
	},
	BackendReverse: {
		Type:        BackendReverse,
		Name:        "Reverse tunnel",
		Description: "Way out through another server",
		Category:    CategoryBuiltIn,
		Binary:      "/usr/local/bin/dnstm", // dnstm reverse serve
	},
}

// IsInstalled returns true if the backend type's binary is available.
func (info *BackendTypeInfo) IsInstalled() bool {
	if info.Category == CategorySystem || info.Category == CategoryCustom {
		return true
	}
	if info.Binary == "" {
		return false
	}
	_, err := os.Stat(info.Binary)
	return err == nil
}

// GetBackendTypeInfo returns metadata for a backend type.
func GetBackendTypeInfo(t BackendType) *BackendTypeInfo {
	if info, ok := BackendTypeRegistry[t]; ok {
		return &info
	}
	return nil
}

// GetBackendTypes returns the backend types for tunnels of the user's own. A
// reverse backend comes with its tunnel ('dnstm reverse add').
func GetBackendTypes() []BackendType {
	return []BackendType{
		BackendSOCKS,
		BackendSSH,
		BackendShadowsocks,
		BackendCustom,
	}
}

// GetBackendTypeDisplayName returns a human-readable name for a backend type.
func GetBackendTypeDisplayName(t BackendType) string {
	if info := GetBackendTypeInfo(t); info != nil {
		return info.Name
	}
	return string(t)
}
