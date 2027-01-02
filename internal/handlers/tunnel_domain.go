package handlers

import (
	"errors"
	"fmt"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/router"
)

func init() {
	actions.SetTunnelHandler(actions.ActionTunnelDomainAdd, HandleTunnelDomainAdd)
	actions.SetTunnelHandler(actions.ActionTunnelDomainRemove, HandleTunnelDomainRemove)
}

// requireDomain returns the config, and the tunnel and the domain that a
// command names.
func requireDomain(ctx *actions.Context, usage string) (cfg *config.Config, tag, domain string, err error) {
	if cfg, err = RequireConfig(ctx); err != nil {
		return nil, "", "", err
	}
	if tag, err = RequireTag(ctx, "tunnel"); err != nil {
		return nil, "", "", err
	}
	if domain = config.NormalizeDomain(ctx.GetString("domain")); domain == "" {
		return nil, "", "", actions.DomainRequiredError(usage)
	}
	if err := cfg.Validate(); err != nil {
		return nil, "", "", invalidConfigError(err)
	}
	return cfg, tag, domain, nil
}

// HandleTunnelDomainAdd gives a tunnel another domain, or makes one of its
// domains the first.
func HandleTunnelDomainAdd(ctx *actions.Context) error {
	cfg, tag, domain, err := requireDomain(ctx, "add -t TAG -d DOMAIN [--first]")
	if err != nil {
		return err
	}
	first := ctx.GetBool("first")
	updated, err := actions.WithNewDomain(cfg, tag, domain, first)
	if err != nil {
		return err
	}
	if len(updated.GetTunnelByTag(tag).Domains) == len(cfg.GetTunnelByTag(tag).Domains) {
		return makeFirst(ctx, cfg, updated, tag)
	}
	if !ctx.IsInteractive { // the menu has asked
		for _, w := range actions.FurtherDomainWarnings(cfg, tag, domain) {
			ctx.Output.Warning(w)
		}
	}

	beginProgress(ctx, "Add Domain: "+tag)
	if err := changeDomains(ctx, cfg, updated, tag); err != nil {
		return failProgress(ctx, err)
	}
	done := fmt.Sprintf("Tunnel '%s' now has the domain %s too", tag, domain)
	if first {
		done += ", as the first one"
	}
	ctx.Output.Success(done)
	ctx.Output.Println()
	showDNSRecords(ctx, domain, router.QueryAddress(cfg, tag))
	ctx.Output.Println()
	showDomainHelp(ctx, cfg, tag, domain)
	endProgress(ctx)
	return nil
}

// makeFirst saves updated, in which only the order of the domains of a tunnel
// is another one. It matters for the link, not to vaydns-server and the DNS
// router, so nothing restarts.
func makeFirst(ctx *actions.Context, cfg, updated *config.Config, tag string) error {
	beginProgress(ctx, "First Domain: "+tag)
	if err := updated.Save(); err != nil {
		return failProgress(ctx, fmt.Errorf("failed to save config: %w", err))
	}
	*cfg = *updated
	domain := cfg.GetTunnelByTag(tag).Domain
	ctx.Output.Success(fmt.Sprintf("%s is the first domain of tunnel '%s' now", domain, tag))
	showDomainHelp(ctx, cfg, tag, domain)
	endProgress(ctx)
	return nil
}

func showDomainHelp(ctx *actions.Context, cfg *config.Config, tag, domain string) {
	for _, line := range actions.NewDomainHelp(cfg, tag, domain) {
		ctx.Output.Info(line)
	}
}

// HandleTunnelDomainRemove takes a domain away from a tunnel.
func HandleTunnelDomainRemove(ctx *actions.Context) error {
	cfg, tag, domain, err := requireDomain(ctx, "remove -t TAG -d DOMAIN --force")
	if err != nil {
		return err
	}
	updated, err := actions.WithoutDomain(cfg, tag, domain)
	if err != nil {
		return err
	}
	note, first := actions.RemovedDomainNote(cfg, tag, domain), cfg.GetTunnelByTag(tag).Domain

	beginProgress(ctx, "Remove Domain: "+tag)
	if err := changeDomains(ctx, cfg, updated, tag); err != nil {
		return failProgress(ctx, err)
	}
	ctx.Output.Success(fmt.Sprintf("Tunnel '%s' no longer has the domain %s", tag, domain))
	if now := cfg.GetTunnelByTag(tag).Domain; now != first {
		ctx.Output.Info(now + " is its first domain now")
	}
	if !ctx.IsInteractive { // the menu has said it
		ctx.Output.Warning(note)
	}
	ctx.Output.Info("The new link: " + actions.ShareCommand(cfg, tag))
	endProgress(ctx)
	return nil
}

// changeDomains puts updated, in which the tunnel tag has other domains, in the
// place of cfg. The tunnel and the DNS router restart only if they run.
func changeDomains(ctx *actions.Context, cfg, updated *config.Config, tag string) error {
	// Before anything is touched: it finds a missing or old program.
	writeUnit, err := router.PlanUnit(updated, tag)
	if err != nil {
		return err
	}
	t := updated.GetTunnelByTag(tag)
	tunnel := router.NewTunnel(t)
	running, state := tunnel.IsRunning(), router.TunnelStates(updated)[tag]
	routed := updated.IsMultiMode() && t.IsEnabled() && isServiceActive(dnsrouter.ServiceName)
	ctx.Output.Info("Changing the domains...")
	return changeServices(ctx, func() error {
		if err := updated.Save(); err != nil {
			return errors.Join(fmt.Errorf("failed to save config: %w", err), router.ErrNotApplied)
		}
		*cfg = *updated
		if err := writeUnit(); err != nil {
			return err
		}
		if running {
			if err := startTunnel(cfg, tunnel); err != nil {
				return fmt.Errorf("failed to restart tunnel: %w", err)
			}
		}
		if routed {
			if err := restartDNSRouterIfActive(); err != nil {
				return fmt.Errorf("failed to restart the DNS router: %w", err)
			}
		}
		return nil
	}, func() (names []string) {
		if state.Active && !state.Failing { // one that did not work before need not now
			names = withReverse(cfg, []string{tunnel.ServiceName})
		}
		if routed {
			names = append(names, dnsrouter.ServiceName)
		}
		return names
	})
}
