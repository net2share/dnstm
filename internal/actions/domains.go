package actions

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/go-corelib/tui"
)

func init() {
	// Register tunnel.domain action (submenu)
	Register(&Action{
		ID:     ActionTunnelDomain,
		Parent: ActionTunnel,
		Use:    "domain",
		Short:  "Manage the domains of a VayDNS tunnel",
		Long: fmt.Sprintf("Give a VayDNS tunnel further domains, or take them away. It can have up to %d.\n\n", config.MaxDomains) +
			"Clients use all of them together. If one is blocked, open connections go on through the others. It is also faster where DNS resolvers limit the queries for each registered domain.",
		MenuLabel:         "Domains",
		IsSubmenu:         true,
		RequiresInstalled: true,
	})

	// Register tunnel.domain.add action
	Register(&Action{
		ID:        ActionTunnelDomainAdd,
		Exclusive: true,
		Parent:    ActionTunnelDomain,
		Use:       "add",
		Short:     "Give a VayDNS tunnel another domain",
		Long: "Give a VayDNS tunnel another domain. If the tunnel runs, it restarts. Clients need the new link to use the domain.\n\n" +
			"Older clients and apps use only the first domain of a link. With --first, the new domain becomes the first one. If the tunnel has it already, it only moves to the front, and nothing restarts.",
		MenuLabel:         "Add",
		RequiresRoot:      true,
		RequiresInstalled: true,
		Args:              domainTag(),
		Inputs: []InputField{{
			Name:        "domain",
			Label:       "Domain",
			ShortFlag:   'd',
			Type:        InputTypeText,
			Required:    true,
			Description: "Domain whose NS record points to this server. Best is one that you have registered separately, and about as long as the others",
			MenuCheck: func(ctx *Context, v string) error {
				_, err := WithNewDomain(ctx.Config, ctx.GetString("tag"), v, false)
				return err
			},
			MenuAdvice: func(ctx *Context, v string) *tui.ConfirmConfig {
				return AdviseFurtherDomain(ctx.Config, ctx.GetString("tag"), v)
			},
		}, {
			Name:        "first",
			Label:       "First",
			Type:        InputTypeBool,
			Description: "Make it the first domain of the tunnel, also if the tunnel has it already",
		}},
		MenuConfirm: func(ctx *Context) *ConfirmConfig {
			w := LongerDomainWarning(ctx.Config, ctx.GetString("tag"), ctx.GetString("domain"))
			if w == "" {
				return nil
			}
			return &ConfirmConfig{Message: "Add a longer domain to?", Description: w, DefaultNo: true}
		},
	})

	// Register tunnel.domain.remove action
	Register(&Action{
		ID:                ActionTunnelDomainRemove,
		Exclusive:         true,
		Parent:            ActionTunnelDomain,
		Use:               "remove",
		Short:             "Take a domain away from a VayDNS tunnel",
		Long:              "Take a domain away from a VayDNS tunnel that has several. If the tunnel runs, it restarts. If it is the first domain, the next one becomes the first.",
		MenuLabel:         "Remove",
		RequiresRoot:      true,
		RequiresInstalled: true,
		Args:              domainTag(),
		Inputs: []InputField{{
			Name:        "domain",
			Label:       "Domain",
			ShortFlag:   'd',
			Type:        InputTypeText,
			Required:    true,
			Description: "Domain to take away",
			ShowIf:      func(ctx *Context) bool { return !ctx.IsInteractive }, // chosen from a list
		}},
		Confirm: &confirmDomainRemove,
	})
}

var confirmDomainRemove = ConfirmConfig{
	Message: "Remove the domain?",
	DescriptionFunc: func(ctx *Context) string {
		return RemovedDomainNote(ctx.Config, ctx.GetString("tag"), config.NormalizeDomain(ctx.GetString("domain")))
	},
	DefaultNo: true,
	ForceFlag: "force",
	Check: func(ctx *Context) error {
		if ctx.GetString("domain") == "" {
			return DomainRequiredError("remove -t TAG -d DOMAIN --force")
		}
		_, err := WithoutDomain(ctx.Config, ctx.GetString("tag"), ctx.GetString("domain"))
		return err
	},
}

// DomainRequiredError is for a command without --domain.
func DomainRequiredError(usage string) error {
	return errors.New("--domain/-d is required\n\nUsage: dnstm tunnel domain " + usage)
}

func domainTag() *ArgsSpec {
	return &ArgsSpec{
		Name:        "tag",
		Description: "Tunnel tag",
		Required:    true,
		Resolve:     (*config.Config).ResolveTunnelTag,
	}
}

// CheckDomainsTunnel refuses a tag whose tunnel cannot have several domains.
func CheckDomainsTunnel(cfg *config.Config, tag string) error {
	if cfg == nil {
		return NotInitializedError()
	}
	t := cfg.GetTunnelByTag(tag)
	switch {
	case t == nil && cfg.GetExitByTag(tag) != nil:
		return NewActionError(fmt.Sprintf("this server is the way out in '%s', and gets its domains with the link of the other server", tag),
			"Change them there. Then join again here with the new link")
	case t == nil:
		return TunnelNotFoundError(tag)
	case !config.TakesSeveralDomains(t.Transport):
		return fmt.Errorf("tunnel '%s' uses %s: only VayDNS tunnels can have several domains", tag, config.GetTransportTypeDisplayName(t.Transport))
	}
	return nil
}

// WithNewDomain returns cfg with one more domain for the tunnel tag, if that
// can work. With first, it is the first one; one that the tunnel has already
// then moves to the front.
func WithNewDomain(cfg *config.Config, tag, domain string, first bool) (*config.Config, error) {
	if err := CheckDomainsTunnel(cfg, tag); err != nil {
		return nil, err
	}
	all := cfg.GetTunnelByTag(tag).AllDomains()
	domain = config.NormalizeDomain(domain)
	switch i := slices.IndexFunc(all, func(d string) bool { return strings.EqualFold(d, domain) }); {
	case i == 0 && first:
		return nil, fmt.Errorf("%s is the first domain of tunnel '%s' already", domain, tag)
	case i > 0 && first:
		domain = all[i]
		all = slices.Delete(all, i, i+1)
	case i >= 0:
		return nil, fmt.Errorf("tunnel '%s' has the domain %s already", tag, domain)
	default:
		if err := cfg.CheckNewDomain(domain); err != nil { // names the other tunnel
			return nil, err
		}
	}
	if first {
		return cfg.WithDomains(tag, slices.Insert(all, 0, domain))
	}
	return cfg.WithDomains(tag, append(all, domain))
}

// WithoutDomain returns cfg without this domain of the tunnel tag.
func WithoutDomain(cfg *config.Config, tag, domain string) (*config.Config, error) {
	if err := CheckDomainsTunnel(cfg, tag); err != nil {
		return nil, err
	}
	all := cfg.GetTunnelByTag(tag).AllDomains()
	domain = config.NormalizeDomain(domain)
	if !config.HasDomain(all, domain) {
		return nil, NewActionError(fmt.Sprintf("tunnel '%s' does not have the domain %s", tag, domain), "It has: "+strings.Join(all, ", "))
	}
	if len(all) == 1 {
		return nil, NewActionError(fmt.Sprintf("%s is the only domain of tunnel '%s'", domain, tag), "Add another one first, or remove the tunnel")
	}
	return cfg.WithDomains(tag, slices.DeleteFunc(all, func(d string) bool { return strings.EqualFold(d, domain) }))
}

// RemovedDomainNote says who is cut off without this domain. cfg still has it.
// A link that begins with it can be around even if it is not the first now.
func RemovedDomainNote(cfg *config.Config, tag, domain string) string {
	if cfg == nil || cfg.GetTunnelByTag(tag) == nil {
		return ""
	}
	if cfg.IsReverse(cfg.GetTunnelByTag(tag)) {
		return fmt.Sprintf("A way out that has only %s loses the connection, until it joins again with the new link.", domain)
	}
	return fmt.Sprintf("Clients whose link has only %[1]s stop working. So do older clients and apps if their link begins with %[1]s, as they use only the first domain.", domain)
}

// NewDomainHelp says how the clients of the tunnel tag, or its way out, get to
// know a domain that was just added or made the first, and who uses it.
func NewDomainHelp(cfg *config.Config, tag, domain string) []string {
	t := cfg.GetTunnelByTag(tag)
	check := fmt.Sprintf("Check the DNS records with 'dig +trace NS %s'. When they are there, ", domain)
	if cfg.IsReverse(t) {
		return []string{fmt.Sprintf("%sshow the new link here: %s. Then join with it on each way out: 'dnstm reverse join'. Until then, a way out goes on with the domains that it has", check, ShareCommand(cfg, tag))}
	}
	who := fmt.Sprintf("Everybody with the new link uses %s, also older clients and apps, which use only the first domain of a link", domain)
	if !strings.EqualFold(t.Domain, domain) {
		who = fmt.Sprintf("vaydns-client v0.4.3 or later uses %[1]s too once it has the new link. Older clients and apps use only the first domain of a link, %[2]s. For them: 'dnstm tunnel domain add -t %[3]s -d %[1]s --first'", domain, t.Domain, tag)
	}
	return []string{fmt.Sprintf("%sshare the new link: %s. Old links go on working", check, ShareCommand(cfg, tag)), who}
}

// ShareCommand returns the command that shows the link of the tunnel tag.
func ShareCommand(cfg *config.Config, tag string) string {
	if cfg.IsReverse(cfg.GetTunnelByTag(tag)) {
		return fmt.Sprintf("'dnstm reverse share -t %s'", tag)
	}
	return fmt.Sprintf("'dnstm tunnel share -t %s'", tag)
}
