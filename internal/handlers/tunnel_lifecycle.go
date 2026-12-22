package handlers

import (
	"fmt"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/router"
)

func init() {
	actions.SetTunnelHandler(actions.ActionTunnelStart, HandleTunnelStart)
	actions.SetTunnelHandler(actions.ActionTunnelStop, HandleTunnelStop)
	actions.SetTunnelHandler(actions.ActionTunnelRestart, HandleTunnelRestart)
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
		return fmt.Errorf("tunnel '%s' is not the active tunnel. Switch with: dnstm router switch -t %s", tag, tag)
	}

	tunnel := router.NewTunnel(tunnelCfg)
	isRunning := tunnel.IsRunning()

	if isRunning {
		beginProgress(ctx, fmt.Sprintf("Restart Tunnel: %s", tag))
	} else {
		beginProgress(ctx, fmt.Sprintf("Start Tunnel: %s", tag))
	}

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
	check, err := startTunnel(ctx, cfg, tunnel)
	if err != nil {
		restoreEnabled(ctx, tunnelCfg, cfg, wasEnabled)
		return failProgress(ctx, fmt.Errorf("failed to %s tunnel: %w", verb, err))
	}
	// A service that started but exits (a port in use, a bad key) keeps
	// being restarted by systemd; report it, and leave it to retry.
	ctx.Output.Info("Checking that it stays running...")
	if err := checkRunning(check); err != nil {
		return failProgress(ctx, fmt.Errorf("failed to %s tunnel: %w", verb, err))
	}
	ctx.Output.Success(fmt.Sprintf("Tunnel '%s' %s", tag, done))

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

	// Nothing to do only if the service is neither running (a crash-looping
	// one counts) nor set to start at boot (a failed one may still be), and in
	// multi mode the config would not bring it back at the next router start.
	if !tunnel.IsRunning() && !tunnel.IsUnitEnabled() && !(cfg.IsMultiMode() && tunnelCfg.IsEnabled()) {
		reportNoChange(ctx, fmt.Sprintf("Tunnel '%s' is not running", tag))
		return nil
	}

	if err := cfg.Validate(); err != nil {
		return invalidConfigError(err)
	}

	beginProgress(ctx, fmt.Sprintf("Stop Tunnel: %s", tag))
	ctx.Output.Info("Stopping tunnel...")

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

	ctx.Output.Success(fmt.Sprintf("Tunnel '%s' stopped", tag))

	// Warn if stopping the active tunnel in single mode
	if cfg.IsSingleMode() && cfg.Route.Active == tag {
		ctx.Output.Warning("This is the active tunnel in single mode. No tunnel will be serving traffic.")
	}

	endProgress(ctx)
	return nil
}

// HandleTunnelRestart restarts a running tunnel.
func HandleTunnelRestart(ctx *actions.Context) error {
	if _, err := RequireConfig(ctx); err != nil {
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

	beginProgress(ctx, fmt.Sprintf("Restart Tunnel: %s", tag))
	ctx.Output.Info("Restarting tunnel...")

	if err := tunnel.Restart(); err != nil {
		return failProgress(ctx, fmt.Errorf("failed to restart tunnel: %w", err))
	}
	ctx.Output.Info("Checking that it stays running...")
	if err := checkRunning([]string{tunnel.ServiceName}); err != nil {
		return failProgress(ctx, fmt.Errorf("failed to restart tunnel: %w", err))
	}

	ctx.Output.Success(fmt.Sprintf("Tunnel '%s' restarted", tag))
	endProgress(ctx)
	return nil
}

// startTunnel starts (or restarts) the DNS router in multi mode, and starts
// (or restarts) the tunnel; Start and Restart also enable their units. It
// returns the services to check with checkRunning: the tunnel, and in multi
// mode the DNS router.
func startTunnel(ctx *actions.Context, cfg *config.Config, tunnel *router.Tunnel) ([]string, error) {
	check := []string{tunnel.ServiceName}
	if cfg.IsMultiMode() {
		// In multi mode a tunnel is reached only through the DNS router, so
		// start it if it is down, as after 'dnstm install --mode multi'.
		if err := startOrRestartDNSRouter(); err != nil {
			ctx.Output.Warning("Failed to start the DNS router: " + err.Error())
		} else {
			check = append(check, dnsrouter.ServiceName)
		}
	}

	var err error
	if tunnel.IsRunning() {
		err = tunnel.Restart()
	} else {
		err = tunnel.Start()
	}
	return check, err
}

// startOrRestartDNSRouter enables the DNS router and restarts it if it is
// running, or starts it if not, so it picks up the current routes.
func startOrRestartDNSRouter() error {
	svc := dnsrouter.NewService()
	if svc.IsActive() {
		return svc.Restart()
	}
	return svc.Start()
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
