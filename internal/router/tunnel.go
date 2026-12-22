package router

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/notice"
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
	if !service.IsServiceInstalled(t.ServiceName) {
		return nil
	}
	if err := service.StopService(t.ServiceName); err != nil {
		return err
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

// GetLogs returns recent logs from the tunnel.
func (t *Tunnel) GetLogs(lines int) (string, error) {
	return service.GetServiceLogs(t.ServiceName, lines)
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
	configDir := filepath.Join(ConfigDir, "tunnels", t.Tag)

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
	return filepath.Join(ConfigDir, "tunnels", t.Tag)
}

// RemoveConfigDir removes the tunnel-specific config directory.
func (t *Tunnel) RemoveConfigDir() error {
	configDir := t.GetConfigDir()
	return os.RemoveAll(configDir)
}

// StatusString returns a human-readable status string.
func (t *Tunnel) StatusString() string {
	if t.IsActive() {
		return "Running"
	}
	if t.IsInstalled() {
		return "Stopped"
	}
	return "Not installed"
}

// GetFormattedInfo returns formatted information about the tunnel, with
// port as its Port line.
func (t *Tunnel) GetFormattedInfo(port string) string {
	info := fmt.Sprintf(`Tag:       %s
Transport: %s
Backend:   %s
Domain:    %s
Port:      %s
Service:   %s
Status:    %s
`,
		t.Tag,
		config.GetTransportTypeDisplayName(t.Transport),
		t.Backend,
		t.Domain,
		port,
		t.ServiceName,
		t.StatusString(),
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
		} else if v.ClientIDSize > 0 {
			info += fmt.Sprintf("ClientID:  %d bytes\n", v.ClientIDSize)
		}
		rt := v.RecordType
		if rt == "" {
			rt = "txt"
		}
		info += fmt.Sprintf("Record:    %s\n", rt)
	}
	return info
}
