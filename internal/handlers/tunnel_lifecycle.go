package handlers

import (
	"errors"
	"fmt"
	"strings"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
)

func init() {
	actions.SetTunnelHandler(actions.ActionTunnelStart, HandleTunnelStart)
	actions.SetTunnelHandler(actions.ActionTunnelStop, HandleTunnelStop)
	actions.SetTunnelHandler(actions.ActionTunnelRestart, HandleTunnelRestart)
}

// noteStoppedTunnels names the tunnels that should run in multi mode but do
// not, as after router stop: starting one tunnel does not start the others.
func noteStoppedTunnels(ctx *actions.Context, cfg *config.Config) {
	if !cfg.IsMultiMode() {
		return
	}
	var stopped []string
	for i := range cfg.Tunnels {
		if t := &cfg.Tunnels[i]; t.IsEnabled() && !router.NewTunnel(t).IsRunning() {
			stopped = append(stopped, t.Tag)
		}
	}
	if len(stopped) > 0 {
		ctx.Output.Info(fmt.Sprintf("Not running: %s. Start one with 'dnstm tunnel start -t <tag>', or all with 'dnstm router start', which also restarts the running ones", strings.Join(stopped, ", ")))
	}
}

// tunnelNames returns what titles and results call a tunnel.
func tunnelNames(reverse bool) (title, name string) {
	if reverse {
		return "Reverse Tunnel", "Reverse tunnel"
	}
	return "Tunnel", "Tunnel"
}

// HandleTunnelStart enables and starts a tunnel.
func HandleTunnelStart(ctx *actions.Context) error {
	cfg, err := RequireConfig(ctx)
	if err != nil {
		return err
	}

	tag, err := RequireTag(ctx, "tunnel")
	if err != nil {
		return err
	}

	tunnelCfg := cfg.GetTunnelByTag(tag)
	if tunnelCfg == nil {
		return actions.TunnelNotFoundError(tag)
	}

	// Single mode guard: must be the active tunnel
	if cfg.IsSingleMode() && cfg.Route.Active != tag {
		return fmt.Errorf("tunnel '%s' is not the active tunnel. Switch with 'dnstm router switch -t %s'", tag, tag)
	}

	tunnel := router.NewTunnel(tunnelCfg)
	isRunning := tunnel.IsRunning()

	title, name := tunnelNames(cfg.IsReverse(tunnelCfg))
	if isRunning {
		beginProgress(ctx, fmt.Sprintf("Restart %s: %s", title, tag))
	} else {
		beginProgress(ctx, fmt.Sprintf("Start %s: %s", title, tag))
	}

	// Stopping or restarting a tunnel can drop the SSH session it carries:
	// that must not stop dnstm halfway. The same goes for stop and restart.
	defer holdChange()()

	// Enable in config
	wasEnabled := tunnelCfg.Enabled
	enabled := true
	tunnelCfg.Enabled = &enabled
	if err := cfg.Save(); err != nil {
		return failProgress(ctx, fmt.Errorf("failed to save config: %w", err))
	}

	verb, done := "start", "started"
	if isRunning {
		verb, done = "restart", "restarted"
		ctx.Output.Info("Restarting tunnel...")
	} else {
		ctx.Output.Info("Starting tunnel...")
	}
	followAddress(ctx, cfg)
	if err := startTunnel(cfg, tunnel); err != nil {
		restoreEnabled(ctx, tunnelCfg, cfg, wasEnabled)
		return failProgress(ctx, fmt.Errorf("failed to %s tunnel: %w", verb, err))
	}
	// The tunnel runs now. A service that started but exits (a port in use,
	// a bad key) keeps being restarted by systemd, and a router that did not
	// start is retried by the next start; report it, and leave it to retry.
	if err := startRestAndCheck(ctx, cfg, tunnel, true); err != nil {
		return failProgress(ctx, fmt.Errorf("tunnel '%s' was %s, but not everything is running: %w", tag, done, err))
	}
	ctx.Output.Success(fmt.Sprintf("%s '%s' %s", name, tag, done))
	noteStoppedTunnels(ctx, cfg)

	endProgress(ctx)
	return nil
}

// HandleTunnelStop stops and disables a tunnel.
func HandleTunnelStop(ctx *actions.Context) error {
	cfg, err := RequireConfig(ctx)
	if err != nil {
		return err
	}

	tag, err := RequireTag(ctx, "tunnel")
	if err != nil {
		return err
	}

	tunnelCfg := cfg.GetTunnelByTag(tag)
	if tunnelCfg == nil {
		return actions.TunnelNotFoundError(tag)
	}

	tunnel := router.NewTunnel(tunnelCfg)
	title, name := tunnelNames(cfg.IsReverse(tunnelCfg))

	// Nothing to do only if the service is neither running (a crash-looping
	// one counts) nor set to start at boot (a failed one may still be), and in
	// multi mode the config would not bring it back at the next router start.
	if !tunnel.IsRunning() && !tunnel.IsUnitEnabled() && !(cfg.IsMultiMode() && tunnelCfg.IsEnabled()) &&
		!(cfg.IsReverse(tunnelCfg) && service.IsServiceRunning(reversesvc.ServiceName(tag))) {
		reportNoChange(ctx, fmt.Sprintf("%s '%s' is not running", name, tag))
		return nil
	}

	if err := cfg.Validate(); err != nil {
		return invalidConfigError(err)
	}

	beginProgress(ctx, fmt.Sprintf("Stop %s: %s", title, tag))
	ctx.Output.Info("Stopping tunnel...")
	defer holdChange()()

	// Disable in config first, so the config never claims a stopped tunnel
	// is enabled (the DNS router would keep routing to it).
	wasEnabled := tunnelCfg.Enabled
	enabled := false
	tunnelCfg.Enabled = &enabled
	if err := cfg.Save(); err != nil {
		return failProgress(ctx, fmt.Errorf("failed to save config: %w", err))
	}

	// Stop the tunnel (also disables systemd service)
	if err := tunnel.Stop(); err != nil {
		tunnelCfg.Enabled = wasEnabled
		if saveErr := cfg.Save(); saveErr != nil {
			ctx.Output.Warning("Failed to restore config: " + saveErr.Error())
		}
		return failProgress(ctx, fmt.Errorf("failed to stop tunnel: %w", err))
	}

	// Multi mode: restart DNS router to pick up config change
	if cfg.IsMultiMode() {
		if err := restartDNSRouterIfActive(); err != nil {
			ctx.Output.Warning("Failed to update DNS router: " + err.Error())
		}
	}

	ctx.Output.Success(fmt.Sprintf("%s '%s' stopped", name, tag))

	// Warn if stopping the active tunnel in single mode
	if cfg.IsSingleMode() && cfg.Route.Active == tag {
		ctx.Output.Warning("This is the active tunnel in single mode. No tunnel will be serving traffic.")
	}

	endProgress(ctx)
	return nil
}

// HandleTunnelRestart restarts a running tunnel.
func HandleTunnelRestart(ctx *actions.Context) error {
	cfg, err := RequireConfig(ctx)
	if err != nil {
		return err
	}

	tag, err := RequireTag(ctx, "tunnel")
	if err != nil {
		return err
	}

	tunnelCfg, err := GetTunnelByTag(ctx, tag)
	if err != nil {
		return err
	}

	tunnel := router.NewTunnel(tunnelCfg)

	// Guard: must be running (or crash-looping)
	if !tunnel.IsRunning() {
		return fmt.Errorf("tunnel '%s' is not running. Use start instead", tag)
	}

	title, name := tunnelNames(cfg.IsReverse(tunnelCfg))
	beginProgress(ctx, fmt.Sprintf("Restart %s: %s", title, tag))
	ctx.Output.Info("Restarting tunnel...")
	defer holdChange()()

	if tag == cfg.Route.Active {
		followAddress(ctx, cfg)
	}
	if err := startTunnel(cfg, tunnel); err != nil {
		return failProgress(ctx, fmt.Errorf("failed to restart tunnel: %w", err))
	}
	if err := startRestAndCheck(ctx, cfg, tunnel, false); err != nil {
		return failProgress(ctx, fmt.Errorf("tunnel '%s' was restarted, but not everything is running: %w", tag, err))
	}

	ctx.Output.Success(fmt.Sprintf("%s '%s' restarted", name, tag))
	noteStoppedTunnels(ctx, cfg)
	endProgress(ctx)
	return nil
}

// followAddress updates the active single-mode tunnel after the server's
// address changed. If it cannot, the start reports why the tunnel is down.
func followAddress(ctx *actions.Context, cfg *config.Config) {
	if err := router.FollowAddress(cfg); err != nil {
		ctx.Output.Warning(err.Error())
	}
}

// startTunnel starts (or restarts) the tunnel; Start and Restart also enable
// its unit. A tunnel that needs the SOCKS proxy does not start without it:
// checkTunnels says so, and stops systemd's retries.
func startTunnel(cfg *config.Config, tunnel *router.Tunnel) error {
	if err := router.RestoreUnit(cfg, tunnel.Tag); err != nil {
		return err
	}
	start := tunnel.Start
	if tunnel.IsRunning() {
		start = tunnel.Restart
	}
	err := start()
	if names := []string{tunnel.ServiceName}; err != nil && len(proxiedTunnels(cfg, names)) > 0 {
		down := checkTunnels(cfg, names)
		if down == nil { // a retry worked: the port became free
			return nil
		}
		return errors.Join(err, down)
	}
	// A reverse tunnel whose other service does not listen: systemd tries it
	// again, and checkTunnels reports it.
	if err != nil && cfg.IsReverse(tunnel.Config) && tunnel.IsRunning() {
		return nil
	}
	return err
}

// startDNSRouter is a seam for tests.
var startDNSRouter = router.StartDNSRouter

// startRestAndCheck follows a successful startTunnel: it starts what the
// tunnel's traffic needs besides. That is the SOCKS proxy, if it serves the
// tunnel's backend, and in multi mode the DNS router, which is down after
// 'dnstm install --mode multi'. Without new routes, a running router is not
// restarted, and one that is disabled stays off: an admin may run a DNS server
// of their own. Then it checks that all of them stay running.
func startRestAndCheck(ctx *actions.Context, cfg *config.Config, tunnel *router.Tunnel, newRoutes bool) error {
	check, proxyErr := startNeededProxy(ctx, cfg, []string{tunnel.ServiceName})
	var routerErr error
	if cfg.IsMultiMode() {
		active := isServiceActive(dnsrouter.ServiceName)
		if !newRoutes && !active && !isServiceEnabled(dnsrouter.ServiceName) {
			ctx.Output.Info("The DNS router is off, and stays off. To start it: 'dnstm router start'")
		} else if !newRoutes && active {
			check = append(check, dnsrouter.ServiceName)
		} else if err := startDNSRouter(); err != nil {
			routerErr = fmt.Errorf("failed to start the DNS router: %w", err)
		} else {
			check = append(check, dnsrouter.ServiceName)
		}
	}
	ctx.Output.Info("Checking that it stays running...")
	return errors.Join(proxyErr, routerErr, checkTunnels(cfg, check))
}

// restartDNSRouterIfActive restarts the DNS router service if it's running.
func restartDNSRouterIfActive() error {
	svc := dnsrouter.NewService()
	if !svc.IsActive() {
		return nil
	}
	return svc.Restart()
}

// restoreEnabled puts back the tunnel's previous Enabled value and saves.
func restoreEnabled(ctx *actions.Context, tunnelCfg *config.TunnelConfig, cfg *config.Config, prev *bool) {
	tunnelCfg.Enabled = prev
	if err := cfg.Save(); err != nil {
		ctx.Output.Warning("Failed to restore config: " + err.Error())
	}
}
