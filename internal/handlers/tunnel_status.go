package handlers

import (
	"fmt"
	"slices"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/certs"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/keys"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/ui"
)

func init() {
	actions.SetTunnelHandler(actions.ActionTunnelStatus, HandleTunnelStatus)
}

// HandleTunnelStatus shows status for a specific tunnel.
func HandleTunnelStatus(ctx *actions.Context) error {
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
	cfg, _ := LoadConfig(ctx)
	status := tunnel.StatusString()
	if cfg != nil && cfg.IsReverse(tunnelCfg) { // which has a second service
		status = router.TunnelStates(cfg)[tag].Word()
	}

	// Build info config
	infoCfg := actions.InfoConfig{
		Title: fmt.Sprintf("Tunnel: %s", tag),
	}

	// Main info section
	mainSection := actions.InfoSection{
		Rows: []actions.InfoRow{
			{Key: "Transport", Value: config.GetTransportTypeDisplayName(tunnelCfg.Transport)},
			{Key: "Backend", Value: tunnelCfg.Backend},
			{Key: "Domain", Value: tunnelCfg.Domain},
			{Key: "Port", Value: tunnelPortRow(cfg, tunnelCfg)},
			{Key: "Service", Value: tunnel.ServiceName},
			{Key: "Status", Value: status},
		},
	}
	if tunnelCfg.Transport == config.TransportDNSTT && tunnelCfg.DNSTT != nil {
		mainSection.Rows = append(mainSection.Rows, actions.InfoRow{
			Key: "MTU", Value: fmt.Sprintf("%d", tunnelCfg.DNSTT.MTU),
		})
	}
	if tunnelCfg.Transport == config.TransportVayDNS && tunnelCfg.VayDNS != nil {
		v := tunnelCfg.VayDNS
		mainSection.Rows = append(mainSection.Rows,
			actions.InfoRow{Key: "MTU", Value: fmt.Sprintf("%d", v.MTU)},
			actions.InfoRow{Key: "Idle Timeout", Value: v.ResolvedVayDNSIdleTimeout()},
			actions.InfoRow{Key: "Keepalive", Value: v.ResolvedVayDNSKeepAlive()},
		)
		if v.DnsttCompat {
			mainSection.Rows = append(mainSection.Rows, actions.InfoRow{Key: "Compat", Value: "dnstt"})
		} else {
			mainSection.Rows = append(mainSection.Rows, actions.InfoRow{Key: "Client ID", Value: v.ClientIDSizeText()})
		}
		rt := v.RecordType
		if rt == "" {
			rt = "txt"
		}
		mainSection.Rows = append(mainSection.Rows, actions.InfoRow{Key: "Record Type", Value: rt})
	}
	sharedNote := sharedDomainNote(cfg, tag)
	if sharedNote != "" {
		mainSection.Rows = append(mainSection.Rows, actions.InfoRow{Key: "Note", Value: sharedNote})
	}
	var longNote string
	if cfg == nil || !cfg.IsReverse(tunnelCfg) { // whose client is not in the restricted network
		longNote = actions.LongDomainNote(tunnelCfg)
	}
	if longNote != "" {
		mainSection.Rows = append(mainSection.Rows, actions.InfoRow{Key: "Note", Value: longNote})
	}
	infoCfg.Sections = append(infoCfg.Sections, mainSection)

	// Show certificate/key info based on transport type
	if tunnelCfg.Transport == config.TransportSlipstream {
		fingerprint, err := certs.ReadCertificateFingerprint(tunnelCfg.CertPath())
		if err == nil {
			certSection := actions.InfoSection{
				Title: "Certificate Fingerprint",
				Rows: []actions.InfoRow{
					{Value: certs.FormatFingerprint(fingerprint)},
				},
			}
			infoCfg.Sections = append(infoCfg.Sections, certSection)
		}
	} else if tunnelCfg.Transport == config.TransportDNSTT || tunnelCfg.Transport == config.TransportVayDNS {
		pubKey, err := keys.PublicKeyForFile(tunnelCfg.PrivateKeyPath())
		if err == nil {
			keySection := actions.InfoSection{
				Title: "Public Key",
				Rows: []actions.InfoRow{
					{Value: pubKey},
				},
			}
			infoCfg.Sections = append(infoCfg.Sections, keySection)
		}
	}

	// Show backend info
	if cfg != nil {
		backend := cfg.GetBackendByTag(tunnelCfg.Backend)
		if backend != nil {
			backendSection := actions.InfoSection{
				Title: "Backend Info",
				Rows: []actions.InfoRow{
					{Key: "Type", Value: config.GetBackendTypeDisplayName(backend.Type)},
				},
			}
			if backend.Address != "" {
				backendSection.Rows = append(backendSection.Rows, actions.InfoRow{
					Key: "Address", Value: backend.Address,
				})
			}
			if backend.Type == config.BackendReverse {
				backendSection.Rows = append(backendSection.Rows,
					actions.InfoRow{Key: "Proxy", Value: backend.Reverse.Proxy},
					actions.InfoRow{Key: "Service", Value: reversesvc.ServiceName(tag)},
				)
			}
			if backend.Type == config.BackendSOCKS {
				if backend.HasSocksAuth() {
					backendSection.Rows = append(backendSection.Rows,
						actions.InfoRow{Key: "Auth", Value: "Enabled"},
						actions.InfoRow{Key: "User", Value: backend.Socks.User},
						actions.InfoRow{Key: "Password", Value: ui.MenuText(hiddenPassword(backend.Tag))},
					)
				} else {
					backendSection.Rows = append(backendSection.Rows,
						actions.InfoRow{Key: "Auth", Value: "Disabled"},
					)
				}
			}
			infoCfg.Sections = append(infoCfg.Sections, backendSection)
		}
	}

	// Display using TUI in interactive mode
	if ctx.IsInteractive {
		return ctx.Output.ShowInfo(infoCfg)
	}

	// CLI mode - print to console
	ctx.Output.Println()
	ctx.Output.Println(tunnel.GetFormattedInfo(tunnelPortRow(cfg, tunnelCfg), status))

	if tunnelCfg.Transport == config.TransportSlipstream {
		fingerprint, err := certs.ReadCertificateFingerprint(tunnelCfg.CertPath())
		if err == nil {
			ctx.Output.Println("Certificate Fingerprint:")
			ctx.Output.Println(certs.FormatFingerprint(fingerprint))
			ctx.Output.Println()
		}
	} else if tunnelCfg.Transport == config.TransportDNSTT || tunnelCfg.Transport == config.TransportVayDNS {
		pubKey, err := keys.PublicKeyForFile(tunnelCfg.PrivateKeyPath())
		if err == nil {
			ctx.Output.Println("Public Key:")
			ctx.Output.Println(pubKey)
			ctx.Output.Println()
		}
	}

	if cfg != nil {
		backend := cfg.GetBackendByTag(tunnelCfg.Backend)
		if backend != nil {
			ctx.Output.Println("Backend Info:")
			ctx.Output.Printf("  Type:    %s\n", config.GetBackendTypeDisplayName(backend.Type))
			if backend.Address != "" {
				ctx.Output.Printf("  Address: %s\n", backend.Address)
			}
			if backend.Type == config.BackendReverse {
				ctx.Output.Printf("  Proxy:   %s\n", backend.Reverse.Proxy)
				ctx.Output.Printf("  Service: %s\n", reversesvc.ServiceName(tag))
			}
			if backend.Type == config.BackendSOCKS {
				if backend.HasSocksAuth() {
					ctx.Output.Printf("  Auth:     Enabled\n")
					ctx.Output.Printf("  User:     %s\n", backend.Socks.User)
					ctx.Output.Printf("  Password: %s\n", hiddenPassword(backend.Tag))
				} else {
					ctx.Output.Printf("  Auth:     Disabled\n")
				}
			}
			ctx.Output.Println()
		}
	}
	if sharedNote != "" {
		ctx.Output.Warning(sharedNote)
		ctx.Output.Println()
	}
	if longNote != "" {
		ctx.Output.Info(longNote)
		ctx.Output.Println()
	}

	return nil
}

// sharedDomainNote says with which tunnels tag shares a registered domain, or "".
func sharedDomainNote(cfg *config.Config, tag string) string {
	if cfg == nil {
		return ""
	}
	for _, s := range cfg.SharedDomains() {
		if slices.ContainsFunc(s.Tunnels, func(t config.TunnelConfig) bool { return t.Tag == tag }) {
			return actions.SharedDomainNote(s)
		}
	}
	return ""
}

// hiddenPassword stands in for a backend's password in tunnel status, whose
// output is shared more readily; backend status and tunnel share show it.
func hiddenPassword(backendTag string) string {
	return fmt.Sprintf("hidden ('dnstm backend status -t %s')", backendTag)
}
