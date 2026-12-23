package handlers

import (
	"fmt"
	"strings"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/router"
)

func init() {
	actions.SetTunnelHandler(actions.ActionTunnelLogs, HandleTunnelLogs)
}

// HandleTunnelLogs shows logs for a specific tunnel.
func HandleTunnelLogs(ctx *actions.Context) error {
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

	lines := ctx.GetInt("lines")
	if lines == 0 {
		lines = 50 // default
	}

	logs, err := tunnel.GetLogs(lines)
	if err != nil {
		return fmt.Errorf("failed to get logs: %w", err)
	}

	showLogs(ctx, "Logs: "+tag, logs)
	return nil
}

// showLogs prints logs, or in the menu shows them in a view that scrolls and
// starts at the newest line.
func showLogs(ctx *actions.Context, title, logs string) {
	if !ctx.IsInteractive {
		ctx.Output.Println(logs)
		return
	}
	ctx.Output.BeginProgress(title)
	ctx.Output.Println(strings.TrimRight(logs, "\n"))
	ctx.Output.EndProgress()
}
