// Package handlers provides the business logic for dnstm actions.
package handlers

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/transport"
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

// RequireConfig checks installation/initialization requirements and loads config.
func RequireConfig(ctx *actions.Context) (*config.Config, error) {
	if err := CheckRequirements(ctx, true, true); err != nil {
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
		_ = tui.ShowMessage(tui.AppMessage{Type: "info", Message: msg})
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

// TunnelListen says where the tunnel tag, with port port, takes its
// queries: in single mode the active tunnel listens on port 53 of the
// external address and the others do not run; in multi mode each listens
// on 127.0.0.1 at its port, behind the DNS router.
func TunnelListen(cfg *config.Config, tag string, port int) string {
	if cfg.IsSingleMode() {
		if cfg.Route.Active == tag {
			return "port 53"
		}
		return "not active"
	}
	return fmt.Sprintf("127.0.0.1:%d", port)
}
