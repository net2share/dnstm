package handlers

import (
	"fmt"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/proxy"
)

func init() {
	actions.SetBackendHandler(actions.ActionBackendAuth, HandleBackendAuth)
}

// HandleBackendAuth enables, disables, or changes SOCKS5 authentication.
func HandleBackendAuth(ctx *actions.Context) error {
	cfg, err := RequireConfig(ctx)
	if err != nil {
		return err
	}

	tag, err := RequireTag(ctx, "backend")
	if err != nil {
		return err
	}

	backend := cfg.GetBackendByTag(tag)
	if backend == nil {
		return actions.BackendNotFoundError(tag)
	}

	if backend.Type != config.BackendSOCKS {
		return fmt.Errorf("backend '%s' is not a SOCKS backend", tag)
	}

	disable := ctx.GetBool("disable")
	if disable {
		backend.Socks = nil
	} else {
		user := ctx.GetString("user")
		password := ctx.GetString("password")
		if user == "" || password == "" {
			return fmt.Errorf("both user and password are required to enable authentication")
		}
		backend.Socks = &config.SocksConfig{User: user, Password: password}
	}
	defer holdChange()() // the proxy reads the new credentials only at a restart
	if err := cfg.Save(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	// dnstm serves only the built-in backend; the proxy rereads the config
	// when it restarts. A stopped proxy stays stopped.
	if backend.IsBuiltinSocks() && proxy.IsRunning() {
		if err := proxy.Restart(); err != nil {
			return fmt.Errorf("saved, but restarting the SOCKS proxy failed: %w", err)
		}
	}

	if disable {
		ctx.Output.Success("SOCKS5 authentication disabled")
	} else {
		ctx.Output.Success(fmt.Sprintf("SOCKS5 authentication enabled (user: %s)", backend.Socks.User))
	}
	return nil
}
