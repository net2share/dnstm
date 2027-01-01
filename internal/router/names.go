package router

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/service"
)

var adjectives = []string{
	"swift", "quick", "silent", "hidden", "shadow",
	"bright", "dark", "rapid", "fast", "eager",
	"quiet", "stealth", "brave", "bold", "calm",
	"cool", "deep", "wild", "free", "pure",
	"safe", "sharp", "smart", "soft", "warm",
	"wise", "frost", "storm", "night", "dawn",
}

var nouns = []string{
	"tunnel", "stream", "channel", "bridge", "gateway",
	"path", "route", "link", "portal", "passage",
	"conduit", "relay", "proxy", "node", "point",
	"eagle", "falcon", "hawk", "raven", "wolf",
	"tiger", "lion", "bear", "fox", "owl",
	"river", "ocean", "cloud", "star", "moon",
}

var nameRegex = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

// GenerateName generates a random adjective-noun name.
func GenerateName() string {
	adj := adjectives[rand.IntN(len(adjectives))]
	noun := nouns[rand.IntN(len(nouns))]
	return adj + "-" + noun
}

// MaxTagLen is the longest tag that ValidateTag accepts.
const MaxTagLen = 63

// ValidateTag validates a tag.
func ValidateTag(tag string) error {
	if tag == "" {
		return fmt.Errorf("tag cannot be empty")
	}

	if len(tag) < 3 {
		return fmt.Errorf("tag must be at least 3 characters")
	}

	if len(tag) > MaxTagLen {
		return fmt.Errorf("tag must be at most %d characters", MaxTagLen)
	}

	if !nameRegex.MatchString(tag) {
		return fmt.Errorf("tag must start with a lowercase letter and contain only lowercase letters, numbers, and hyphens")
	}

	if config.IsReservedTag(tag) {
		return fmt.Errorf("tag '%s' is reserved", tag)
	}

	return nil
}

// NormalizeTag normalizes a tag to lowercase and replaces underscores with hyphens.
func NormalizeTag(tag string) string {
	tag = strings.ToLower(tag)
	tag = strings.ReplaceAll(tag, "_", "-")
	tag = strings.ReplaceAll(tag, " ", "-")
	return tag
}

// ServicePrefix is the prefix of every dnstm systemd unit name.
const ServicePrefix = "dnstm-"

// InstalledTunnelUnits returns the installed tunnel units: every dnstm unit
// but the DNS router, the SOCKS proxy and the services of reverse tunnels. Those
// that still run although their file was deleted are among them.
func InstalledTunnelUnits() ([]string, error) {
	names, err := service.InstalledServices(ServicePrefix)
	if err != nil {
		return nil, err
	}
	names = append(names, service.RunningWithoutUnit(ServicePrefix)...)
	return slices.DeleteFunc(names, func(n string) bool { return !isTunnelUnit(n) }), nil
}

// isTunnelUnit reports whether a dnstm unit is a tunnel's.
func isTunnelUnit(name string) bool {
	return name != dnsrouter.ServiceName && name != proxy.ServiceName && !strings.HasPrefix(name, reversesvc.ServicePrefix)
}

// GetServiceName returns the systemd service name for a tunnel.
func GetServiceName(tag string) string {
	return ServicePrefix + tag
}

// GenerateUniqueTunnelTag generates a unique tag that doesn't conflict with existing tunnels.
// This function takes a slice of tunnel configs directly.
func GenerateUniqueTunnelTag(tunnels []config.TunnelConfig) string {
	maxAttempts := 100
	existingTags := make(map[string]bool)
	for _, t := range tunnels {
		existingTags[t.Tag] = true
	}

	for i := 0; i < maxAttempts; i++ {
		tag := GenerateName()
		if !existingTags[tag] {
			return tag
		}
	}
	// Fallback: add a random suffix
	return GenerateName() + fmt.Sprintf("-%d", rand.IntN(1000))
}

// GenerateUniqueBackendTag generates a unique tag that doesn't conflict with existing backends.
func GenerateUniqueBackendTag(backends []config.BackendConfig) string {
	maxAttempts := 100
	existingTags := make(map[string]bool)
	for _, b := range backends {
		existingTags[b.Tag] = true
	}

	for i := 0; i < maxAttempts; i++ {
		tag := GenerateName()
		if !existingTags[tag] {
			return tag
		}
	}
	// Fallback: add a random suffix
	return GenerateName() + fmt.Sprintf("-%d", rand.IntN(1000))
}
