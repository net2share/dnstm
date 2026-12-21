package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/net2share/dnstm/internal/syscmd"
)

// ServiceConfig contains configuration for a systemd service.
type ServiceConfig struct {
	Name             string // Service name (e.g., "dnstt-server", "slipstream-server")
	Description      string
	User             string
	Group            string
	Command          []string // Executable path followed by its arguments
	ReadOnlyPaths    []string // Paths that should be read-only
	ReadWritePaths   []string // Paths that should be read-write
	BindToPrivileged bool     // Whether service needs CAP_NET_BIND_SERVICE
}

// RealSystemdManager implements SystemdManager using actual systemd commands.
type RealSystemdManager struct{}

// NewRealSystemdManager creates a new RealSystemdManager.
func NewRealSystemdManager() *RealSystemdManager {
	return &RealSystemdManager{}
}

// CreateService implements SystemdManager.
func (m *RealSystemdManager) CreateService(name string, cfg ServiceConfig) error {
	cfg.Name = name
	return CreateGenericService(&cfg)
}

// RemoveService implements SystemdManager.
func (m *RealSystemdManager) RemoveService(name string) error {
	return RemoveService(name)
}

// StartService implements SystemdManager.
func (m *RealSystemdManager) StartService(name string) error {
	return StartService(name)
}

// StopService implements SystemdManager.
func (m *RealSystemdManager) StopService(name string) error {
	return StopService(name)
}

// RestartService implements SystemdManager.
func (m *RealSystemdManager) RestartService(name string) error {
	return RestartService(name)
}

// EnableService implements SystemdManager.
func (m *RealSystemdManager) EnableService(name string) error {
	return EnableService(name)
}

// DisableService implements SystemdManager.
func (m *RealSystemdManager) DisableService(name string) error {
	return DisableService(name)
}

// IsServiceActive implements SystemdManager.
func (m *RealSystemdManager) IsServiceActive(name string) bool {
	return IsServiceActive(name)
}

// IsServiceEnabled implements SystemdManager.
func (m *RealSystemdManager) IsServiceEnabled(name string) bool {
	return IsServiceEnabled(name)
}

// IsServiceInstalled implements SystemdManager.
func (m *RealSystemdManager) IsServiceInstalled(name string) bool {
	return IsServiceInstalled(name)
}

// GetServiceStatus implements SystemdManager.
func (m *RealSystemdManager) GetServiceStatus(name string) (string, error) {
	return GetServiceStatus(name)
}

// GetServiceLogs implements SystemdManager.
func (m *RealSystemdManager) GetServiceLogs(name string, lines int) (string, error) {
	return GetServiceLogs(name, lines)
}

// DaemonReload implements SystemdManager.
func (m *RealSystemdManager) DaemonReload() error {
	return DaemonReload()
}

// Ensure RealSystemdManager implements SystemdManager.
var _ SystemdManager = (*RealSystemdManager)(nil)

// GetServicePath returns the systemd service file path for a service name.
func GetServicePath(serviceName string) string {
	return filepath.Join(UnitDir, serviceName+".service")
}

// UnitDir is where dnstm writes its systemd unit files.
const UnitDir = "/etc/systemd/system"

// InstalledServices returns the names (without ".service") of unit files in
// UnitDir whose name starts with prefix.
func InstalledServices(prefix string) ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(UnitDir, prefix+"*.service"))
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(matches))
	for _, m := range matches {
		names = append(names, strings.TrimSuffix(filepath.Base(m), ".service"))
	}
	return names, nil
}

// runSystemctl executes a systemctl command and returns a formatted error on failure.
func runSystemctl(action, serviceName string) error {
	cmd := syscmd.Command("systemctl", action, serviceName)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("failed to %s service: %s: %w", action, strings.TrimSpace(string(output)), err)
	}
	return nil
}

// CreateGenericService writes the unit file for cfg and reloads systemd.
func CreateGenericService(cfg *ServiceConfig) error {
	content, err := renderUnit(cfg)
	if err != nil {
		return err
	}
	if err := os.WriteFile(GetServicePath(cfg.Name), []byte(content), 0644); err != nil {
		return fmt.Errorf("failed to write service file: %w", err)
	}
	return DaemonReload()
}

// EnableService enables a systemd service.
func EnableService(serviceName string) error {
	return runSystemctl("enable", serviceName)
}

// DisableService disables a systemd service.
func DisableService(serviceName string) error {
	return runSystemctl("disable", serviceName)
}

// StartService starts a systemd service. A failed state and its start-rate
// counter are reset first: an explicit start (often one of several config
// changes in a row) must not be refused by the limit meant for crash loops.
func StartService(serviceName string) error {
	_ = runSystemctl("reset-failed", serviceName)
	return runSystemctl("start", serviceName)
}

// StopService stops a systemd service.
func StopService(serviceName string) error {
	return runSystemctl("stop", serviceName)
}

// RestartService restarts a systemd service, resetting its failed state and
// start-rate counter first (see StartService).
func RestartService(serviceName string) error {
	_ = runSystemctl("reset-failed", serviceName)
	return runSystemctl("restart", serviceName)
}

// TryRestartService restarts a service only if it is running.
func TryRestartService(serviceName string) error {
	return runSystemctl("try-restart", serviceName)
}

// IsServiceActive checks if a service is active.
func IsServiceActive(serviceName string) bool {
	return ActiveState(serviceName) == "active"
}

// IsServiceRunning reports whether a service is active or on its way there
// (starting, reloading, or waiting to be restarted after a crash).
func IsServiceRunning(serviceName string) bool {
	return IsRunningState(ActiveState(serviceName))
}

// ActiveState returns the service's state as 'systemctl is-active' gives it.
func ActiveState(serviceName string) string {
	output, _ := syscmd.Command("systemctl", "is-active", serviceName).Output()
	return strings.TrimSpace(string(output))
}

// IsRunningState reports whether an ActiveState counts as running.
func IsRunningState(state string) bool {
	switch state {
	case "active", "activating", "reloading":
		return true
	}
	return false
}

// IsServiceEnabled checks if a service is enabled.
func IsServiceEnabled(serviceName string) bool {
	cmd := syscmd.Command("systemctl", "is-enabled", serviceName)
	output, _ := cmd.Output()
	return strings.TrimSpace(string(output)) == "enabled"
}

// IsServiceInstalled checks if a service unit file exists.
func IsServiceInstalled(serviceName string) bool {
	_, err := os.Stat(GetServicePath(serviceName))
	return err == nil
}

// GetServiceStatus returns the systemctl status output for a service.
func GetServiceStatus(serviceName string) (string, error) {
	cmd := syscmd.Command("systemctl", "status", serviceName, "--no-pager", "-l")
	output, err := cmd.CombinedOutput()
	return string(output), err
}

// GetServiceLogs returns recent logs for a service.
func GetServiceLogs(serviceName string, lines int) (string, error) {
	cmd := syscmd.Command("journalctl", "-u", serviceName, "-n", fmt.Sprintf("%d", lines), "--no-pager")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("failed to get logs: %w", err)
	}
	return string(output), nil
}

// RemoveService disables a service and deletes its unit file. Disabling
// first removes the [Install] links too; otherwise a unit recreated under the
// same name would come back enabled and start at boot.
func RemoveService(serviceName string) error {
	_ = runSystemctl("disable", serviceName)
	servicePath := GetServicePath(serviceName)
	if err := os.Remove(servicePath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to remove service file: %w", err)
	}
	return DaemonReload()
}

// SetServicePermissions sets permissions for service files.
func SetServicePermissions(user, group string, privateKeyFile, publicKeyFile, configDir string) error {
	ownership := user + ":" + group

	if privateKeyFile != "" {
		if err := syscmd.Command("chown", ownership, privateKeyFile).Run(); err != nil {
			return fmt.Errorf("failed to chown private key: %w", err)
		}
		if err := syscmd.Command("chmod", "600", privateKeyFile).Run(); err != nil {
			return fmt.Errorf("failed to chmod private key: %w", err)
		}
	}
	if publicKeyFile != "" {
		if err := syscmd.Command("chown", ownership, publicKeyFile).Run(); err != nil {
			return fmt.Errorf("failed to chown public key: %w", err)
		}
		if err := syscmd.Command("chmod", "644", publicKeyFile).Run(); err != nil {
			return fmt.Errorf("failed to chmod public key: %w", err)
		}
	}

	if err := syscmd.Command("chown", "-R", ownership, configDir).Run(); err != nil {
		return fmt.Errorf("failed to chown config directory: %w", err)
	}

	return nil
}

// DaemonReload reloads systemd daemon.
func DaemonReload() error {
	return syscmd.Command("systemctl", "daemon-reload").Run()
}
