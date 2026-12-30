package handlers

import (
	"fmt"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/router"
)

func init() {
	actions.SetRouterHandler(actions.ActionRouterLogs, HandleRouterLogs)
}

// HandleRouterLogs shows logs from the DNS router. It does not run in single
// mode, where the active tunnel has its place.
func HandleRouterLogs(ctx *actions.Context) error {
	if ctx.Config == nil { // one that cannot be read, so the mode is unknown
		if _, err := loadConfig(); err != nil {
			ctx.Output.Warning(fmt.Sprintf("%v\nThis is the log of the DNS router, which does not run in single mode. For the log of a tunnel: journalctl -u %s<tag>", err, router.ServicePrefix))
		}
	}
	if ctx.Config != nil && ctx.Config.IsSingleMode() {
		active := ctx.Config.Route.Active
		if active == "" {
			return actions.NewActionError("no tunnel is active", "Use 'dnstm tunnel logs -t <tag>' to see the log of one tunnel")
		}
		return showServiceLogs(ctx, active, router.GetServiceName(active))
	}
	return showServiceLogs(ctx, "DNS router", dnsrouter.ServiceName)
}
