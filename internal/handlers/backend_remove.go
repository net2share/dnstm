package handlers

import (
	"fmt"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
)

func init() {
	actions.SetBackendHandler(actions.ActionBackendRemove, HandleBackendRemove)
}

// HandleBackendRemove removes a backend.
func HandleBackendRemove(ctx *actions.Context) error {
	cfg, err := RequireConfig(ctx)
	if err != nil {
		return err
	}

	tag, err := RequireTag(ctx, "backend")
	if err != nil {
		return err
	}

	if err := actions.CheckBackendRemovable(cfg, tag); err != nil {
		return err
	}

	// Find and remove the backend
	var newBackends []config.BackendConfig
	for _, b := range cfg.Backends {
		if b.Tag != tag {
			newBackends = append(newBackends, b)
		}
	}
	cfg.Backends = newBackends

	beginProgress(ctx, fmt.Sprintf("Remove Backend: %s", tag))
	if !ctx.IsInteractive {
		ctx.Output.Println()
	}

	// Save config
	if err := cfg.Save(); err != nil {
		return failProgress(ctx, fmt.Errorf("failed to save config: %w", err))
	}

	ctx.Output.Success(fmt.Sprintf("Backend '%s' removed", tag))

	endProgress(ctx)
	if !ctx.IsInteractive {
		ctx.Output.Println()
	}

	return nil
}
