package handlers

import (
	"errors"
	"fmt"
	"slices"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
)

func init() {
	actions.SetRouterHandler(actions.ActionRouterStart, HandleRouterStart)
	actions.SetRouterHandler(actions.ActionRouterRestart, HandleRouterStart)
	actions.SetRouterHandler(actions.ActionRouterStop, HandleRouterStop)
}

// HandleRouterStart starts or restarts the router.
func HandleRouterStart(ctx *actions.Context) error {
	cfg, err := RequireConfig(ctx)
	if err != nil {
		return err
	}

	r, err := router.New(cfg)
	if err != nil {
		return fmt.Errorf("failed to create router: %w", err)
	}

	modeName := GetModeDisplayName(cfg.Route.Mode)
	isRunning := r.IsRunning()

	if isRunning {
		beginProgress(ctx, "Restart Router")
	} else {
		beginProgress(ctx, "Start Router")
	}
	if !ctx.IsInteractive {
		ctx.Output.Println()
	}

	if isRunning {
		ctx.Output.Info(fmt.Sprintf("Restarting in %s mode...", modeName))
	} else {
		ctx.Output.Info(fmt.Sprintf("Starting in %s mode...", modeName))
	}

	// Stopping and starting again must not be cut short: services are
	// disabled on stop, so an interruption in between would leave nothing
	// on port 53, also after a reboot.
	release := holdChange()
	names, proxyErr := startNeededProxy(ctx, cfg, servicesToRun(cfg))
	// Restart keeps going past individual failures, so whatever can run
	// does; then report everything that is not running.
	err = r.Restart()
	// It says why a service could not be created, so that one is not checked.
	names = slices.DeleteFunc(names, func(name string) bool {
		return name != proxy.ServiceName && service.UnitMissing(name)
	})
	err = errors.Join(proxyErr, err, checkTunnels(cfg, names))
	release()
	if err != nil {
		return failProgress(ctx, fmt.Errorf("failed to start: %w", err))
	}

	if isRunning {
		ctx.Output.Success("Restarted!")
	} else {
		ctx.Output.Success("Started!")
	}

	endProgress(ctx)
	if !ctx.IsInteractive {
		ctx.Output.Println()
	}

	return nil
}

// HandleRouterStop stops the router.
func HandleRouterStop(ctx *actions.Context) error {
	cfg, err := RequireConfig(ctx)
	if err != nil {
		return err
	}

	r, err := router.New(cfg)
	if err != nil {
		return fmt.Errorf("failed to create router: %w", err)
	}

	beginProgress(ctx, "Stop Router")
	if !ctx.IsInteractive {
		ctx.Output.Println()
	}

	ctx.Output.Info("Stopping...")
	defer holdChange()()

	if err := r.Stop(); err != nil {
		return failProgress(ctx, fmt.Errorf("failed to stop: %w", err))
	}

	ctx.Output.Success("Stopped!")

	endProgress(ctx)
	if !ctx.IsInteractive {
		ctx.Output.Println()
	}

	return nil
}
