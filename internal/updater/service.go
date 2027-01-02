package updater

import (
	"slices"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
)

// Seams for tests.
var (
	loadConfig       = config.Load
	isServiceRunning = service.IsServiceRunning
	gaveUp           = service.GaveUp
)

// GetActiveServicesForBinary returns active services that use the specified
// binary, and those that keep crashing or that systemd gave up on: a new
// version may be the cure.
func GetActiveServicesForBinary(binType binary.BinaryType) []string {
	return slices.DeleteFunc(ServicesForBinary(binType), func(name string) bool { return !isServiceRunning(name) && !gaveUp(name) })
}

// ServicesForBinary returns the services that use the specified binary.
func ServicesForBinary(binType binary.BinaryType) []string {
	cfg, err := loadConfig()
	if err != nil || cfg == nil {
		return nil
	}
	return servicesUsing(cfg, binType)
}

// OnDemandFor returns the OnDemand binaries that a server with this config
// needs, also those without a build for this platform: installing one says so.
func OnDemandFor(cfg *config.Config) []binary.BinaryType {
	return slices.DeleteFunc(slices.Clone(binary.Managed), func(binType binary.BinaryType) bool {
		return !binary.DefaultBinaries[binType].OnDemand || len(servicesUsing(cfg, binType)) == 0
	})
}

// servicesUsing returns the services of this config that use the binary.
func servicesUsing(cfg *config.Config, binType binary.BinaryType) []string {
	var services []string
	for _, tunnelCfg := range cfg.Tunnels {
		if tunnelUsesBinary(cfg, &tunnelCfg, binType) {
			services = append(services, router.GetServiceName(tunnelCfg.Tag))
		}
	}
	if binType == binary.BinaryVayDNSClient {
		for _, e := range cfg.Exits {
			services = append(services, reversesvc.ServiceName(e.Tag))
		}
	}
	return services
}

// tunnelUsesBinary checks if a tunnel configuration uses the specified binary.
func tunnelUsesBinary(cfg *config.Config, tunnelCfg *config.TunnelConfig, binType binary.BinaryType) bool {
	switch binType {
	case binary.BinarySlipstreamServer:
		return tunnelCfg.Transport == config.TransportSlipstream

	case binary.BinarySSServer:
		// ssserver is used when backend is shadowsocks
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
