package config

import (
	"errors"
	"fmt"
	"net"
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
		if err := c.Tunnels[i].CheckUsable(); err != nil {
			return fmt.Errorf("tunnel '%s': %w", c.Tunnels[i].Tag, err)
		}
	}
	return nil
}

// CheckUsable is Config.CheckUsable for one tunnel.
func (t *TunnelConfig) CheckUsable() error {
	if len(t.Tag) > maxTagLen {
		return fmt.Errorf("tag is longer than %d characters", maxTagLen)
	}
	if t.Transport != TransportVayDNS || t.VayDNS == nil {
		return nil
	}
	if err := CheckInterval(t.VayDNS.ResolvedVayDNSIdleTimeout()); err != nil {
		return fmt.Errorf("invalid vaydns.idle_timeout: %w", err)
	}
	if err := CheckInterval(t.VayDNS.ResolvedVayDNSKeepAlive()); err != nil {
		return fmt.Errorf("invalid vaydns.keep_alive: %w", err)
	}
	return nil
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
