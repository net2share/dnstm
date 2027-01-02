// Package menu provides the interactive menu for dnstm.
package menu

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/handlers"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/transport"
	"github.com/net2share/dnstm/internal/ui"
	"github.com/net2share/dnstm/internal/updater"
	"github.com/net2share/dnstm/internal/version"
	"github.com/net2share/go-corelib/tui"
)

// errCancelled is returned when user cancels/backs out.
var errCancelled = errors.New("cancelled")

// errExitMenu ends the menu: after an uninstall, or after dnstm updated itself.
var errExitMenu = errors.New("exit menu")

// InitTUI sets up the TUI environment. Must be called before any interactive menu.
func InitTUI() {
	tui.SetAppInfo("dnstm", version.Version, version.BuildTime)
	tui.BeginSession()
}

// RunInteractive shows the main interactive menu.
func RunInteractive() error {
	defer tui.EndSession()
	return runMainMenu()
}

// Update check caching for session
var (
	updateCheckCache   *updater.UpdateReport
	updateCheckDone    bool
	updateCheckMutex   sync.Mutex
	updateCheckStarted bool
	// updateCheckGen counts cache resets, so a check started before an
	// update cannot store its stale report afterwards.
	updateCheckGen int
)

// updateCheckWait is how long the first menu waits for the update check. A
// slow or blocked GitHub must not hold up the menu: the banner then shows on
// a later render, once the check finishes.
const updateCheckWait = 2 * time.Second

// checkForUpdatesBanner returns a banner message if updates are available.
// On first call, starts a background check and waits up to updateCheckWait.
// On subsequent calls, returns the cached result immediately.
func checkForUpdatesBanner() string {
	updateCheckMutex.Lock()

	if updateCheckDone {
		report := updateCheckCache
		updateCheckMutex.Unlock()
		return formatUpdateBanner(report)
	}

	// Start background check if not started
	if !updateCheckStarted {
		updateCheckStarted = true
		gen := updateCheckGen
		done := make(chan struct{})
		go func() {
			report, _ := updater.CheckForUpdates(version.Version, updater.UpdateOptions{})
			updateCheckMutex.Lock()
			if gen == updateCheckGen {
				updateCheckCache = report
				updateCheckDone = true
			}
			updateCheckMutex.Unlock()
			close(done)
		}()
		updateCheckMutex.Unlock()

		// Wait for the check to complete or timeout
		select {
		case <-done:
		case <-time.After(updateCheckWait):
		}

		// Return whatever we have
		updateCheckMutex.Lock()
		report := updateCheckCache
		updateCheckMutex.Unlock()
		return formatUpdateBanner(report)
	}

	updateCheckMutex.Unlock()
	return ""
}

// formatUpdateBanner formats the update banner message.
func formatUpdateBanner(report *updater.UpdateReport) string {
	if report == nil {
		return ""
	}
	if !report.HasUpdates() {
		return report.Notice()
	}

	var parts []string

	if report.DnstmUpdate != nil {
		parts = append(parts, fmt.Sprintf("dnstm %s -> %s",
			report.DnstmUpdate.Current, report.DnstmUpdate.Latest))
	}

	for _, bu := range report.BinaryUpdates {
		current := bu.CurrentVersion
		if current == "" {
			current = "?"
		}
		parts = append(parts, fmt.Sprintf("%s %s -> %s",
			bu.Binary, current, bu.LatestVersion))
	}

	banner := "Updates available: " + strings.Join(parts, ", ")
	if notice := report.Notice(); notice != "" {
		banner += "\n" + notice
	}
	return banner
}

// buildTunnelSummary builds a summary string for the main menu header.
func buildTunnelSummary() string {
	cfg, err := config.Load()
	if err != nil {
		return "⚠ Cannot read the configuration: " + err.Error()
	}

	return tunnelSummary(cfg, router.TunnelStates(cfg))
}

func tunnelSummary(cfg *config.Config, states map[string]service.State) string {
	count := map[string]int{}
	for _, s := range states {
		count[s.Word()]++
	}
	summary := fmt.Sprintf("Tunnels: %d", len(cfg.Tunnels))
	running, failing := count["Running"], count["Failing"]
	if running > 0 || failing == 0 {
		summary += fmt.Sprintf(" | Running: %d", running)
	}
	if failing > 0 {
		summary += fmt.Sprintf(" | Failing: %d", failing)
	}
	if cfg.IsSingleMode() && cfg.Route.Active != "" {
		summary += " | Active: " + cfg.Route.Active
	}
	return summary
}

// installNote says why a server that is set up needs Install again, or
// returns "". Everything else is offered too, and what needs every binary is
// refused when chosen.
func installNote(missing []string, unfinished bool) string {
	if len(missing) == 0 && !unfinished {
		return ""
	}
	note, cure := "", "Install puts them back" // short: the menu needs the lines
	if len(missing) > 0 {
		note = "⚠ Missing: " + strings.Join(missing, ", ") + "\n"
	}
	if unfinished {
		note, cure = note+"⚠ The installation did not finish: tunnels may not work\n", "Install finishes it"
	}
	if len(missing) > 0 {
		cure += ". Until then, tunnels cannot be started"
	}
	return note + cure
}

func runMainMenu() error {
	cursor := ""
	for {
		binariesInstalled := transport.IsInstalled()

		var options []tui.MenuOption
		var header string
		var description string

		if !router.IsInitialized() {
			// Not set up: only Install.
			if binariesInstalled {
				description = "⚠ dnstm is not set up: Install creates its configuration"
			} else {
				description = "⚠ dnstm not installed\nMissing: " + strings.Join(transport.GetMissingBinaries(), ", ")
			}

			options = append(options, tui.MenuOption{Label: "Install (Required)", Value: actions.ActionInstall})
			options = append(options, tui.MenuOption{Label: "Exit", Value: "exit"})
		} else {
			// Build tunnel summary for header
			header = buildTunnelSummary()

			if description = installNote(transport.GetMissingBinaries(), handlers.InstallUnfinished()); description != "" {
				options = append(options, tui.MenuOption{Label: "Install (finish or repair)", Value: actions.ActionInstall})
			} else if cfg, err := config.Load(); err == nil && handlers.ProxyDown(cfg) {
				description = "⚠ The SOCKS proxy is down, so its tunnels carry no traffic\nTry Router → Start/Restart"
			} else if updateBanner := checkForUpdatesBanner(); updateBanner != "" {
				// Check for updates (async, cached)
				description = updateBanner
			}

			options = append(options, tui.MenuOption{Label: "Tunnels →", Value: actions.ActionTunnel})
			options = append(options, tui.MenuOption{Label: "Reverse tunnels →", Value: actions.ActionReverse})
			options = append(options, tui.MenuOption{Label: "Backends →", Value: actions.ActionBackend})
			options = append(options, tui.MenuOption{Label: "Router →", Value: actions.ActionRouter})
			options = append(options, tui.MenuOption{Label: "Update", Value: actions.ActionUpdate})
			options = append(options, tui.MenuOption{Label: "Uninstall", Value: actions.ActionUninstall})
			options = append(options, tui.MenuOption{Label: "", Separator: true})
			options = append(options, tui.MenuOption{Label: "External Tools", Separator: true})
			options = append(options, tui.MenuOption{Label: "SSH Tunnel Users ↗", Value: actions.ActionSSHUsers})
			options = append(options, tui.MenuOption{Label: "", Separator: true})
			options = append(options, tui.MenuOption{Label: "Exit", Value: "exit"})
		}

		choice, err := ui.RunMenu(tui.MenuConfig{
			Header:      header,
			Title:       "DNSTM",
			Description: description,
			Options:     options,
			Selected:    indexOf(options, cursor),
		})
		if err != nil {
			return err
		}

		if choice == "" || choice == "exit" {
			return nil
		}

		cursor = stayOnSubmenu(choice)
		err = handleMainMenuChoice(choice)
		if errors.Is(err, errCancelled) {
			continue
		}
		if errors.Is(err, errExitMenu) {
			return nil
		}
		if err != nil {
			_ = ui.ShowMessage(tui.AppMessage{Type: "error", Message: err.Error()})
		}
	}
}

func handleMainMenuChoice(choice string) error {
	switch choice {
	case actions.ActionRouter:
		return RunSubmenu(actions.ActionRouter)
	case actions.ActionTunnel:
		return runTunnelMenu()
	case actions.ActionReverse:
		return runReverseMenu()
	case actions.ActionBackend:
		return runBackendMenu()
	case actions.ActionSSHUsers:
		return RunAction(actions.ActionSSHUsers)
	case actions.ActionInstall:
		if err := RunAction(actions.ActionInstall); err != nil {
			if err != errCancelled {
				return err
			}
			return errCancelled
		}
		// No WaitForEnter needed - progress view handles its own dismissal
		return errCancelled
	case actions.ActionUpdate:
		if err := RunAction(actions.ActionUpdate); err != nil {
			if errors.Is(err, actions.ErrRestartRequired) {
				return errExitMenu
			}
			if err == errCancelled {
				return errCancelled
			}
			return err
		}
		// Clear update cache after update
		updateCheckMutex.Lock()
		updateCheckCache = nil
		updateCheckDone = false
		updateCheckStarted = false
		updateCheckGen++
		updateCheckMutex.Unlock()
		return errCancelled
	case actions.ActionUninstall:
		if err := RunAction(actions.ActionUninstall); err != nil {
			if err == errCancelled {
				return errCancelled
			}
			return err
		}
		return errExitMenu
	}
	return nil
}

// runTunnelMenu shows the tunnel submenu with special handling for list navigation.
func runTunnelMenu() error {
	cursor := ""
	for {
		options := []tui.MenuOption{
			{Label: "Add", Value: actions.ActionTunnelAdd},
		}

		// Load tunnels and show inline list
		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("cannot read the configuration: %w", err)
		}
		if len(cfg.Tunnels) > 0 {
			options = append(options, tui.MenuOption{Separator: true})
			states := router.TunnelStates(cfg)
			for _, t := range cfg.Tunnels {
				status := actions.StateSymbol(states[t.Tag])
				transportName := config.GetTransportTypeDisplayName(t.Transport)
				label := fmt.Sprintf("%s %s (%s → %s)", status, t.Tag, transportName, t.Backend)
				options = append(options, tui.MenuOption{Label: label, Value: "tunnel:" + t.Tag})
			}
		}

		options = append(options, tui.MenuOption{Separator: true})
		options = append(options, tui.MenuOption{Label: "Back", Value: "back"})

		choice, err := ui.RunMenu(tui.MenuConfig{
			Title:    "Tunnels",
			Options:  options,
			Selected: indexOf(options, cursor),
		})
		if err != nil || choice == "" || choice == "back" {
			return errCancelled
		}

		cursor = choice
		switch {
		case choice == actions.ActionTunnelAdd:
			if err := RunAction(actions.ActionTunnelAdd); err != nil {
				if err != errCancelled {
					_ = ui.ShowMessage(tui.AppMessage{Type: "error", Message: err.Error()})
				}
			}
		case strings.HasPrefix(choice, "tunnel:"):
			tag := strings.TrimPrefix(choice, "tunnel:")
			_ = runTunnelManageMenu(tag) // shows its errors itself
		}
	}
}

// activate makes a tunnel the active one in single mode.
const activate = "activate"

// tunnelTitle names a tunnel and its state. A stopped one may still start
// again, at boot or with the router.
func tunnelTitle(tag string, state service.State, canStop bool) string {
	word := state.Word()
	if word == "Stopped" && canStop {
		word = "Stopped, but enabled"
	}
	return fmt.Sprintf("%s (%s)", tag, word)
}

// makeActive is the entry that puts a tunnel in the place of the active one.
func makeActive(cfg *config.Config) tui.MenuOption {
	label := "Make active"
	if cfg.Route.Active != "" {
		label = fmt.Sprintf("Make active (replaces '%s')", cfg.Route.Active)
	}
	return tui.MenuOption{Label: label, Value: activate}
}

// tunnelOptions are the entries of a tunnel's page. In single mode only the
// active tunnel can be started; another one can take its place.
func tunnelOptions(cfg *config.Config, tag string, isRunning, canStop bool) []tui.MenuOption {
	options := []tui.MenuOption{
		{Label: "Status", Value: "status"},
		{Label: "Share", Value: "share"},
	}
	if t := cfg.GetTunnelByTag(tag); t != nil && config.TakesSeveralDomains(t.Transport) {
		options = append(options, domainsEntry)
	}
	options = append(options, tui.MenuOption{Label: "Logs", Value: "logs"})
	switch {
	case cfg.IsSingleMode() && cfg.Route.Active != tag:
		options = append(options, makeActive(cfg))
	case isRunning:
		options = append(options, tui.MenuOption{Label: "Restart", Value: "restart"}, tui.MenuOption{Label: "Stop", Value: "stop"})
	default:
		options = append(options, tui.MenuOption{Label: "Start", Value: "start"})
		if canStop {
			options = append(options, tui.MenuOption{Label: "Stop", Value: "stop"})
		}
	}
	return append(options, tui.MenuOption{Label: "Remove", Value: "remove"}, tui.MenuOption{Label: "Back", Value: "back"})
}

// runTunnelManageMenu shows management options for a specific tunnel.
func runTunnelManageMenu(tag string) error {
	cursor := ""
	for {
		cfg, err := config.Load()
		if err != nil {
			_ = ui.ShowMessage(tui.AppMessage{Type: "error", Message: "Failed to load config: " + err.Error()})
			return errCancelled
		}

		tunnelCfg := cfg.GetTunnelByTag(tag)
		if tunnelCfg == nil {
			_ = ui.ShowMessage(tui.AppMessage{Type: "error", Message: fmt.Sprintf("Tunnel '%s' not found", tag)})
			return errCancelled
		}

		tunnel := router.NewTunnel(tunnelCfg)
		state := router.TunnelStates(cfg)[tag]
		// A crash-looping tunnel, a failed one still enabled at boot, or (in
		// multi mode) one the config would start again, is not running but
		// can be stopped.
		canStop := !state.Active && (tunnel.IsRunning() || tunnel.IsUnitEnabled() || (cfg.IsMultiMode() && tunnelCfg.IsEnabled()))

		options := tunnelOptions(cfg, tag, state.Active, canStop)

		transportName := config.GetTransportTypeDisplayName(tunnelCfg.Transport)
		choice, err := ui.RunMenu(tui.MenuConfig{
			Title:       tunnelTitle(tag, state, canStop),
			Description: fmt.Sprintf("%s → %s (%s)", transportName, config.ShortDomains(tunnelCfg.AllDomains()), handlers.TunnelListen(cfg, tunnelCfg.Tag, tunnelCfg.Port)),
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

		// Execute the action with the tunnel tag as argument
		actionID := "tunnel." + choice
		if choice == activate {
			actionID = actions.ActionRouterSwitch
		}
		cursor = stay(actionID, choice)
		if err := runTunnelAction(actionID, tag); err != nil {
			if err == errCancelled {
				continue
			}
			_ = ui.ShowMessage(tui.AppMessage{Type: "error", Message: err.Error()})
		} else {
			// Check if tunnel was removed
			if choice == "remove" {
				return errCancelled
			}
			// Skip WaitForEnter for actions that use TUI info/progress view
			if !isInfoViewAction(actionID) {
				ui.WaitForEnter()
			}
		}
	}
}

// runTunnelAction runs a tunnel action with the given tag as argument.
func runTunnelAction(actionID, tunnelTag string) error {
	// Special handling for actions that need the tunnel tag
	switch actionID {
	case actions.ActionTunnelStatus, actions.ActionTunnelShare, actions.ActionTunnelLogs,
		actions.ActionTunnelStart, actions.ActionTunnelStop, actions.ActionTunnelRestart, actions.ActionTunnelRemove,
		actions.ActionRouterSwitch:
		return runActionWithArgs(actionID, []string{tunnelTag})
	default:
		return RunAction(actionID)
	}
}

// runActionWithArgs runs an action with predefined arguments, handling confirmation if needed.
func runActionWithArgs(actionID string, args []string) error {
	action := actions.Get(actionID)
	if action == nil {
		return fmt.Errorf("unknown action: %s", actionID)
	}

	// Build context and set arg from args
	ctx := newActionContext()
	if err := requireBinaries(action, ctx); err != nil {
		return err
	}
	var argValue string
	if action.Args != nil && len(args) > 0 {
		argValue = args[0]
		ctx.Values[action.Args.Name] = argValue
	}

	// Collect any additional inputs interactively (e.g., SSH user/password for tunnel share)
	if err := collectInputs(ctx, action); err != nil {
		return err
	}

	if err := handleConfirmation(ctx, action, argValue); err != nil {
		return err
	}

	return runHandler(action, ctx)
}

// runBackendMenu shows the backend submenu with special handling for list navigation.
func runBackendMenu() error {
	cursor := ""
	for {
		options := []tui.MenuOption{
			{Label: "Add", Value: actions.ActionBackendAdd},
		}

		// Load backends and show inline list
		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("cannot read the configuration: %w", err)
		}
		if len(cfg.Backends) > 0 {
			options = append(options, tui.MenuOption{Separator: true})
			for _, b := range cfg.Backends {
				typeName := config.GetBackendTypeDisplayName(b.Type)
				builtIn := ""
				if b.IsBuiltIn() {
					builtIn = " [built-in]"
				}
				label := fmt.Sprintf("%s (%s)%s", b.Tag, typeName, builtIn)
				options = append(options, tui.MenuOption{Label: label, Value: "backend:" + b.Tag})
			}
		}

		options = append(options, tui.MenuOption{Separator: true})
		options = append(options, tui.MenuOption{Label: "Back", Value: "back"})

		choice, err := ui.RunMenu(tui.MenuConfig{
			Title:    "Backends",
			Options:  options,
			Selected: indexOf(options, cursor),
		})
		if err != nil || choice == "" || choice == "back" {
			return errCancelled
		}

		cursor = choice
		switch {
		case choice == actions.ActionBackendAdd:
			if err := RunAction(actions.ActionBackendAdd); err != nil {
				if err != errCancelled {
					_ = ui.ShowMessage(tui.AppMessage{Type: "error", Message: err.Error()})
				}
			} else if !isInfoViewAction(actions.ActionBackendAdd) {
				ui.WaitForEnter()
			}
		case strings.HasPrefix(choice, "backend:"):
			tag := strings.TrimPrefix(choice, "backend:")
			_ = runBackendManageMenu(tag) // shows its errors itself
		}
	}
}

// runBackendManageMenu shows management options for a specific backend.
func runBackendManageMenu(tag string) error {
	cursor := ""
	for {
		cfg, err := config.Load()
		if err != nil {
			_ = ui.ShowMessage(tui.AppMessage{Type: "error", Message: "Failed to load config: " + err.Error()})
			return errCancelled
		}

		backend := cfg.GetBackendByTag(tag)
		if backend == nil {
			_ = ui.ShowMessage(tui.AppMessage{Type: "error", Message: fmt.Sprintf("Backend '%s' not found", tag)})
			return errCancelled
		}

		typeName := config.GetBackendTypeDisplayName(backend.Type)

		description, options := backendPage(cfg, backend)
		choice, err := ui.RunMenu(tui.MenuConfig{
			Title:       fmt.Sprintf("%s (%s)", tag, typeName),
			Description: description,
			Options:     options,
			Selected:    indexOf(options, cursor),
		})
		if err != nil || choice == "" || choice == "back" {
			return errCancelled
		}

		if choice == "auth" {
			cursor = choice
			switch err := runBackendAuthMenu(tag, backend); {
			case err == nil:
				cursor = ""
			case err != errCancelled:
				_ = ui.ShowMessage(tui.AppMessage{Type: "error", Message: err.Error()})
			}
			continue
		}

		// Execute the action with the backend tag as argument
		actionID := "backend." + choice
		cursor = stay(actionID, choice)
		if err := runBackendAction(actionID, tag); err != nil {
			if err == errCancelled {
				continue
			}
			_ = ui.ShowMessage(tui.AppMessage{Type: "error", Message: err.Error()})
		} else {
			// Check if backend was removed
			if choice == "remove" {
				return errCancelled
			}
			// Skip WaitForEnter for actions that use TUI info/progress view
			if !isInfoViewAction(actionID) {
				ui.WaitForEnter()
			}
		}
	}
}

// backendPage returns the text and the entries of a backend's page.
func backendPage(cfg *config.Config, b *config.BackendConfig) (description string, options []tui.MenuOption) {
	description = b.Address
	if b.Type == config.BackendShadowsocks {
		description = "SIP003 plugin mode"
	}
	options = []tui.MenuOption{{Label: "Status", Value: "status"}}
	if b.Type == config.BackendSOCKS {
		login := "Authentication: Disabled"
		if b.HasSocksAuth() {
			login = "Authentication: " + b.Socks.User
		}
		options = append(options, tui.MenuOption{Label: login, Value: "auth"})
	}
	using := cfg.GetTunnelsUsingBackend(b.Tag)
	switch {
	case b.IsBuiltIn():
	case b.Type == config.BackendReverse && len(using) > 0:
		description += fmt.Sprintf("\nBelongs to the reverse tunnel '%s', and is removed with it.", using[0].Tag)
	default:
		options = append(options, tui.MenuOption{Label: "Remove", Value: "remove"})
	}
	return description, append(options, tui.MenuOption{Label: "Back", Value: "back"})
}

// runBackendAuthMenu shows the authentication sub-menu for a SOCKS backend.
func runBackendAuthMenu(tag string, backend *config.BackendConfig) error {
	var options []tui.MenuOption
	if backend.HasSocksAuth() {
		options = []tui.MenuOption{
			{Label: "Change credentials", Value: "change"},
			{Label: "Disable", Value: "disable"},
			{Label: "Back", Value: "back"},
		}
	} else {
		options = []tui.MenuOption{
			{Label: "Enable", Value: "enable"},
			{Label: "Back", Value: "back"},
		}
	}

	choice, err := ui.RunMenu(tui.MenuConfig{
		Title:   "Authentication",
		Options: options,
	})
	if err != nil || choice == "" || choice == "back" {
		return errCancelled
	}

	switch choice {
	case "disable":
		ctx := newActionContext()
		ctx.Values["tag"] = tag
		ctx.Values["disable"] = true
		action := actions.Get(actions.ActionBackendAuth)
		if action == nil {
			return fmt.Errorf("backend auth action not found")
		}
		if err := handleConfirmation(ctx, action, ""); err != nil {
			return err
		}
		return runHandler(action, ctx)
	case "enable", "change":
		return runBackendAction(actions.ActionBackendAuth, tag)
	}

	return nil
}

// runBackendAction runs a backend action with the given tag as argument.
func runBackendAction(actionID, backendTag string) error {
	switch actionID {
	case actions.ActionBackendStatus, actions.ActionBackendRemove, actions.ActionBackendAuth:
		return runActionWithArgs(actionID, []string{backendTag})
	default:
		return RunAction(actionID)
	}
}

// indexOf returns the position of the option with this value, or 0.
func indexOf(options []tui.MenuOption, value string) int {
	for i, o := range options {
		if value != "" && o.Value == value {
			return i
		}
	}
	return 0
}

// stayOnSubmenu is stay for the main menu. Its other entries, such as SSH
// Users, can change the server without being Exclusive.
func stayOnSubmenu(choice string) string {
	if action := actions.Get(choice); action != nil && action.IsSubmenu {
		return choice
	}
	return ""
}

// stay returns the entry for the cursor after an action: the same one, but the
// first after a change. Enter pressed too often must not repeat a change.
func stay(actionID, choice string) string {
	if action := actions.Get(actionID); action != nil && action.Exclusive {
		return ""
	}
	return choice
}
