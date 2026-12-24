// Package proxy manages the systemd service of the built-in SOCKS5 proxy
// ('dnstm socks serve'), which reads its address and credentials from the
// config file.
package proxy

import (
	"fmt"
	"math/rand/v2"
	"net"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/notice"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/system"
)

const (
	// ServiceName is the proxy's systemd unit. Its suffix is reserved as a
	// tunnel tag, since tunnel units are dnstm-<tag>.
	ServiceName = "dnstm-socks"
)

// CreateService writes the proxy's unit.
func CreateService() error {
	return service.CreateGenericService(unit())
}

// unit describes the proxy's unit. It runs as the dnstm user, which can read
// the config file; the tunnels' key directory is hidden from it.
func unit() *service.ServiceConfig {
	return &service.ServiceConfig{
		Name:              ServiceName,
		Description:       "DNSTM SOCKS5 proxy",
		User:              system.DnstmUser,
		Group:             system.DnstmUser,
		Command:           []string{binary.DnstmPath, "socks", "serve"},
		ReadOnlyPaths:     []string{config.ConfigDir},
		InaccessiblePaths: []string{config.TunnelsDir},
	}
}

// Start enables and starts the proxy. A failure to enable is a warning. It
// restarts the unit, since starting one that waits for its next automatic
// restart takes effect only when that comes.
func Start() error {
	if err := service.EnableService(ServiceName); err != nil {
		notice.Warnf("could not enable %s at boot: %v", ServiceName, err)
	}
	return Restart()
}

// Restart restarts the proxy, so it rereads the config.
func Restart() error {
	return service.RestartService(ServiceName)
}

// IsInstalled reports whether the proxy's unit exists.
func IsInstalled() bool {
	return service.IsServiceInstalled(ServiceName)
}

// IsRunning reports whether the proxy is running or starting.
func IsRunning() bool {
	return service.IsServiceRunning(ServiceName)
}

// Remove stops, disables and removes the proxy's unit.
func Remove() error {
	if service.IsServiceRunning(ServiceName) {
		_ = service.StopService(ServiceName)
	}
	return service.RemoveService(ServiceName) // also disables it
}

// FindAvailablePort finds a free loopback TCP port in 10000-59999.
func FindAvailablePort() (int, error) {
	if FindPortHook != nil {
		return FindPortHook()
	}
	for range 100 {
		port := 10000 + rand.IntN(50000)
		if l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
			l.Close()
			return port, nil
		}
	}
	return 0, fmt.Errorf("could not find an available port")
}
