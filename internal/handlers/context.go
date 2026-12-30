// Package handlers provides the business logic for dnstm actions.
package handlers

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/transport"
	"github.com/net2share/dnstm/internal/ui"
	"github.com/net2share/go-corelib/osdetect"
	"github.com/net2share/go-corelib/tui"
)

// CheckRequirements validates common action requirements.
func CheckRequirements(ctx *actions.Context, requireInstalled, requireInitialized bool) error {
	if requireInstalled && !transport.IsInstalled() {
		missing := transport.GetMissingBinaries()
		return actions.NotInstalledError(missing)
	}

	if requireInitialized && !config.ConfigExists() {
		return actions.NotInitializedError()
	}

	return nil
}

// LoadConfig loads and caches the configuration.
func LoadConfig(ctx *actions.Context) (*config.Config, error) {
	if ctx.Config != nil {
		return ctx.Config, nil
	}

	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	ctx.Config = cfg
	return cfg, nil
}

// GetTunnelByTag retrieves a tunnel by tag from the config.
func GetTunnelByTag(ctx *actions.Context, tag string) (*config.TunnelConfig, error) {
	cfg, err := LoadConfig(ctx)
	if err != nil {
		return nil, err
	}

	tunnel := cfg.GetTunnelByTag(tag)
	if tunnel == nil {
		return nil, actions.TunnelNotFoundError(tag)
	}

	return tunnel, nil
}

// GeneratePassword generates a random base64-encoded password.
func GeneratePassword() string {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		panic("crypto/rand failed: " + err.Error())
	}
	return base64.StdEncoding.EncodeToString(bytes)
}

// GetDefaultSSHAddress returns the default SSH server address.
func GetDefaultSSHAddress() string {
	return "127.0.0.1:" + osdetect.DetectSSHPort()
}

// RequireConfig checks that dnstm is set up and loads the config. Whether the
// transport binaries must all be there is the action's RequiresInstalled,
// which the CLI and the menu check before running it.
func RequireConfig(ctx *actions.Context) (*config.Config, error) {
	if err := CheckRequirements(ctx, false, true); err != nil {
		return nil, err
	}
	return LoadConfig(ctx)
}

// RequireTag gets a tag value from context, returning a standardized error if empty.
func RequireTag(ctx *actions.Context, entity string) (string, error) {
	tag := ctx.GetString("tag")
	if tag == "" {
		return "", actions.NewActionError(
			fmt.Sprintf("%s tag required", entity),
			fmt.Sprintf("Usage: dnstm %s <command> -t <tag>", entity),
		)
	}
	return tag, nil
}

// beginProgress starts a progress view in interactive mode.
func beginProgress(ctx *actions.Context, title string) {
	if ctx.IsInteractive {
		ctx.Output.BeginProgress(title)
	}
}

// endProgress ends a progress view in interactive mode.
func endProgress(ctx *actions.Context) {
	if ctx.IsInteractive {
		ctx.Output.EndProgress()
	}
}

// reportNoChange reports that an action had nothing to do. In the menu it is
// shown in a message box, since the menu redraws straight after the action
// and would erase plain output.
func reportNoChange(ctx *actions.Context, msg string) {
	if ctx.IsInteractive {
		releaseLock()
		_ = ui.ShowMessage(tui.AppMessage{Type: "info", Message: msg})
		return
	}
	ctx.Output.Info(msg)
}

// failProgress shows an error in the progress view and returns the error.
// In interactive mode, the error is displayed in the progress view and nil is
// returned to prevent the menu from showing the same error again.
func failProgress(ctx *actions.Context, err error) error {
	if ctx.IsInteractive {
		ctx.Output.Error(fmt.Sprintf("Failed: %v", err))
		ctx.Output.EndProgress()
		return nil
	}
	return err
}

// GetModeDisplayName returns a human-readable mode name.
func GetModeDisplayName(mode string) string {
	switch mode {
	case "single":
		return "Single-tunnel"
	case "multi":
		return "Multi-tunnel"
	default:
		return mode
	}
}

// invalidConfigError reports that the configuration on disk is invalid, so a
// change cannot be saved until it is fixed.
func invalidConfigError(err error) error {
	return actions.NewActionError(
		fmt.Sprintf("current configuration is invalid: %v", err),
		"Remove or fix the offending tunnel or backend (for example 'dnstm tunnel remove' or 'dnstm backend auth'), or load a corrected copy with 'dnstm config load <file>' after checking it with 'dnstm config validate <file>'",
	)
}

// tunnelPort returns the port the tunnel tag, configured with port, listens
// on, or false for a tunnel that does not run in this mode: in single mode
// only the active tunnel runs, on port 53 of the external address; in multi
// mode each listens on 127.0.0.1 at its port, behind the DNS router.
func tunnelPort(cfg *config.Config, tag string, port int) (int, bool) {
	if !cfg.IsSingleMode() {
		return port, true
	}
	if cfg.Route.Active == tag {
		return 53, true
	}
	return 0, false
}

// TunnelListen says where the tunnel tag, configured with port, takes its
// queries (see tunnelPort).
func TunnelListen(cfg *config.Config, tag string, port int) string {
	p, ok := tunnelPort(cfg, tag, port)
	switch {
	case !ok:
		return "not active"
	case cfg.IsSingleMode():
		return "port 53"
	}
	return fmt.Sprintf("127.0.0.1:%d", p)
}

// tunnelPortRow is the Port line of a tunnel's details: the port it listens
// on, and in single mode the one it would use in multi mode.
func tunnelPortRow(cfg *config.Config, t *config.TunnelConfig) string {
	if cfg == nil || !cfg.IsSingleMode() {
		return fmt.Sprintf("%d", t.Port)
	}
	if _, ok := tunnelPort(cfg, t.Tag, t.Port); ok {
		return fmt.Sprintf("53 (%d in multi mode)", t.Port)
	}
	return fmt.Sprintf("%d in multi mode (not active)", t.Port)
}

// heldLock releases the lock that was taken for the running action.
var heldLock func()

// HoldLock records unlock as the lock the running action holds. The first
// screen that waits for the user releases it: the change is done by then,
// and the user may walk away from the screen. So does a handler that only
// waits once everything is saved. The returned func releases it if nothing did.
func HoldLock(unlock func()) (release func()) {
	heldLock = unlock
	return releaseLock
}

// changeHold is the hold of the change under way, see holdChange.
var changeHold = func() {}

// holdChange holds signals, as holdSignals does, for a handler that changes
// services in several steps. The hold ends when the returned func is called
// or, in the menu, at the screen that waits for the user.
func holdChange() (release func()) {
	changeHold = holdSignals(heldSignals...)
	return changeHold
}

func releaseLock() {
	if heldLock != nil {
		heldLock()
		heldLock = nil
	}
}
