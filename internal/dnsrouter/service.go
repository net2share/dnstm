package dnsrouter

import (
	"github.com/net2share/dnstm/internal/notice"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/system"
)

const (
	ServiceName = "dnstm-dnsrouter"
	BinaryName  = "dnstm-dnsrouter"
)

// Service manages the DNS router as a systemd service.
type Service struct {
	binaryPath string
}

// NewService creates a new DNS router service manager.
func NewService() *Service {
	return &Service{
		binaryPath: getBinaryPath(),
	}
}

func getBinaryPath() string {
	// Always use the installed path for systemd services
	// This prevents issues when running from development locations
	return "/usr/local/bin/dnstm"
}

// CreateService creates the systemd service for the DNS router.
func (s *Service) CreateService() error {
	cfg := &service.ServiceConfig{
		Name:             ServiceName,
		Description:      "DNSTM DNS Router",
		User:             system.DnstmUser,
		Group:            system.DnstmUser,
		Command:          []string{s.binaryPath, "dnsrouter", "serve"},
		ReadOnlyPaths:    []string{"/etc/dnstm"},
		BindToPrivileged: true,
	}

	return service.CreateGenericService(cfg)
}

// Start enables and starts the DNS router, so it also comes back at boot.
// As for tunnels, a failure to enable is a warning, not an error.
func (s *Service) Start() error {
	s.enable()
	return service.StartService(ServiceName)
}

// Stop stops and disables the DNS router.
func (s *Service) Stop() error {
	if err := service.StopService(ServiceName); err != nil {
		return err
	}
	if err := s.Disable(); err != nil {
		notice.Warnf("failed to disable %s: %v", ServiceName, err)
	}
	return nil
}

// Restart enables and restarts the DNS router.
func (s *Service) Restart() error {
	s.enable()
	return service.RestartService(ServiceName)
}

func (s *Service) enable() {
	if err := s.Enable(); err != nil {
		notice.Warnf("failed to enable %s: %v", ServiceName, err)
	}
}

// Enable enables the DNS router service to start on boot.
func (s *Service) Enable() error {
	return service.EnableService(ServiceName)
}

// Disable disables the DNS router service from starting on boot.
func (s *Service) Disable() error {
	return service.DisableService(ServiceName)
}

// GetStatus returns the systemctl status output.
func (s *Service) GetStatus() (string, error) {
	return service.GetServiceStatus(ServiceName)
}

// GetLogs returns recent logs from the service.
func (s *Service) GetLogs(lines int) (string, error) {
	return service.GetServiceLogs(ServiceName, lines)
}

// IsActive checks if the DNS router service is active.
func (s *Service) IsActive() bool {
	return service.IsServiceActive(ServiceName)
}

// IsEnabled checks if the DNS router service is enabled.
func (s *Service) IsEnabled() bool {
	return service.IsServiceEnabled(ServiceName)
}

// IsServiceInstalled checks if the DNS router service unit exists.
func (s *Service) IsServiceInstalled() bool {
	return service.IsServiceInstalled(ServiceName)
}

// Remove stops the DNS router and removes its unit (RemoveService also
// disables it).
func (s *Service) Remove() error {
	if service.IsServiceRunning(ServiceName) {
		_ = service.StopService(ServiceName)
	}
	return service.RemoveService(ServiceName)
}

// StatusString returns a human-readable status string.
func (s *Service) StatusString() string {
	if s.IsActive() {
		return "Running"
	}
	return "Stopped"
}

// EnsureUser ensures the dnstm user exists.
func EnsureUser() error {
	return system.CreateDnstmUser()
}
