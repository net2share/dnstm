package menu

import (
	"fmt"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/ui"
	"github.com/net2share/go-corelib/tui"
)

// domainsEntry is on the page of a tunnel that can have several domains.
var domainsEntry = tui.MenuOption{Label: "Domains", Value: "domains"}

// runDomainsMenu shows the domains of a tunnel.
func runDomainsMenu(tag string) {
	for {
		cfg, err := config.Load()
		if err == nil {
			err = actions.CheckDomainsTunnel(cfg, tag)
		}
		if err != nil {
			_ = ui.ShowMessage(tui.AppMessage{Type: "error", Message: err.Error()})
			return
		}
		t := cfg.GetTunnelByTag(tag)
		about := "Newer clients use all of them together: if one is blocked, the others go on. Older clients and apps use only the first one."
		if cfg.IsReverse(t) {
			about = "The way out uses all of them together: if one is blocked, the others go on."
		}
		choice, err := ui.RunMenu(tui.MenuConfig{
			Title:       fmt.Sprintf("Domains (%s)", tag),
			Description: about,
			Options:     domainOptions(t.AllDomains()),
		})
		if err != nil || choice == "" || choice == "back" {
			return
		}
		if choice != actions.ActionTunnelDomainAdd {
			runDomainPage(tag, choice, choice == t.Domain)
		} else if err := runActionWithArgs(choice, []string{tag}); err != nil && err != errCancelled {
			_ = ui.ShowMessage(tui.AppMessage{Type: "error", Message: err.Error()})
		}
	}
}

// runDomainPage shows what can be done with one domain of a tunnel. It ends
// after a change.
func runDomainPage(tag, domain string, isFirst bool) {
	options := []tui.MenuOption{{Label: "Remove", Value: actions.ActionTunnelDomainRemove}, {Label: "Back", Value: "back"}}
	if !isFirst {
		options = append([]tui.MenuOption{{Label: "Make it the first", Value: actions.ActionTunnelDomainAdd}}, options...)
	}
	for {
		choice, err := ui.RunMenu(tui.MenuConfig{Title: domain, Description: fmt.Sprintf("A domain of the tunnel '%s'", tag), Options: options})
		if err != nil || choice == "" || choice == "back" {
			return
		}
		if err = changeDomain(choice, tag, domain); err == nil {
			return
		}
		if err != errCancelled {
			_ = ui.ShowMessage(tui.AppMessage{Type: "error", Message: err.Error()})
		}
	}
}

func domainOptions(domains []string) []tui.MenuOption {
	var options []tui.MenuOption
	if len(domains) < config.MaxDomains {
		options = append(options, tui.MenuOption{Label: "Add", Value: actions.ActionTunnelDomainAdd}, tui.MenuOption{Separator: true})
	}
	for _, d := range domains {
		options = append(options, tui.MenuOption{Label: d, Value: d})
	}
	return append(options, tui.MenuOption{Separator: true}, tui.MenuOption{Label: "Back", Value: "back"})
}

// changeDomain runs an action on a domain that a tunnel has: to make it the
// first, or to remove it, after a question.
func changeDomain(actionID, tag, domain string) error {
	action := actions.Get(actionID)
	ctx := newActionContext()
	ctx.Values["tag"], ctx.Values["domain"], ctx.Values["first"] = tag, domain, true
	if err := handleConfirmation(ctx, action, domain); err != nil {
		return err
	}
	return runHandler(action, ctx)
}
