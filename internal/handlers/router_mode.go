package handlers

import (
	"fmt"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/router"
)

func init() {
	actions.SetRouterHandler(actions.ActionRouterMode, HandleRouterMode)
}

// HandleRouterMode shows or sets the operating mode.
func HandleRouterMode(ctx *actions.Context) error {
	cfg, err := RequireConfig(ctx)
	if err != nil {
		return err
	}

	// Get mode from input (interactive) or positional arg (CLI)
	modeStr := ctx.GetString("mode")
	if modeStr == "" && ctx.HasArg(0) {
		modeStr = ctx.GetArg(0)
	}

	// No mode specified - show current mode (CLI only)
	if modeStr == "" {
		return showCurrentMode(ctx, cfg)
	}

	// Validate mode
	if modeStr != "single" && modeStr != "multi" {
		return actions.NewActionError(
			fmt.Sprintf("invalid mode '%s'", modeStr),
			"Use 'single' or 'multi'",
		)
	}

	return switchMode(ctx, cfg, modeStr)
}

func showCurrentMode(ctx *actions.Context, cfg *config.Config) error {
	ctx.Output.Println()

	modeName := GetModeDisplayName(cfg.Route.Mode)
	var lines []string
	lines = append(lines, fmt.Sprintf("Mode: %s", modeName))

	if cfg.IsSingleMode() {
		if cfg.Route.Active != "" {
			lines = append(lines, fmt.Sprintf("Active tunnel: %s", cfg.Route.Active))
			if tunnel := cfg.GetTunnelByTag(cfg.Route.Active); tunnel != nil {
				lines = append(lines, fmt.Sprintf("Domain: %s", tunnel.Domain))
			}
		} else {
			lines = append(lines, "Active tunnel: (none)")
		}
		lines = append(lines, "")
		lines = append(lines, "Use 'dnstm router switch -t <tag>' to change the active tunnel")
	} else {
		lines = append(lines, fmt.Sprintf("Tunnels: %d", len(cfg.Tunnels)))
		if cfg.Route.Default != "" {
			lines = append(lines, fmt.Sprintf("Default route: %s", cfg.Route.Default))
		}
	}

	ctx.Output.Box("Operating Mode", lines)
	ctx.Output.Println()

	return nil
}

func switchMode(ctx *actions.Context, cfg *config.Config, newMode string) error {
	newModeName := GetModeDisplayName(newMode)

	if cfg.Route.Mode == newMode {
		reportNoChange(ctx, fmt.Sprintf("Already in %s mode", newModeName))
		return nil
	}
	// Showing the mode needs no binaries; switching rebuilds every unit.
	if err := CheckRequirements(ctx, true, false); err != nil {
		return err
	}

	oldModeName := GetModeDisplayName(cfg.Route.Mode)

	beginProgress(ctx, fmt.Sprintf("Switch to %s", newModeName))
	if !ctx.IsInteractive {
		ctx.Output.Println()
	}

	ctx.Output.Info(fmt.Sprintf("Switching from %s to %s...", oldModeName, newModeName))

	if err := switchModeServices(ctx, cfg, newMode); err != nil {
		return failProgress(ctx, err)
	}
	showSwitched(ctx, cfg, newMode)
	return nil
}

// showSwitched says what the new mode means, and ends the progress view.
func showSwitched(ctx *actions.Context, cfg *config.Config, newMode string) {
	ctx.Output.Success(fmt.Sprintf("Switched to %s!", GetModeDisplayName(newMode)))
	if !ctx.IsInteractive { // the menu's question has said it
		warnSharedDomains(ctx, cfg)
	}

	// Show next steps
	if ctx.IsInteractive {
		ctx.Output.Println()
		if active := cfg.Route.Active; newMode == "single" && len(cfg.Tunnels) > 1 {
			ctx.Output.Info(fmt.Sprintf("'%s' is the active tunnel. To run another one, choose Switch Active.", active))
		}
		ctx.Output.EndProgress()
	} else {
		ctx.Output.Println()
		if newMode == "single" {
			ctx.Output.Info("Next steps:")
			ctx.Output.Println("  dnstm router switch -t <tag>  - Select the active tunnel")
		} else {
			ctx.Output.Println("  dnstm router status  - View status")
		}
		ctx.Output.Println()
	}
}

// switchModeServices switches cfg to newMode as one transaction: services
// are restored if anything fails or does not stay running.
func switchModeServices(ctx *actions.Context, cfg *config.Config, newMode string) error {
	r, err := router.New(cfg)
	if err != nil {
		return fmt.Errorf("failed to create router: %w", err)
	}
	return changeRoute(ctx, cfg, "failed to switch mode", "switched to "+GetModeDisplayName(newMode),
		func() error { return r.SwitchMode(newMode) },
		func() []string { return servicesToRun(cfg) },
	)
}
