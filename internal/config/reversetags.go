package config

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
)

// A reverse tunnel has one tag on each side: inside, where it is a tunnel
// with a backend of its own, that of the tunnel; outside, that of the exit.

// IsReverse reports whether t is the inside part of a reverse tunnel.
func (c *Config) IsReverse(t *TunnelConfig) bool {
	b := c.GetBackendByTag(t.Backend)
	return b != nil && b.Type == BackendReverse
}

// GetExitByTag returns an exit by its tag.
func (c *Config) GetExitByTag(tag string) *ExitConfig {
	for i := range c.Exits {
		if c.Exits[i].Tag == tag {
			return &c.Exits[i]
		}
	}
	return nil
}

// ReverseTags returns the tags of the reverse tunnels, those of this server's
// own ways out first.
func (c *Config) ReverseTags() []string {
	var tags []string
	for i := range c.Tunnels {
		if c.IsReverse(&c.Tunnels[i]) {
			tags = append(tags, c.Tunnels[i].Tag)
		}
	}
	for _, e := range c.Exits {
		tags = append(tags, e.Tag)
	}
	return tags
}

// ResolveReverseTag is ResolveTunnelTag for reverse tunnels, on both sides.
func (c *Config) ResolveReverseTag(tag string) (string, error) {
	return resolveTag("reverse tunnel", tag, c.ReverseTags())
}

// ReverseTagTaken is TunnelTagTaken for a new reverse tunnel, on either side.
// Its tag must be free for the tunnel and for the backend.
func (c *Config) ReverseTagTaken(tag string) string {
	tags := c.ReverseTags()
	for _, t := range c.Tunnels {
		tags = append(tags, t.Tag)
	}
	for _, b := range c.Backends {
		tags = append(tags, b.Tag)
	}
	return tagTaken(tag, tags)
}

// CheckReverse checks what 'dnstm reverse serve' needs of the reverse tunnel
// tag, as the config may have been edited by hand.
func (c *Config) CheckReverse(tag string) error {
	if e := c.GetExitByTag(tag); e != nil {
		return e.Check()
	}
	t := c.GetTunnelByTag(tag)
	if t == nil || !c.IsReverse(t) {
		return errors.New("no such reverse tunnel in the config")
	}
	return c.GetBackendByTag(t.Backend).validateReverse()
}

// Check checks an exit, which need not be in a config yet.
func (e *ExitConfig) Check() error { return e.validate() }

// validateReverseTags checks that a tag names one reverse tunnel, and that
// each reverse backend has one tunnel: its service listens on its address.
func (c *Config) validateReverseTags() error {
	tunnels := make(map[string]string) // by backend
	for i := range c.Tunnels {
		t := &c.Tunnels[i]
		if !c.IsReverse(t) {
			continue
		}
		if other, ok := tunnels[t.Backend]; ok {
			return fmt.Errorf("tunnel '%s': the reverse backend '%s' belongs to '%s' already", t.Tag, t.Backend, other)
		}
		tunnels[t.Backend] = t.Tag
		if c.GetExitByTag(t.Tag) != nil {
			return fmt.Errorf("exit '%s': the tag is already used by a reverse tunnel", t.Tag)
		}
	}
	for _, e := range c.Exits {
		if IsReservedTag(e.Tag) {
			return fmt.Errorf("exit '%s': tag is reserved", e.Tag)
		}
	}
	return nil
}

// defaultProxyPort is the usual port of a SOCKS proxy.
const defaultProxyPort = 1080

// FreeProxyPort returns the port for the proxy of a new reverse tunnel: the
// usual one, or the next that is free.
func (c *Config) FreeProxyPort() int {
	port := defaultProxyPort
	for port < 65535 && c.CheckProxyPort(port) != nil {
		port++
	}
	return port
}

// CheckProxyPort checks a port for a new service on 127.0.0.1. One in the
// config counts as used also while nothing listens there.
func (c *Config) CheckProxyPort(port int) error {
	if port < 1024 || port > 65535 {
		return errors.New("the port must be between 1024 and 65535")
	}
	used := c.getUsedPorts()[port] || slices.ContainsFunc(c.Backends, func(b BackendConfig) bool {
		addresses := []string{b.Address}
		if b.Reverse != nil {
			addresses = append(addresses, b.Reverse.Proxy)
		}
		return slices.ContainsFunc(addresses, func(a string) bool {
			ap, err := netip.ParseAddrPort(a)
			return err == nil && ap.Addr().IsLoopback() && int(ap.Port()) == port
		})
	})
	if used || !IsPortFree(port) {
		return fmt.Errorf("port %d is already in use", port)
	}
	return nil
}
