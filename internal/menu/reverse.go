package menu

import (
	"fmt"
	"strings"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/handlers"
	"github.com/net2share/dnstm/internal/ui"
	"github.com/net2share/go-corelib/tui"
)

// runReverseMenu shows the reverse tunnels. The two ways to add one say what
// this server is, for people who do not know the feature.
func runReverseMenu() error {
	cursor := ""
	for {
		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("cannot read the configuration: %w", err)
		}
		options := reverseMenu(handlers.ReverseTunnels(cfg))
		choice, err := ui.RunMenu(tui.MenuConfig{
			Title:       "Reverse tunnels",
			Description: "Fast uploads from a restricted server, through another one. This might also help if that server cannot reach any DNS resolver. For downloads, use a direct tunnel. Begin on the restricted server.",
			Options:     options,
			Selected:    indexOf(options, cursor),
		})
		if err != nil || choice == "" || choice == "back" {
			return errCancelled
		}

		cursor = choice
		if tag, ok := strings.CutPrefix(choice, "reverse:"); ok {
			_ = runReverseManageMenu(tag) // shows its errors itself
		} else if err := RunAction(choice); err != nil && err != errCancelled {
			_ = ui.ShowMessage(tui.AppMessage{Type: "error", Message: err.Error()})
		}
	}
}

func reverseMenu(list []handlers.ReverseTunnel) []tui.MenuOption {
	options := []tui.MenuOption{
		{Label: actions.Get(actions.ActionReverseAdd).MenuLabel, Value: actions.ActionReverseAdd},
		{Label: actions.Get(actions.ActionReverseJoin).MenuLabel, Value: actions.ActionReverseJoin},
	}
	if len(list) > 0 {
		options = append(options, tui.MenuOption{Separator: true})
	}
	for _, r := range list {
		side := r.Side()
		if !r.Stray && r.Exit == nil {
			side = "restricted side" // "is restricted" would sound as if the tunnel was
		}
		options = append(options, tui.MenuOption{Label: fmt.Sprintf("%s %s (%s)", r.Symbol(), r.Tag, side), Value: "reverse:" + r.Tag})
	}
	return append(options, tui.MenuOption{Separator: true}, tui.MenuOption{Label: "Back", Value: "back"})
}

// reverseOptions are the entries of a reverse tunnel's page.
func reverseOptions(cfg *config.Config, r *handlers.ReverseTunnel) []tui.MenuOption {
	if r.Stray {
		return []tui.MenuOption{{Label: "Remove", Value: "remove"}, {Label: "Back", Value: "back"}}
	}
	options := []tui.MenuOption{{Label: "Status", Value: "status"}}
	if r.Exit == nil {
		options = append(options, tui.MenuOption{Label: "Share (link for the other server)", Value: "share"}, domainsEntry)
	}
	options = append(options, tui.MenuOption{Label: "Logs", Value: "logs"})
	if r.Exit == nil && cfg.IsSingleMode() && cfg.Route.Active != r.Tag {
		options = append(options, makeActive(cfg))
	} else if r.Status() == "Stopped" {
		options = append(options, tui.MenuOption{Label: "Start", Value: "start"})
	} else {
		options = append(options, tui.MenuOption{Label: "Restart", Value: "start"}, tui.MenuOption{Label: "Stop", Value: "stop"})
	}
	return append(options, tui.MenuOption{Label: "Remove", Value: "remove"}, tui.MenuOption{Label: "Back", Value: "back"})
}

// runReverseManageMenu shows the page of one reverse tunnel.
func runReverseManageMenu(tag string) error {
	cursor := ""
	for {
		cfg, err := config.Load()
		if err != nil {
			_ = ui.ShowMessage(tui.AppMessage{Type: "error", Message: "Failed to load config: " + err.Error()})
			return errCancelled
		}
		r := handlers.GetReverseTunnel(cfg, tag)
		if r == nil {
			_ = ui.ShowMessage(tui.AppMessage{Type: "error", Message: actions.ReverseNotFoundError(tag).Error()})
			return errCancelled
		}
		description := fmt.Sprintf("This server %s\n%s", r.Side(), config.ShortDomains(r.Domains))
		if r.Stray {
			description = "Not in the config: only its service is left"
		}
		if r.Reverse != nil {
			description += "\nSOCKS5 proxy: " + r.Reverse.Proxy
		}
		options := reverseOptions(cfg, r)
		choice, err := ui.RunMenu(tui.MenuConfig{
			Title:       fmt.Sprintf("%s (%s)", tag, r.Status()),
			Description: description,
			Options:     options,
			Selected:    indexOf(options, cursor),
		})
		if err != nil || choice == "" || choice == "back" {
			return errCancelled
		}

		if choice == domainsEntry.Value {
			cursor = choice
			runDomainsMenu(tag)
			continue
		}
		actionID := "reverse." + choice
		if choice == activate {
			actionID = actions.ActionRouterSwitch
		}
		cursor = stay(actionID, choice)
		if err := runActionWithArgs(actionID, []string{tag}); err != nil {
			if err != errCancelled {
				_ = ui.ShowMessage(tui.AppMessage{Type: "error", Message: err.Error()})
			}
		} else if choice == "remove" {
			return errCancelled
		}
	}
}
