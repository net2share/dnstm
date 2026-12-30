package handlers

import (
	"fmt"
	"os"
	"slices"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/router"
)

func init() {
	actions.SetTunnelHandler(actions.ActionTunnelRemove, HandleTunnelRemove)
}

// HandleTunnelRemove removes a tunnel.
func HandleTunnelRemove(ctx *actions.Context) error {
	cfg, err := RequireConfig(ctx)
	if err != nil {
		return err
	}

	tag, err := RequireTag(ctx, "tunnel")
	if err != nil {
		return err
	}

	if err := actions.CheckTunnelExists(cfg, tag); err != nil {
		return err
	}
	tunnelCfg := cfg.GetTunnelByTag(tag)

	// Track if removing the active tunnel in single mode (for warning after removal)
	wasActiveSingleMode := cfg.IsSingleMode() && cfg.Route.Active == tag
	remainingTunnels := len(cfg.Tunnels) - 1

	// Check the config without this tunnel before changing anything, so a
	// remove never stops halfway.
	updated := withoutTunnel(cfg, tag)
	if err := updated.Validate(); err != nil {
		return invalidConfigError(err)
	}

	// Confirmation is handled by the adapter (CLI or menu)
	// The handler assumes confirmation has already been obtained

	title, name := tunnelNames(cfg.IsReverse(tunnelCfg))
	beginProgress(ctx, fmt.Sprintf("Remove %s: %s", title, tag))
	if !ctx.IsInteractive {
		ctx.Output.Println()
	}

	ctx.Output.Info("Removing tunnel...")

	totalSteps := 3
	currentStep := 0

	// Removing the unit and the key directory and saving the config belong
	// together: a dropped session or Ctrl-C must not stop them halfway.
	defer holdChange()()

	// Step 1: Update config. First, so a failed save leaves the tunnel as it
	// was rather than in the config without its unit and keys.
	currentStep++
	ctx.Output.Step(currentStep, totalSteps, "Updating router configuration...")

	if err := updated.Save(); err != nil {
		return failProgress(ctx, fmt.Errorf("failed to save config: %w", err))
	}
	ctx.Output.Status("Configuration updated")

	// Step 2: Stop and remove service
	currentStep++
	ctx.Output.Step(currentStep, totalSteps, "Removing service...")
	tunnel := router.NewTunnel(tunnelCfg)
	if err := tunnel.RemoveService(); err != nil {
		ctx.Output.Warning("Service removal warning: " + err.Error())
	} else {
		ctx.Output.Status("Service removed")
	}
	if cfg.IsReverse(tunnelCfg) {
		if err := reversesvc.Remove(tag); err != nil {
			ctx.Output.Warning(strayLeft(tag, err).Error())
		}
	}

	// Step 3: Remove config directory, unless another tunnel's configured
	// key is in it
	currentStep++
	ctx.Output.Step(currentStep, totalSteps, "Removing configuration...")
	if _, err := os.Lstat(tunnel.GetConfigDir()); err == nil && keysInDir(updated, tunnel.GetConfigDir()) {
		ctx.Output.Status("Kept " + tunnel.GetConfigDir() + ": another tunnel uses a key in it")
	} else if err := tunnel.RemoveConfigDir(); err != nil {
		ctx.Output.Warning("Config removal warning: " + err.Error())
	} else {
		ctx.Output.Status("Configuration removed")
	}

	// Multi mode: restart the DNS router so it drops the removed route.
	if updated.IsMultiMode() {
		if err := restartDNSRouterIfActive(); err != nil {
			ctx.Output.Warning("Failed to update DNS router: " + err.Error())
		}
	}

	ctx.Output.Success(fmt.Sprintf("%s '%s' removed!", name, tag))

	// Warn after removal if it was the active tunnel in single mode
	if wasActiveSingleMode {
		ctx.Output.Warning("This was the active tunnel in single mode. No tunnel will be serving traffic.")
		if remainingTunnels > 0 {
			ctx.Output.Info("Use 'dnstm router switch -t <tag>' to activate another tunnel.")
		}
	}

	endProgress(ctx)
	if !ctx.IsInteractive {
		ctx.Output.Println()
	}

	return nil
}

// withoutTunnel returns a copy of cfg with the tunnel removed, with it the
// backend of a reverse tunnel, and the routes that pointed at it updated. cfg
// is not modified.
func withoutTunnel(cfg *config.Config, tag string) *config.Config {
	updated := *cfg
	if t := cfg.GetTunnelByTag(tag); t != nil && cfg.IsReverse(t) {
		updated.Backends = slices.DeleteFunc(slices.Clone(cfg.Backends), func(b config.BackendConfig) bool {
			return b.Tag == t.Backend
		})
	}
	updated.Tunnels = slices.DeleteFunc(slices.Clone(cfg.Tunnels), func(t config.TunnelConfig) bool {
		return t.Tag == tag
	})
	// Multi mode: route unmatched queries to another tunnel.
	if updated.Route.Default == tag {
		updated.Route.Default = ""
		if len(updated.Tunnels) > 0 {
			updated.Route.Default = updated.Tunnels[0].Tag
		}
	}
	// Single mode: no tunnel is active until 'router switch'.
	if updated.Route.Active == tag {
		updated.Route.Active = ""
	}
	return &updated
}
