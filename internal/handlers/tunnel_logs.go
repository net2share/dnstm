package handlers

import (
	"fmt"
	"strings"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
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

	return showServiceLogs(ctx, tag, router.GetServiceName(tunnelCfg.Tag))
}

// serviceLogs is a seam for tests.
var serviceLogs = service.GetServiceLogs

// showServiceLogs shows the last lines of the log of a service, or of several
// in one.
func showServiceLogs(ctx *actions.Context, title string, services ...string) error {
	lines := ctx.GetInt("lines")
	if lines == 0 {
		lines = 50 // default
	}
	hostname := !ctx.IsInteractive // on a phone, it would fill much of each line
	logs, err := serviceLogs(lines, hostname, services...)
	if err != nil {
		return fmt.Errorf("failed to get logs: %w", err)
	}
	showLogs(ctx, "Logs: "+title, logs)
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
