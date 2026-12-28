package handlers

import (
	"fmt"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
)

func init() {
	actions.SetBackendHandler(actions.ActionBackendStatus, HandleBackendStatus)
}

// HandleBackendStatus shows backend status and configuration.
func HandleBackendStatus(ctx *actions.Context) error {
	cfg, err := RequireConfig(ctx)
	if err != nil {
		return err
	}

	tag, err := RequireTag(ctx, "backend")
	if err != nil {
		return err
	}

	// Get backend
	backend := cfg.GetBackendByTag(tag)
	if backend == nil {
		return actions.BackendNotFoundError(tag)
	}

	// Get tunnels using this backend
	tunnelsUsing := cfg.GetTunnelsUsingBackend(tag)

	// Build info config
	infoCfg := actions.InfoConfig{
		Title: fmt.Sprintf("Backend: %s", tag),
	}

	// Main info section
	mainSection := actions.InfoSection{
		Rows: []actions.InfoRow{
			{Key: "Type", Value: config.GetBackendTypeDisplayName(backend.Type)},
			{Key: "Address", Value: getBackendAddress(backend)},
			{Key: "Category", Value: getBackendCategory(backend)},
			{Key: "Removable", Value: fmt.Sprintf("%v", !backend.IsBuiltIn())},
		},
	}
	proxyStatus := ""
	if backend.IsBuiltinSocks() {
		proxyStatus = proxyState(cfg)
	}
	if proxyStatus != "" {
		mainSection.Rows = append(mainSection.Rows, actions.InfoRow{Key: "Service", Value: proxyStatus})
	}
	infoCfg.Sections = append(infoCfg.Sections, mainSection)

	// Show SOCKS5 auth config if applicable
	if backend.Type == config.BackendSOCKS {
		authSection := actions.InfoSection{
			Title: "Authentication",
		}
		if backend.HasSocksAuth() {
			authSection.Rows = []actions.InfoRow{
				{Key: "Status", Value: "Enabled"},
				{Key: "User", Value: backend.Socks.User},
				{Key: "Password", Value: backend.Socks.Password},
			}
		} else {
			authSection.Rows = []actions.InfoRow{
				{Key: "Status", Value: "Disabled"},
			}
		}
		infoCfg.Sections = append(infoCfg.Sections, authSection)
	}

	// Show shadowsocks config if applicable
	if backend.Shadowsocks != nil {
		ssSection := actions.InfoSection{
			Title: "Shadowsocks Configuration",
			Rows: []actions.InfoRow{
				{Key: "Method", Value: backend.Shadowsocks.Method},
				{Key: "Password", Value: backend.Shadowsocks.Password},
				{Key: "Private destinations", Value: privateDestinations(backend.Shadowsocks)},
			},
		}
		infoCfg.Sections = append(infoCfg.Sections, ssSection)
	}

	status := make(map[string]string)
	for _, t := range tunnelsUsing {
		status[t.Tag] = "stopped"
		if router.NewTunnel(t).IsActive() {
			status[t.Tag] = "running"
		}
	}

	// Show tunnels using this backend
	tunnelSection := actions.InfoSection{
		Title: fmt.Sprintf("Tunnels Using This Backend (%d)", len(tunnelsUsing)),
	}
	if len(tunnelsUsing) == 0 {
		tunnelSection.Rows = []actions.InfoRow{{Value: "None"}}
	} else {
		for _, t := range tunnelsUsing {
			tunnelSection.Rows = append(tunnelSection.Rows, actions.InfoRow{
				Value: fmt.Sprintf("• %s (%s, %s)", t.Tag, t.Domain, status[t.Tag]),
			})
		}
	}
	infoCfg.Sections = append(infoCfg.Sections, tunnelSection)

	// Display using TUI in interactive mode
	if ctx.IsInteractive {
		return ctx.Output.ShowInfo(infoCfg)
	}

	// CLI mode - print to console
	ctx.Output.Println()
	lines := []string{
		ctx.Output.KV("Type", config.GetBackendTypeDisplayName(backend.Type)),
		ctx.Output.KV("Address", getBackendAddress(backend)),
		ctx.Output.KV("Category", getBackendCategory(backend)),
		ctx.Output.KV("Removable", fmt.Sprintf("%v", !backend.IsBuiltIn())),
	}
	if proxyStatus != "" {
		lines = append(lines, ctx.Output.KV("Service", proxyStatus))
	}
	ctx.Output.Box(fmt.Sprintf("Backend: %s", tag), lines)

	if backend.Type == config.BackendSOCKS {
		ctx.Output.Println()
		ctx.Output.Println("Authentication:")
		if backend.HasSocksAuth() {
			ctx.Output.Printf("  Status:   Enabled\n")
			ctx.Output.Printf("  User:     %s\n", backend.Socks.User)
			ctx.Output.Printf("  Password: %s\n", backend.Socks.Password)
		} else {
			ctx.Output.Printf("  Status:   Disabled\n")
		}
	}

	if backend.Shadowsocks != nil {
		ctx.Output.Println()
		ctx.Output.Println("Shadowsocks Configuration:")
		ctx.Output.Printf("  Method:   %s\n", backend.Shadowsocks.Method)
		ctx.Output.Printf("  Password: %s\n", backend.Shadowsocks.Password)
		ctx.Output.Printf("  Private destinations: %s\n", privateDestinations(backend.Shadowsocks))
	}

	ctx.Output.Println()
	if len(tunnelsUsing) == 0 {
		ctx.Output.Println("No tunnels using this backend")
	} else {
		ctx.Output.Printf("Tunnels using this backend (%d):\n", len(tunnelsUsing))
		for _, t := range tunnelsUsing {
			ctx.Output.Printf("  - %s (%s, %s)\n", t.Tag, t.Domain, status[t.Tag])
		}
	}
	ctx.Output.Println()

	return nil
}

func getBackendAddress(b *config.BackendConfig) string {
	if b.Type == config.BackendShadowsocks {
		return "[SIP003 plugin mode]"
	}
	return b.Address
}

func getBackendCategory(b *config.BackendConfig) string {
	info := config.GetBackendTypeInfo(b.Type)
	if info == nil {
		return "unknown"
	}
	switch info.Category {
	case config.CategoryBuiltIn:
		if !b.IsManaged() { // a SOCKS proxy of the user's own
			return "External"
		}
		return "Built-in (managed)"
	case config.CategorySystem:
		return "System (external)"
	case config.CategoryCustom:
		return "Custom (external)"
	default:
		return string(info.Category)
	}
}

// privateDestinations says whether clients reach the server itself and its
// private networks.
func privateDestinations(s *config.ShadowsocksConfig) string {
	switch {
	case !s.BlockPrivate:
		return "allowed"
	case !service.IsServiceActive(proxy.ServiceName):
		return "refused, but the SOCKS proxy that does it (" + proxy.ServiceName + ") is not running"
	}
	return "refused"
}
