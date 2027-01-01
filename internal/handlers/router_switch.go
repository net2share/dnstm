package handlers

import (
	"fmt"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
)

func init() {
	actions.SetRouterHandler(actions.ActionRouterSwitch, HandleRouterSwitch)
}

// HandleRouterSwitch switches the active tunnel in single mode.
func HandleRouterSwitch(ctx *actions.Context) error {
	cfg, err := RequireConfig(ctx)
	if err != nil {
		return err
	}

	// Check mode
	if !cfg.IsSingleMode() {
		return actions.SingleModeOnlyError()
	}

	// Check if there are tunnels to switch to
	if len(cfg.Tunnels) == 0 {
		return actions.NoTunnelsError()
	}

	tunnelTag := ctx.GetString("tag")

	// Without a tag, the only tunnel is the one to make active.
	if tunnelTag == "" && len(cfg.Tunnels) == 1 {
		tunnelTag = cfg.Tunnels[0].Tag
	}

	// If no tunnel tag provided, the adapter should have shown a picker
	if tunnelTag == "" {
		return actions.NewActionError("tunnel tag required", "Usage: dnstm router switch -t <tag>")
	}

	// Verify tunnel exists
	tunnel := cfg.GetTunnelByTag(tunnelTag)
	if tunnel == nil {
		return actions.TunnelNotFoundError(tunnelTag)
	}

	// Already active and running: nothing to do. If it is not running,
	// switching to it again restarts it.
	if name := router.GetServiceName(tunnelTag); cfg.Route.Active == tunnelTag && service.IsServiceActive(name) && !service.UnitMissing(name) {
		reportNoChange(ctx, fmt.Sprintf("'%s' is already the active tunnel", tunnelTag))
		return nil
	}

	// Create router and switch
	r, err := router.New(cfg)
	if err != nil {
		return fmt.Errorf("failed to create router: %w", err)
	}

	beginProgress(ctx, "Switch Active Tunnel")
	if !ctx.IsInteractive {
		ctx.Output.Println()
	}

	ctx.Output.Info(fmt.Sprintf("Switching to '%s'...", tunnelTag))

	err = changeRoute(ctx, cfg, "failed to switch tunnel", fmt.Sprintf("switched to '%s'", tunnelTag),
		func() error { return r.SwitchActiveTunnel(tunnelTag) },
		func() []string { return withReverse(cfg, withProxy(cfg, []string{router.GetServiceName(tunnelTag)})) },
	)
	if err != nil {
		return failProgress(ctx, err)
	}

	// Show success
	transportName := config.GetTransportTypeDisplayName(tunnel.Transport)

	ctx.Output.Success(fmt.Sprintf("Switched to '%s'", tunnelTag))
	ctx.Output.Println()
	ctx.Output.Status(fmt.Sprintf("Transport: %s", transportName))
	ctx.Output.Status(fmt.Sprintf("Backend: %s", tunnel.Backend))
	ctx.Output.Status(fmt.Sprintf("Domain: %s", tunnel.Domain))
	ctx.Output.Status("Port: " + tunnelPortRow(cfg, tunnel))

	endProgress(ctx)
	if !ctx.IsInteractive {
		ctx.Output.Println()
	}

	return nil
}
