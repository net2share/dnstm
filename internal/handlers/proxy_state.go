package handlers

import (
	"fmt"
	"slices"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/router"
)

// needsProxy reports whether the tunnel's traffic goes through the built-in
// SOCKS proxy.
func needsProxy(cfg *config.Config, t config.TunnelConfig) bool {
	b := cfg.GetBackendByTag(t.Backend)
	return b != nil && (b.IsBuiltinSocks() || b.BlocksPrivate())
}

// withNeededProxy adds the SOCKS proxy to the services to run if one of them
// is a tunnel that needs it.
func withNeededProxy(cfg *config.Config, names []string) []string {
	needed := slices.ContainsFunc(cfg.Tunnels, func(t config.TunnelConfig) bool {
		return needsProxy(cfg, t) && slices.Contains(names, router.GetServiceName(t.Tag))
	})
	if needed && !slices.Contains(names, proxy.ServiceName) {
		return append(slices.Clone(names), proxy.ServiceName)
	}
	return names
}

// Seams for tests.
var (
	proxyInstalled = proxy.IsInstalled
	startProxy     = proxy.Start
	portInUse      = proxy.PortInUse
)

// otherProxy reports whether another program listens on the port of the SOCKS
// proxy, which does not run: an admin may use a proxy of their own, and a
// server whose upgrade from v0.7 failed keeps microsocks.
func otherProxy(cfg *config.Config) bool {
	b := cfg.GetBackendByTag(config.BuiltinSocksTag)
	return b != nil && portInUse(b.Address)
}

// startNeededProxy starts the SOCKS proxy if it does not run and one of the
// named services needs it. It returns the services to check afterwards. If
// another program listens on the proxy's port, it only says so.
func startNeededProxy(ctx *actions.Context, cfg *config.Config, names []string) ([]string, error) {
	running := isServiceActive(proxy.ServiceName)
	needed := withNeededProxy(cfg, names)
	if !proxyInstalled() || !slices.Contains(needed, proxy.ServiceName) {
		return names, nil
	}
	if running {
		return needed, nil
	}
	if otherProxy(cfg) {
		if !slices.Contains(names, proxy.ServiceName) { // else checkTunnels reports it
			ctx.Output.Info("Another program listens on the SOCKS proxy's port, so dnstm-socks is not started")
		}
		return names, nil
	}
	ctx.Output.Info("Starting the SOCKS proxy...")
	return needed, startProxy()
}

// changeRoute changes the mode or the active tunnel with changeServices. Then
// it starts the SOCKS proxy if a tunnel that runs now needs it. failed and
// done begin the error if the change, or only the proxy, failed.
func changeRoute(ctx *actions.Context, cfg *config.Config, failed, done string, change func() error, mustRun func() []string) error {
	defer holdChange()()
	if err := changeServices(ctx, change, mustRun); err != nil {
		return fmt.Errorf("%s: %w", failed, err)
	}
	if s := serviceStates([]string{proxy.ServiceName})[proxy.ServiceName]; s.Active && !s.Failing {
		return nil
	}
	check, err := startNeededProxy(ctx, cfg, servicesToRun(cfg))
	if err == nil && slices.Contains(check, proxy.ServiceName) {
		err = checkRunning([]string{proxy.ServiceName})
	}
	if err != nil {
		return fmt.Errorf("%s, but the SOCKS proxy is not running: %w", done, err)
	}
	return nil
}

// ProxyDown reports whether a tunnel runs that carries no traffic because the
// SOCKS proxy does not run.
func ProxyDown(cfg *config.Config) bool {
	names := []string{proxy.ServiceName}
	for _, t := range cfg.Tunnels {
		if needsProxy(cfg, t) {
			names = append(names, router.GetServiceName(t.Tag))
		}
	}
	// Without the unit, an install did not finish, which has its own note.
	if len(names) == 1 || !proxyInstalled() {
		return false
	}
	states := serviceStates(names)
	return !states[proxy.ServiceName].Active && !otherProxy(cfg) &&
		slices.ContainsFunc(names, func(name string) bool { return states[name].Active })
}

// proxyState describes what serves the socks backend, or returns "" for a
// stopped microsocks of an older dnstm.
func proxyState(cfg *config.Config) string {
	switch {
	case !isServiceActive(proxy.ServiceName) && otherProxy(cfg):
		return actions.SymbolRunning + " Another program (not dnstm-socks)"
	case proxyInstalled():
		s := serviceStates([]string{proxy.ServiceName})[proxy.ServiceName]
		return actions.StateSymbol(s) + " " + s.Word()
	case proxy.MicrosocksInstalled():
		return ""
	}
	return actions.SymbolError + " Not installed"
}

// proxyAddress returns where the built-in SOCKS proxy listens: at its backend's
// address. proxy.port is only for the install.
func proxyAddress(cfg *config.Config) string {
	if b := cfg.GetBackendByTag(config.BuiltinSocksTag); b != nil {
		return b.Address
	}
	return fmt.Sprintf("port %d", cfg.Proxy.Port)
}
