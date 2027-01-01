package dnsrouter

import (
	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/notice"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/system"
)

const (
	ServiceName = "dnstm-dnsrouter"
)

// Service manages the DNS router as a systemd service.
type Service struct {
	binaryPath string
}

// NewService creates a new DNS router service manager.
func NewService() *Service {
	return &Service{
		// The installed path, not the running executable, so a development
		// build never ends up in the unit.
		binaryPath: binary.DnstmPath,
	}
}

// CreateService creates the systemd service for the DNS router.
func (s *Service) CreateService() error {
	return service.CreateGenericService(s.unit())
}

func (s *Service) unit() *service.ServiceConfig {
	return &service.ServiceConfig{
		Name:             ServiceName,
		Description:      "DNSTM DNS Router",
		User:             system.DnstmUser,
		Group:            system.DnstmUser,
		Command:          []string{s.binaryPath, "dnsrouter", "serve"},
		ReadOnlyPaths:    []string{config.ConfigDir},
		BindToPrivileged: true,
	}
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
	if service.UnitMissing(ServiceName) {
		return nil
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

// IsActive checks if the DNS router service is active.
func (s *Service) IsActive() bool {
	return service.IsServiceActive(ServiceName)
}

// IsServiceInstalled checks if the DNS router service unit exists.
func (s *Service) IsServiceInstalled() bool {
	return service.IsServiceInstalled(ServiceName)
}

// IsPresent reports whether the DNS router is installed, or still runs although
// its unit file was deleted.
func (s *Service) IsPresent() bool {
	return s.IsServiceInstalled() || service.IsServiceRunning(ServiceName)
}

// Remove stops the DNS router and removes its unit (RemoveService also
// disables it).
func (s *Service) Remove() error {
	if service.IsServiceRunning(ServiceName) {
		_ = service.StopService(ServiceName)
	}
	return service.RemoveService(ServiceName)
}
