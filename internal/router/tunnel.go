package router

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/notice"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/syscmd"
	"github.com/net2share/dnstm/internal/system"
)

// Tunnel represents a running DNS tunnel.
type Tunnel struct {
	Tag         string
	Transport   config.TransportType
	Backend     string
	Domain      string
	Port        int
	ServiceName string
	Config      *config.TunnelConfig
}

// NewTunnel creates a new tunnel from configuration.
func NewTunnel(cfg *config.TunnelConfig) *Tunnel {
	return &Tunnel{
		Tag:         cfg.Tag,
		Transport:   cfg.Transport,
		Backend:     cfg.Backend,
		Domain:      cfg.Domain,
		Port:        cfg.Port,
		ServiceName: GetServiceName(cfg.Tag),
		Config:      cfg,
	}
}

// Start enables and starts the tunnel service.
func (t *Tunnel) Start() error {
	if err := service.EnableService(t.ServiceName); err != nil {
		notice.Warnf("failed to enable service %s: %v", t.ServiceName, err)
	}
	return service.StartService(t.ServiceName)
}

// Stop stops and disables the tunnel service.
func (t *Tunnel) Stop() error {
	// One whose unit file was deleted may still run.
	if !service.IsServiceInstalled(t.ServiceName) && !t.IsRunning() {
		return nil
	}
	if err := service.StopService(t.ServiceName); err != nil {
		return err
	}
	if service.UnitMissing(t.ServiceName) {
		return nil
	}
	if err := service.DisableService(t.ServiceName); err != nil {
		notice.Warnf("failed to disable service %s: %v", t.ServiceName, err)
	}
	return nil
}

// Restart enables and restarts the tunnel service.
func (t *Tunnel) Restart() error {
	if err := service.EnableService(t.ServiceName); err != nil {
		notice.Warnf("failed to enable service %s: %v", t.ServiceName, err)
	}
	return service.RestartService(t.ServiceName)
}

// IsActive checks if the tunnel is currently running.
func (t *Tunnel) IsActive() bool {
	return service.IsServiceActive(t.ServiceName)
}

// IsRunning reports whether the tunnel's service is running or trying to:
// starting, or waiting to be restarted after a crash.
func (t *Tunnel) IsRunning() bool {
	return service.IsServiceRunning(t.ServiceName)
}

// IsUnitEnabled reports whether the tunnel's service starts at boot.
func (t *Tunnel) IsUnitEnabled() bool {
	return service.IsServiceEnabled(t.ServiceName)
}

// IsInstalled checks if the tunnel service is installed.
func (t *Tunnel) IsInstalled() bool {
	return service.IsServiceInstalled(t.ServiceName)
}

// RemoveService stops the tunnel and removes its unit (RemoveService also
// disables it).
func (t *Tunnel) RemoveService() error {
	service.StopService(t.ServiceName)
	return service.RemoveService(t.ServiceName)
}

// SetPermissions sets the correct permissions for the tunnel files.
func (t *Tunnel) SetPermissions() error {
	configDir := t.GetConfigDir()

	// Set ownership of tunnel config directory
	if err := syscmd.Command("chown", "-R", system.DnstmUser+":"+system.DnstmUser, configDir).Run(); err != nil {
		notice.Warnf("failed to set ownership on %s: %v", configDir, err)
	}
	if err := syscmd.Command("chmod", "750", configDir).Run(); err != nil {
		notice.Warnf("failed to set permissions on %s: %v", configDir, err)
	}

	return nil
}

// GetConfigDir returns the tunnel-specific config directory.
func (t *Tunnel) GetConfigDir() string {
	return filepath.Join(config.TunnelsDir, t.Tag)
}

// RemoveConfigDir removes the tunnel-specific config directory.
func (t *Tunnel) RemoveConfigDir() error {
	configDir := t.GetConfigDir()
	return os.RemoveAll(configDir)
}

// serviceStates is a seam for tests.
var serviceStates = service.States

// State is what systemd knows about the tunnel's service.
func (t *Tunnel) State() service.State {
	return serviceStates([]string{t.ServiceName})[t.ServiceName]
}

// TunnelStates returns the state of every tunnel's service, by tag. A reverse
// tunnel is failing as well if its other service does not run.
func TunnelStates(cfg *config.Config) map[string]service.State {
	var names []string
	for i := range cfg.Tunnels {
		t := &cfg.Tunnels[i]
		names = append(names, GetServiceName(t.Tag))
		if cfg.IsReverse(t) {
			names = append(names, reversesvc.ServiceName(t.Tag))
		}
	}
	byService := serviceStates(names)
	states := map[string]service.State{}
	for i := range cfg.Tunnels {
		t := &cfg.Tunnels[i]
		state := byService[GetServiceName(t.Tag)]
		if other := byService[reversesvc.ServiceName(t.Tag)]; cfg.IsReverse(t) && state.Active && (!other.Active || other.Failing) {
			state.Failing = true
		}
		states[t.Tag] = state
	}
	return states
}

// StatusString returns a human-readable status string.
func (t *Tunnel) StatusString() string {
	word := t.State().Word()
	if word == "Stopped" && !t.IsInstalled() {
		return "Not installed"
	}
	return word
}

// GetFormattedInfo returns formatted information about the tunnel, with
// port and status as those lines.
func (t *Tunnel) GetFormattedInfo(port, status string) string {
	domainLabel, domains := "Domain:", []string{t.Domain}
	if t.Config != nil && len(t.Config.Domains) > 0 {
		domainLabel, domains = "Domains:", t.Config.AllDomains()
	}
	info := fmt.Sprintf(`Tag:       %s
Transport: %s
Backend:   %s
%-10s %s
Port:      %s
Service:   %s
Status:    %s
`,
		t.Tag,
		config.GetTransportTypeDisplayName(t.Transport),
		t.Backend,
		domainLabel, strings.Join(domains, ", "),
		port,
		t.ServiceName,
		status,
	)
	if t.Transport == config.TransportDNSTT && t.Config != nil && t.Config.DNSTT != nil {
		info += fmt.Sprintf("MTU:       %d\n", t.Config.DNSTT.MTU)
	}
	if t.Transport == config.TransportVayDNS && t.Config != nil && t.Config.VayDNS != nil {
		v := t.Config.VayDNS
		info += fmt.Sprintf("MTU:       %d\n", v.MTU)
		info += fmt.Sprintf("Idle:      %s\n", v.ResolvedVayDNSIdleTimeout())
		info += fmt.Sprintf("Keepalive: %s\n", v.ResolvedVayDNSKeepAlive())
		if v.DnsttCompat {
			info += "Compat:    dnstt\n"
		} else {
			info += fmt.Sprintf("ClientID:  %s\n", v.ClientIDSizeText())
		}
		rt := v.RecordType
		if rt == "" {
			rt = "txt"
		}
		info += fmt.Sprintf("Record:    %s\n", rt)
	}
	return info
}
