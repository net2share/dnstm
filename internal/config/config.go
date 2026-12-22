// Package config provides configuration types and loading for dnstm.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	ConfigDir  = "/etc/dnstm"
	ConfigFile = "config.json"
)

// TunnelsDir holds one key-material directory per tunnel. It is a variable so
// tests can point it at a temporary directory.
var TunnelsDir = filepath.Join(ConfigDir, "tunnels")

// Config is the main dnstm configuration.
type Config struct {
	Listen   ListenConfig    `json:"listen,omitempty"`
	Proxy    ProxyConfig     `json:"proxy,omitempty"`
	Backends []BackendConfig `json:"backends,omitempty"`
	Tunnels  []TunnelConfig  `json:"tunnels,omitempty"`
	Route    RouteConfig     `json:"route,omitempty"`
}

// ProxyConfig configures the built-in SOCKS proxy.
type ProxyConfig struct {
	Port int `json:"port,omitempty"`
}

// ListenConfig configures the DNS listener.
type ListenConfig struct {
	Address string `json:"address,omitempty"`
}

// RouteConfig configures routing mode and active tunnel.
type RouteConfig struct {
	Mode    string `json:"mode,omitempty"`
	Active  string `json:"active,omitempty"`
	Default string `json:"default,omitempty"`
}

// Load reads the configuration from disk.
func Load() (*Config, error) {
	return LoadFromPath(filepath.Join(ConfigDir, ConfigFile))
}

// LoadFromPath reads the configuration from a specific path.
func LoadFromPath(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read config: %w", err)
	}
	return Parse(data)
}

// Parse decodes a configuration, as LoadFromPath does after reading it.
func Parse(data []byte) (*Config, error) {
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config: %w", err)
	}
	cfg.Normalize()
	return &cfg, nil
}

// Normalize trims values that tools ignore anyway, so validation does not
// reject them: surrounding whitespace, and a trailing dot on tunnel domains.
func (c *Config) Normalize() {
	for i := range c.Tunnels {
		t := &c.Tunnels[i]
		t.Domain = NormalizeDomain(t.Domain)
		if t.VayDNS != nil {
			t.VayDNS.Fallback = strings.TrimSpace(t.VayDNS.Fallback)
		}
	}
	for i := range c.Backends {
		c.Backends[i].Address = strings.TrimSpace(c.Backends[i].Address)
	}
}

// NormalizeDomain trims surrounding whitespace and one trailing dot.
func NormalizeDomain(s string) string {
	return strings.TrimSuffix(strings.TrimSpace(s), ".")
}

// Save validates the configuration and writes it to the system location.
// An invalid configuration is never written, so every command that reads the
// config can rely on it being valid.
func (c *Config) Save() error {
	return c.saveValidated(filepath.Join(ConfigDir, ConfigFile))
}

// saveValidated validates the config and writes it to path; an invalid
// config is never written.
func (c *Config) saveValidated(path string) error {
	if err := c.Validate(); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	return c.SaveToPath(path)
}

// SaveToPath writes the configuration to a specific path.
func (c *Config) SaveToPath(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	if err := WriteConfigFile(path, data); err != nil {
		return fmt.Errorf("failed to write config: %w", err)
	}

	return nil
}

// configGroup may read the config file: dnstm's services run as it. The
// file holds the backends' credentials, so nobody else may.
const configGroup = "dnstm"

// WriteConfigFile writes a config file atomically, readable by root and,
// when dnstm runs as root and the group exists, by the dnstm group.
func WriteConfigFile(path string, data []byte) error {
	gid := -1
	if os.Geteuid() == 0 {
		if g, err := user.LookupGroup(configGroup); err == nil {
			gid, _ = strconv.Atoi(g.Gid)
		}
	}
	return writeFileAtomic(path, data, 0640, gid)
}

// WriteFileAtomic writes data to a temporary file in the same directory and
// renames it over path, so readers never see a partially written file.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	return writeFileAtomic(path, data, perm, -1)
}

// writeFileAtomic is WriteFileAtomic, also giving the file group gid unless
// it is -1.
func writeFileAtomic(path string, data []byte, perm os.FileMode, gid int) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if gid != -1 {
		if err := tmp.Chown(-1, gid); err != nil {
			tmp.Close()
			return err
		}
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// Default returns a default configuration.
func Default() *Config {
	return &Config{
		Listen: ListenConfig{
			Address: DefaultListenAddress,
		},
		Backends: []BackendConfig{},
		Tunnels:  []TunnelConfig{},
		Route: RouteConfig{
			Mode: "single",
		},
	}
}

// IsSingleMode returns true if running in single-tunnel mode.
func (c *Config) IsSingleMode() bool {
	return c.Route.Mode == "" || c.Route.Mode == "single"
}

// IsMultiMode returns true if running in multi-tunnel mode.
func (c *Config) IsMultiMode() bool {
	return c.Route.Mode == "multi"
}

// GetBackendByTag returns a backend by its tag.
func (c *Config) GetBackendByTag(tag string) *BackendConfig {
	for i := range c.Backends {
		if c.Backends[i].Tag == tag {
			return &c.Backends[i]
		}
	}
	return nil
}

// ResolveTunnelTag returns the tag of the tunnel a user's tag names: the
// tunnel with exactly that tag, or else the one whose tag differs only in
// case. A tag that names no tunnel comes back unchanged, for the caller to
// report; one that matches several tunnels only in case is an error.
func (c *Config) ResolveTunnelTag(tag string) (string, error) {
	tags := make([]string, len(c.Tunnels))
	for i, t := range c.Tunnels {
		tags[i] = t.Tag
	}
	return resolveTag("tunnel", tag, tags)
}

// ResolveBackendTag is ResolveTunnelTag for backends.
func (c *Config) ResolveBackendTag(tag string) (string, error) {
	tags := make([]string, len(c.Backends))
	for i, b := range c.Backends {
		tags[i] = b.Tag
	}
	return resolveTag("backend", tag, tags)
}

// TunnelTagTaken returns the tag of a tunnel whose tag equals tag ignoring
// case (that tag itself if a tunnel has it), or "" if there is none.
func (c *Config) TunnelTagTaken(tag string) string {
	tags := make([]string, len(c.Tunnels))
	for i, t := range c.Tunnels {
		tags[i] = t.Tag
	}
	return tagTaken(tag, tags)
}

// BackendTagTaken is TunnelTagTaken for backends.
func (c *Config) BackendTagTaken(tag string) string {
	tags := make([]string, len(c.Backends))
	for i, b := range c.Backends {
		tags[i] = b.Tag
	}
	return tagTaken(tag, tags)
}

func tagTaken(tag string, tags []string) string {
	if slices.Contains(tags, tag) {
		return tag
	}
	for _, t := range tags {
		if strings.EqualFold(t, tag) {
			return t
		}
	}
	return ""
}

func resolveTag(kind, tag string, tags []string) (string, error) {
	if slices.Contains(tags, tag) {
		return tag, nil
	}
	var folded []string
	for _, t := range tags {
		if strings.EqualFold(t, tag) {
			folded = append(folded, t)
		}
	}
	switch len(folded) {
	case 0:
		return tag, nil
	case 1:
		return folded[0], nil
	}
	return "", fmt.Errorf("%s tag '%s' matches '%s'; use the exact tag", kind, tag, strings.Join(folded, "', '"))
}

// GetTunnelByTag returns a tunnel by its tag.
func (c *Config) GetTunnelByTag(tag string) *TunnelConfig {
	for i := range c.Tunnels {
		if c.Tunnels[i].Tag == tag {
			return &c.Tunnels[i]
		}
	}
	return nil
}

// GetActiveTunnel returns the active tunnel tag in single mode.
func (c *Config) GetActiveTunnel() string {
	if c.IsSingleMode() {
		return c.Route.Active
	}
	return c.Route.Default
}

// SetActiveTunnel sets the active tunnel in single mode.
func (c *Config) SetActiveTunnel(tag string) error {
	if tag != "" {
		if c.GetTunnelByTag(tag) == nil {
			return fmt.Errorf("tunnel '%s' does not exist", tag)
		}
	}
	c.Route.Active = tag
	return nil
}

// GetEnabledTunnels returns all enabled tunnels.
func (c *Config) GetEnabledTunnels() []*TunnelConfig {
	var tunnels []*TunnelConfig
	for i := range c.Tunnels {
		if c.Tunnels[i].IsEnabled() {
			tunnels = append(tunnels, &c.Tunnels[i])
		}
	}
	return tunnels
}

// GetTunnelsUsingBackend returns tunnels that reference a specific backend.
func (c *Config) GetTunnelsUsingBackend(backendTag string) []*TunnelConfig {
	var tunnels []*TunnelConfig
	for i := range c.Tunnels {
		if c.Tunnels[i].Backend == backendTag {
			tunnels = append(tunnels, &c.Tunnels[i])
		}
	}
	return tunnels
}

// ConfigExists checks if the config file exists.
func ConfigExists() bool {
	_, err := os.Stat(filepath.Join(ConfigDir, ConfigFile))
	return err == nil
}

// GetConfigPath returns the path to the config file.
func GetConfigPath() string {
	return filepath.Join(ConfigDir, ConfigFile)
}
