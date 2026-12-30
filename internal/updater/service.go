package updater

import (
	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
)

// Seams for tests.
var (
	loadConfig      = config.Load
	isServiceActive = service.IsServiceActive
)

// GetActiveServicesForBinary returns active services that use the specified binary.
func GetActiveServicesForBinary(binType binary.BinaryType) []string {
	var services []string

	switch binType {
	case binary.BinarySlipstreamServer, binary.BinarySSServer, binary.BinaryDNSTTServer, binary.BinaryVayDNSServer:
		// Check tunnel services
		cfg, err := config.Load()
		if err != nil || cfg == nil {
			return services
		}

		for _, tunnelCfg := range cfg.Tunnels {
			tunnel := router.NewTunnel(&tunnelCfg)
			if !tunnel.IsActive() {
				continue
			}

			// Check if this tunnel uses the binary
			if tunnelUsesBinary(&tunnelCfg, binType) {
				services = append(services, tunnel.ServiceName)
			}
		}

	case binary.BinaryVayDNSClient:
		cfg, err := loadConfig()
		if err != nil {
			return services
		}
		for _, e := range cfg.Exits {
			if name := reversesvc.ServiceName(e.Tag); isServiceActive(name) {
				services = append(services, name)
			}
		}
	}

	return services
}

// tunnelUsesBinary checks if a tunnel configuration uses the specified binary.
func tunnelUsesBinary(tunnelCfg *config.TunnelConfig, binType binary.BinaryType) bool {
	switch binType {
	case binary.BinarySlipstreamServer:
		return tunnelCfg.Transport == config.TransportSlipstream

	case binary.BinarySSServer:
		// ssserver is used when backend is shadowsocks
		cfg, err := config.Load()
		if err != nil || cfg == nil {
			return false
		}
		backend := cfg.GetBackendByTag(tunnelCfg.Backend)
		if backend == nil {
			return false
		}
		return backend.Type == config.BackendShadowsocks

	case binary.BinaryDNSTTServer:
		return tunnelCfg.Transport == config.TransportDNSTT

	case binary.BinaryVayDNSServer:
		return tunnelCfg.Transport == config.TransportVayDNS
	}

	return false
}
