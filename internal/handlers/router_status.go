package handlers

import (
	"fmt"
	"slices"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
)

func init() {
	actions.SetRouterHandler(actions.ActionRouterStatus, HandleRouterStatus)
}

// HandleRouterStatus shows the router status.
func HandleRouterStatus(ctx *actions.Context) error {
	cfg, err := RequireConfig(ctx)
	if err != nil {
		return err
	}

	r, err := router.New(cfg)
	if err != nil {
		return fmt.Errorf("failed to create router: %w", err)
	}

	// Each state is read once, for either output below.
	states := router.TunnelStates(cfg)
	state := func(s service.State, installed bool) string {
		if !installed {
			return actions.SymbolError + " Not installed"
		}
		return actions.StateSymbol(s) + " " + s.Word()
	}
	tunnelStatus := make(map[string]string)
	var routerStatus string
	if cfg.IsSingleMode() {
		if t := r.GetTunnel(cfg.Route.Active); t != nil {
			tunnelStatus[t.Tag] = state(states[t.Tag], true)
		}
	} else {
		svc := r.GetDNSRouterService()
		routerStatus = state(service.States([]string{dnsrouter.ServiceName})[dnsrouter.ServiceName], svc.IsServiceInstalled())
		for _, t := range r.Tunnels() {
			tunnelStatus[t.Tag] = state(states[t.Tag], t.IsInstalled())
		}
	}

	proxyStatus := ""
	if slices.ContainsFunc(cfg.Tunnels, func(t config.TunnelConfig) bool { return needsProxy(cfg, t) }) {
		proxyStatus = proxyState(cfg)
	}

	// Build info config for TUI
	infoCfg := actions.InfoConfig{
		Title: "Router Status",
	}

	modeName := GetModeDisplayName(cfg.Route.Mode)

	if cfg.IsSingleMode() {
		// Single-tunnel mode status
		mainSection := actions.InfoSection{
			Rows: []actions.InfoRow{
				{Key: "Mode", Value: modeName},
			},
		}

		if cfg.Route.Active != "" {
			tunnel := r.GetTunnel(cfg.Route.Active)
			if tunnel != nil {
				status := tunnelStatus[tunnel.Tag]
				transportName := config.GetTransportTypeDisplayName(tunnel.Transport)
				mainSection.Rows = append(mainSection.Rows, actions.InfoRow{
					Key: "Active", Value: fmt.Sprintf("%s (%s) %s", cfg.Route.Active, transportName, status),
				})
				for _, line := range domainLines(cfg, tunnel.Config) {
					mainSection.Rows = append(mainSection.Rows, actions.InfoRow{Value: "  " + line})
				}
			}
		} else {
			mainSection.Rows = append(mainSection.Rows, actions.InfoRow{Key: "Active", Value: "(none)"})
		}
		if proxyStatus != "" {
			mainSection.Rows = append(mainSection.Rows, actions.InfoRow{Key: "SOCKS Proxy", Value: proxyStatus})
		}
		infoCfg.Sections = append(infoCfg.Sections, mainSection)

		// Show other tunnels
		if len(cfg.Tunnels) > 1 {
			otherSection := actions.InfoSection{
				Title: "Other Tunnels",
			}
			for _, t := range cfg.Tunnels {
				if t.Tag == cfg.Route.Active {
					continue
				}
				transportName := config.GetTransportTypeDisplayName(t.Transport)
				otherSection.Rows = append(otherSection.Rows, actions.InfoRow{
					Value: fmt.Sprintf("• %-16s %s", t.Tag, transportName),
				})
			}
			infoCfg.Sections = append(infoCfg.Sections, otherSection)
		}
	} else {
		// Multi-tunnel mode status

		mainSection := actions.InfoSection{
			Rows: []actions.InfoRow{
				{Key: "Mode", Value: modeName},
				{Key: "DNS Router", Value: fmt.Sprintf("%s (port 53)", routerStatus)},
			},
		}
		if proxyStatus != "" {
			mainSection.Rows = append(mainSection.Rows, actions.InfoRow{Key: "SOCKS Proxy", Value: proxyStatus})
		}
		infoCfg.Sections = append(infoCfg.Sections, mainSection)

		// Tunnels section
		tunnelSection := actions.InfoSection{
			Title: "Tunnels",
		}

		tunnels := r.Tunnels()
		if len(tunnels) == 0 {
			tunnelSection.Rows = []actions.InfoRow{{Value: "No tunnels configured"}}
		} else {
			for _, tunnel := range tunnels {
				tag := tunnel.Tag
				status := tunnelStatus[tunnel.Tag]

				transportName := config.GetTransportTypeDisplayName(tunnel.Transport)
				defaultMarker := ""
				if cfg.Route.Default == tag {
					defaultMarker = " (default)"
				}
				tunnelSection.Rows = append(tunnelSection.Rows, actions.InfoRow{
					Value: fmt.Sprintf("%-16s %-12s %s%s", tag, transportName, status, defaultMarker),
				})
				for _, line := range domainLines(cfg, tunnel.Config) {
					tunnelSection.Rows = append(tunnelSection.Rows, actions.InfoRow{Value: "  " + line})
				}
			}
		}
		infoCfg.Sections = append(infoCfg.Sections, tunnelSection)
	}

	// Display using TUI in interactive mode
	if ctx.IsInteractive {
		return ctx.Output.ShowInfo(infoCfg)
	}

	// CLI mode - print to console (original logic)
	ctx.Output.Println()

	var lines []string
	lines = append(lines, fmt.Sprintf("Mode: %s", modeName))

	if cfg.IsSingleMode() {
		lines = append(lines, "")
		if cfg.Route.Active != "" {
			tunnel := r.GetTunnel(cfg.Route.Active)
			if tunnel != nil {
				status := tunnelStatus[tunnel.Tag]
				transportName := config.GetTransportTypeDisplayName(tunnel.Transport)
				lines = append(lines, fmt.Sprintf("Active: %s (%s) %s", cfg.Route.Active, transportName, status))
				for _, line := range domainLines(cfg, tunnel.Config) {
					lines = append(lines, "  "+line)
				}
			}
		} else {
			lines = append(lines, "Active: (none)")
		}

		if proxyStatus != "" {
			lines = append(lines, "SOCKS Proxy: "+proxyStatus)
		}

		if len(cfg.Tunnels) > 1 {
			lines = append(lines, "")
			lines = append(lines, "Other tunnels:")
			for _, t := range cfg.Tunnels {
				if t.Tag == cfg.Route.Active {
					continue
				}
				transportName := config.GetTransportTypeDisplayName(t.Transport)
				lines = append(lines, fmt.Sprintf("  %-16s %s", t.Tag, transportName))
			}
		}
	} else {
		lines = append(lines, fmt.Sprintf("DNS Router: %s (port 53)", routerStatus))
		if proxyStatus != "" {
			lines = append(lines, "SOCKS Proxy: "+proxyStatus)
		}
		lines = append(lines, "")
		lines = append(lines, "Tunnels:")

		tunnels := r.Tunnels()
		if len(tunnels) == 0 {
			lines = append(lines, "  No tunnels configured")
		} else {
			for _, tunnel := range tunnels {
				tag := tunnel.Tag
				status := tunnelStatus[tunnel.Tag]

				transportName := config.GetTransportTypeDisplayName(tunnel.Transport)
				defaultMarker := ""
				if cfg.Route.Default == tag {
					defaultMarker = " (default)"
				}
				lines = append(lines, fmt.Sprintf("  %-16s %-24s %s%s", tag, transportName, status, defaultMarker))
				for _, line := range domainLines(cfg, tunnel.Config) {
					lines = append(lines, "    "+line)
				}
			}
		}
	}

	ctx.Output.Box("Router Status", lines)
	ctx.Output.Println()

	return nil
}

// domainLines say for each domain of a tunnel where its queries go.
func domainLines(cfg *config.Config, t *config.TunnelConfig) (lines []string) {
	for _, d := range t.AllDomains() {
		lines = append(lines, fmt.Sprintf("%s %s %s %s", actions.SymbolBranch, d, actions.SymbolArrow, TunnelListen(cfg, t.Tag, t.Port)))
	}
	return lines
}
