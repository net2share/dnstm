package handlers

import (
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
	if ctx.Config != nil && ctx.Config.IsSingleMode() {
		active := ctx.Config.Route.Active
		if active == "" {
			return actions.NewActionError("no tunnel is active", "Use 'dnstm tunnel logs -t <tag>' to see the log of one tunnel")
		}
		return showServiceLogs(ctx, active, router.GetServiceName(active))
	}
	return showServiceLogs(ctx, "DNS router", dnsrouter.ServiceName)
}
