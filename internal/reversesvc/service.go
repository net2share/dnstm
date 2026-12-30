// Package reversesvc manages the systemd services of reverse tunnels, and is
// what they run ('dnstm reverse serve'). Each reverse tunnel has one on both
// sides. On the inside it belongs to the tunnel's own service: the tunnel's
// unit starts it, and the two stop and restart together.
package reversesvc

import (
	"slices"
	"strings"
	"time"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/notice"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/system"
)

// ServicePrefix begins the units' names. A tag cannot have an @, so no
// tunnel's unit has such a name.
const ServicePrefix = "dnstm-reverse@"

// stopTimeout is more than the 3 s that the goodbye to the inside server may
// take.
const stopTimeout = 15 * time.Second

// ServiceName returns the unit's name of the reverse tunnel tag.
func ServiceName(tag string) string { return ServicePrefix + tag }

// Installed returns the names of the installed units.
func Installed() ([]string, error) { return service.InstalledServices(ServicePrefix) }

// Strays returns the tags of installed units that cfg has no reverse tunnel
// for. An older dnstm leaves them, which drops the exits from the config. If
// cfg is not valid, there are none: a typo can hide a reverse tunnel.
func Strays(cfg *config.Config) []string {
	if cfg.Validate() != nil {
		return nil
	}
	names, _ := Installed() // it fails only for a bad pattern
	var tags []string
	for _, name := range names {
		if tag := strings.TrimPrefix(name, ServicePrefix); !slices.Contains(cfg.ReverseTags(), tag) {
			tags = append(tags, tag)
		}
	}
	return tags
}

// CreateService writes the unit of the reverse tunnel tag. On the inside,
// tunnelUnit is the tunnel's own unit; on the outside, it is "".
func CreateService(tag, tunnelUnit string) error {
	if err := service.CreateGenericService(unit(tag, tunnelUnit)); err != nil {
		return err
	}
	// Only the tunnel's unit starts it. One that was left may be enabled.
	if name := ServiceName(tag); tunnelUnit != "" && service.IsServiceEnabled(name) {
		return service.DisableService(name)
	}
	return nil
}

// unit describes the unit. As the SOCKS proxy, it runs as the dnstm user,
// which can read the config file; the tunnels' keys are hidden from it.
func unit(tag, tunnelUnit string) *service.ServiceConfig {
	name := ServiceName(tag)
	return &service.ServiceConfig{
		Name:              name,
		Description:       "dnstm reverse tunnel: " + tag,
		User:              system.DnstmUser,
		Group:             system.DnstmUser,
		Command:           []string{binary.DnstmPath, "reverse", "serve", tag},
		ReadOnlyPaths:     []string{config.ConfigDir},
		InaccessiblePaths: []string{config.TunnelsDir},
		StopsWith:         tunnelUnit,
		RuntimeDirectory:  name,
		StopTimeout:       stopTimeout,
	}
}

// Start enables and starts the service of an exit, or restarts it. A failure
// to enable is a warning.
func Start(tag string) error {
	name := ServiceName(tag)
	if err := service.EnableService(name); err != nil {
		notice.Warnf("failed to enable %s: %v", name, err)
	}
	return service.RestartService(name)
}

// Stop stops and disables the service of an exit.
func Stop(tag string) error {
	name := ServiceName(tag)
	if !service.IsServiceInstalled(name) {
		return nil
	}
	if err := service.StopService(name); err != nil {
		return err
	}
	if err := service.DisableService(name); err != nil {
		notice.Warnf("failed to disable %s: %v", name, err)
	}
	return nil
}

// Remove stops the service and removes its unit. If it is already stopping,
// with its tunnel, this waits for the end.
func Remove(tag string) error {
	name := ServiceName(tag)
	_ = service.StopService(name)
	return service.RemoveService(name)
}
