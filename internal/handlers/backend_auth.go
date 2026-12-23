package handlers

import (
	"errors"
	"fmt"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/transport"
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
	// when it restarts. A stopped proxy stays stopped, unless a running
	// tunnel needs it.
	if backend.IsBuiltinSocks() && proxy.IsRunning() {
		if err := proxy.Restart(); err != nil {
			return fmt.Errorf("saved, but restarting the SOCKS proxy failed: %w", err)
		}
	}

	if backend.IsBuiltinSocks() {
		if err := updateProxyUsers(cfg, backend); err != nil {
			return fmt.Errorf("saved, but not every Shadowsocks tunnel runs with the new login: %w", err)
		}
	}

	if disable {
		ctx.Output.Success("SOCKS5 authentication disabled")
	} else {
		ctx.Output.Success(fmt.Sprintf("SOCKS5 authentication enabled (user: %s)", backend.Socks.User))
	}
	return nil
}

// updateProxyUsers gives the tunnels that connect out through the SOCKS proxy
// its current login, and restarts the running ones.
func updateProxyUsers(cfg *config.Config, socks *config.BackendConfig) error {
	var errs []error
	var restarted []string
	for i := range cfg.Tunnels {
		t := &cfg.Tunnels[i]
		if b := cfg.GetBackendByTag(t.Backend); b == nil || !b.BlocksPrivate() {
			continue
		}
		err := transport.UpdateOutboundProxy(t, socks)
		if name := router.GetServiceName(t.Tag); err == nil && service.IsServiceRunning(name) {
			restarted = append(restarted, name)
			err = service.RestartService(name)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("tunnel '%s': %w", t.Tag, err))
		}
	}
	return errors.Join(append(errs, checkTunnels(cfg, restarted))...)
}
