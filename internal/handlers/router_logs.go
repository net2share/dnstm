package handlers

import (
	"fmt"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/dnsrouter"
)

func init() {
	actions.SetRouterHandler(actions.ActionRouterLogs, HandleRouterLogs)
}

// HandleRouterLogs shows logs from the DNS router.
func HandleRouterLogs(ctx *actions.Context) error {
	lines := ctx.GetInt("lines")
	if lines == 0 {
		lines = 50 // default
	}

	svc := dnsrouter.NewService()
	logs, err := svc.GetLogs(lines)
	if err != nil {
		return fmt.Errorf("failed to get logs: %w", err)
	}

	showLogs(ctx, "Logs: DNS router", logs)
	return nil
}
