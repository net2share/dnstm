package actions

import (
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/system"
	"github.com/net2share/dnstm/internal/transport"
	"github.com/net2share/go-corelib/tui"
)

func init() {
	// Register tunnel parent action (submenu)
	Register(&Action{
		ID:                ActionTunnel,
		Use:               "tunnel",
		Short:             "Manage tunnels",
		Long:              "Manage DNS tunnel deployments",
		MenuLabel:         "Tunnels",
		IsSubmenu:         true,
		RequiresInstalled: true,
	})

	// Register tunnel.list action
	Register(&Action{
		ID:                ActionTunnelList,
		Parent:            ActionTunnel,
		Use:               "list",
		Short:             "List all tunnels",
		Long:              "List all configured DNS tunnels",
		MenuLabel:         "List",
		RequiresRoot:      true,
		RequiresInstalled: false,
	})

	// Register tunnel.status action
	Register(&Action{
		ID:                ActionTunnelStatus,
		Parent:            ActionTunnel,
		Use:               "status",
		Short:             "Show tunnel status",
		Long:              "Show status and configuration for a tunnel",
		MenuLabel:         "Status",
		RequiresRoot:      true,
		RequiresInstalled: false,
		Args: &ArgsSpec{
			Name:        "tag",
			Description: "Tunnel tag",
			Required:    true,
			PickerFunc:  TunnelPicker,
			Resolve:     (*config.Config).ResolveTunnelTag,
		},
	})

	// Register tunnel.logs action
	Register(&Action{
		ID:                ActionTunnelLogs,
		Parent:            ActionTunnel,
		Use:               "logs",
		Short:             "Show tunnel logs",
		Long:              "Show recent logs from a tunnel",
		MenuLabel:         "Logs",
		RequiresRoot:      true,
		RequiresInstalled: false,
		Args: &ArgsSpec{
			Name:        "tag",
			Description: "Tunnel tag",
			Required:    true,
			PickerFunc:  TunnelPicker,
			Resolve:     (*config.Config).ResolveTunnelTag,
		},
		Inputs: []InputField{
			{
				Name:      "lines",
				Label:     "Number of lines",
				ShortFlag: 'n',
				Type:      InputTypeNumber,
				Default:   "50",
			},
		},
	})

	// Register tunnel.start action
	Register(&Action{
		ID:                ActionTunnelStart,
		Exclusive:         true,
		Parent:            ActionTunnel,
		Use:               "start",
		Short:             "Start a tunnel (enables and starts)",
		Long:              "Enable and start a tunnel, or restart it if it is already running. dnstm then checks that it stays running.",
		MenuLabel:         "Start",
		RequiresRoot:      true,
		RequiresInstalled: true,
		Args: &ArgsSpec{
			Name:        "tag",
			Description: "Tunnel tag",
			Required:    true,
			PickerFunc:  TunnelPicker,
			Resolve:     (*config.Config).ResolveTunnelTag,
		},
	})

	// Register tunnel.stop action
	Register(&Action{
		ID:                ActionTunnelStop,
		Exclusive:         true,
		Parent:            ActionTunnel,
		Use:               "stop",
		Short:             "Stop a tunnel (stops and disables)",
		Long:              "Stop and disable a tunnel",
		MenuLabel:         "Stop",
		RequiresRoot:      true,
		RequiresInstalled: false,
		Args: &ArgsSpec{
			Name:        "tag",
			Description: "Tunnel tag",
			Required:    true,
			PickerFunc:  TunnelPicker,
			Resolve:     (*config.Config).ResolveTunnelTag,
		},
	})

	// Register tunnel.restart action
	Register(&Action{
		ID:                ActionTunnelRestart,
		Exclusive:         true,
		Parent:            ActionTunnel,
		Use:               "restart",
		Short:             "Restart a tunnel",
		Long:              "Restart a tunnel",
		MenuLabel:         "Restart",
		RequiresRoot:      true,
		RequiresInstalled: true,
		Args: &ArgsSpec{
			Name:        "tag",
			Description: "Tunnel tag",
			Required:    true,
			PickerFunc:  TunnelPicker,
			Resolve:     (*config.Config).ResolveTunnelTag,
		},
	})

	// Register tunnel.remove action
	Register(&Action{
		ID:                ActionTunnelRemove,
		Exclusive:         true,
		Parent:            ActionTunnel,
		Use:               "remove",
		Short:             "Remove a tunnel",
		Long:              "Remove a tunnel and its configuration",
		MenuLabel:         "Remove",
		RequiresRoot:      true,
		RequiresInstalled: false,
		Args: &ArgsSpec{
			Name:        "tag",
			Description: "Tunnel tag",
			Required:    true,
			PickerFunc:  TunnelPicker,
			Resolve:     (*config.Config).ResolveTunnelTag,
		},
		Confirm: &ConfirmConfig{
			Message: "Remove tunnel?",
			Description: "This also deletes the key or certificate in the tunnel's folder. " +
				"Clients that check it cannot use a new tunnel.",
			DescriptionFunc: describeTunnelRemove,
			DefaultNo:       true,
			ForceFlag:       "force",
			Check: func(ctx *Context) error {
				if ctx.Config == nil {
					return nil
				}
				return CheckTunnelExists(ctx.Config, ctx.GetString("tag"))
			},
		},
	})

	// Register tunnel.share action
	Register(&Action{
		ID:                ActionTunnelShare,
		Parent:            ActionTunnel,
		Use:               "share",
		Short:             "Generate a shareable client config URL",
		Long:              "Generate a dnst:// URL containing all client-needed connection info",
		MenuLabel:         "Share",
		RequiresRoot:      true,
		RequiresInstalled: false,
		Args: &ArgsSpec{
			Name:        "tag",
			Description: "Tunnel tag",
			Required:    true,
			PickerFunc:  TunnelPicker,
			Resolve:     (*config.Config).ResolveTunnelTag,
		},
		Inputs: []InputField{
			{
				Name:        "user",
				Label:       "SSH User",
				Type:        InputTypeText,
				Description: "SSH username for client connection",
				MenuCheck: func(_ *Context, v string) error {
					if v == "" {
						return errors.New("SSH user is required")
					}
					if !system.UserExists(v) {
						return fmt.Errorf("there is no user '%s' on this server; SSH Tunnel Users in the main menu creates one", v)
					}
					return nil
				},
				ShowIf: tunnelHasSSHBackend,
			},
			{
				Name:        "password",
				Label:       "Password",
				Type:        InputTypePassword,
				Description: "SSH password for client connection",
				DescriptionFunc: func(*Context) string {
					return "SSH password for client connection; leave empty to use a key"
				},
				ShowIf: tunnelHasSSHBackend,
			},
			{
				Name:        "key",
				Label:       "SSH Private Key",
				Type:        InputTypeText,
				Description: "Path to SSH private key for authentication",
				DescriptionFunc: func(*Context) string {
					return "Path to SSH private key for authentication; leave empty to use only the password"
				},
				MenuCheck: func(ctx *Context, v string) error {
					if v == "" {
						if ctx.GetString("password") == "" {
							return errors.New("no password was given, so a key is needed")
						}
						return nil
					}
					if info, err := os.Stat(v); err != nil {
						return fmt.Errorf("cannot read the file %s", v)
					} else if info.IsDir() {
						return fmt.Errorf("%s is a directory, not a key", v)
					}
					return nil
				},
				ShowIf: tunnelHasSSHBackend,
			},
			{
				Name:        "no-cert",
				Label:       "Skip Certificate",
				Type:        InputTypeBool,
				Description: "Skip embedding certificate for Slipstream tunnels",
			},
			{
				Name:        "readable",
				Label:       "Readable URL",
				Type:        InputTypeBool,
				Description: "Print the human-readable URL form instead of the base64 one",
			}, // the menu shows both forms
		},
	})

	// Register tunnel.add action
	Register(&Action{
		ID:                ActionTunnelAdd,
		Exclusive:         true,
		Parent:            ActionTunnel,
		Use:               "add",
		Short:             "Add a new tunnel",
		Long:              "Add a new DNS tunnel. --transport, --backend and --domain are required; the menu asks for them",
		MenuLabel:         "Add",
		RequiresRoot:      true,
		RequiresInstalled: true,
		Inputs: []InputField{
			{
				Name:        "tag",
				Label:       "Tag",
				ShortFlag:   't',
				Type:        InputTypeText,
				Description: "Tunnel tag (auto-generated if omitted)",
				ShowIf:      func(ctx *Context) bool { return !ctx.IsInteractive },
			},
			{
				Name:        "transport",
				Label:       "Transport (vaydns, dnstt, slipstream)",
				Type:        InputTypeSelect,
				Required:    true,
				Options:     allTransportOptions(), // tunnel add says which have no build here
				Description: "Transport protocol (vaydns, dnstt, slipstream)",
				ShowIf:      func(ctx *Context) bool { return !ctx.IsInteractive },
			},
			{
				Name:        "backend",
				Label:       "Backend",
				ShortFlag:   'b',
				Type:        InputTypeSelect,
				Required:    true,
				OptionsFunc: BackendOptions,
				DescriptionFunc: func(ctx *Context) string {
					transport := config.TransportType(ctx.GetString("transport"))
					if transport == config.TransportSlipstream {
						cfg, err := config.Load()
						if err == nil {
							hasShadowsocks := false
							for _, b := range cfg.Backends {
								if b.Type == config.BackendShadowsocks {
									hasShadowsocks = true
									break
								}
							}
							if !hasShadowsocks {
								return tui.WarnStyle.Render("⚠ No Shadowsocks backend configured. For best performance with Slipstream, add one via Backends → Add")
							}
						}
						return "Shadowsocks recommended for Slipstream"
					}
					return "The backend to forward traffic to"
				},
				ShowIf: func(ctx *Context) bool { return !ctx.IsInteractive },
			},
			{
				Name:        "domain",
				Label:       "Domain",
				ShortFlag:   'd',
				Type:        InputTypeText,
				Required:    true,
				Description: "Domain whose NS record points to this server. With VayDNS, one of at most 14 characters can also work in networks that let only short names through. With Slipstream, it can have at most 33 characters. If there are other tunnels, use a different registered domain than theirs",
				ShowIf:      func(ctx *Context) bool { return !ctx.IsInteractive },
			},
			{
				Name:        "port",
				Label:       "Port",
				ShortFlag:   'p',
				Type:        InputTypeNumber,
				Description: "Local port the tunnel listens on in multi mode (assigned if omitted)",
				DefaultFunc: func(ctx *Context) string {
					cfg, err := config.Load()
					if err != nil {
						return fmt.Sprintf("%d", config.DefaultPortStart)
					}
					port := cfg.AllocateNextPort()
					if port == 0 {
						return fmt.Sprintf("%d", config.DefaultPortStart)
					}
					return fmt.Sprintf("%d", port)
				},
				ShowIf: func(ctx *Context) bool { return !ctx.IsInteractive },
			},
			{
				Name:        "mtu",
				Label:       "MTU for DNSTT and VayDNS",
				Type:        InputTypeNumber,
				Description: fmt.Sprintf("DNSTT and VayDNS: MTU (512-1400; at least %d with --record-type a)", config.MinMTURecordTypeA),
				Default:     strconv.Itoa(config.DefaultMTU),
				ShowIf:      func(ctx *Context) bool { return !ctx.IsInteractive },
			},
			{
				Name:        "dnstt-compat",
				Label:       "DNSTT wire compatibility (VayDNS)",
				Type:        InputTypeBool,
				Description: "VayDNS: deprecated, goes away with VayDNS 0.5: accept clients using dnstt-client. Use --transport dnstt instead",
				ShowIf: func(ctx *Context) bool {
					return !ctx.IsInteractive && config.TransportType(ctx.GetString("transport")) == config.TransportVayDNS
				},
			},
			{
				Name:        "clientid-size",
				Label:       "VayDNS client ID size (bytes)",
				Type:        InputTypeNumber,
				Description: "VayDNS: deprecated, goes away with VayDNS 0.5: client ID size in bytes that every client must use (default: 2 or 4, as the client likes; the same with 2). Cannot be used with --dnstt-compat",
				ShowIf: func(ctx *Context) bool {
					return !ctx.IsInteractive && config.TransportType(ctx.GetString("transport")) == config.TransportVayDNS
				},
			},
			{
				Name:        "idle-timeout",
				Label:       "VayDNS idle timeout",
				Type:        InputTypeText,
				Description: "VayDNS: session idle timeout (e.g. 10s, 2m). Default: 10s (2m with --dnstt-compat)",
				ShowIf: func(ctx *Context) bool {
					return !ctx.IsInteractive && config.TransportType(ctx.GetString("transport")) == config.TransportVayDNS
				},
			},
			{
				Name:        "keepalive",
				Label:       "VayDNS keepalive interval",
				Type:        InputTypeText,
				Description: "VayDNS: keepalive ping interval (e.g. 2s). Must be less than idle timeout. Default: 2s (10s with --dnstt-compat)",
				ShowIf: func(ctx *Context) bool {
					return !ctx.IsInteractive && config.TransportType(ctx.GetString("transport")) == config.TransportVayDNS
				},
			},
			{
				Name:        "fallback",
				Label:       "VayDNS fallback address",
				Type:        InputTypeText,
				Description: "VayDNS: UDP endpoint for non-DNS packets (e.g. 127.0.0.1:8888)",
				ShowIf: func(ctx *Context) bool {
					return !ctx.IsInteractive && config.TransportType(ctx.GetString("transport")) == config.TransportVayDNS
				},
			},
			{
				Name:        "queue-size",
				Label:       "VayDNS queue size",
				Type:        InputTypeNumber,
				Description: "VayDNS: deprecated, goes away with VayDNS 0.5, leave it out: packet queue size (default 512). Must be at least 32; below 256, fast downloads get much slower; above 131071, set --kcp-window-size too",
				ShowIf: func(ctx *Context) bool {
					return !ctx.IsInteractive && config.TransportType(ctx.GetString("transport")) == config.TransportVayDNS
				},
			},
			{
				Name:        "kcp-window-size",
				Label:       "VayDNS KCP window size",
				Type:        InputTypeNumber,
				Description: "VayDNS: deprecated, goes away with VayDNS 0.5, leave it out: KCP send/receive window in packets (default: queue-size/2). Must be <= queue-size and at most 65535. Below 128, fast downloads get much slower",
				ShowIf: func(ctx *Context) bool {
					return !ctx.IsInteractive && config.TransportType(ctx.GetString("transport")) == config.TransportVayDNS
				},
			},
			{
				Name:        "queue-overflow",
				Label:       "VayDNS queue overflow mode (drop, block)",
				Type:        InputTypeText,
				Description: "VayDNS: deprecated, goes away with VayDNS 0.5, leave it out: queue overflow mode (drop, block). Default: drop",
				ShowIf: func(ctx *Context) bool {
					return !ctx.IsInteractive && config.TransportType(ctx.GetString("transport")) == config.TransportVayDNS
				},
			},
			{
				Name:        "log-level",
				Label:       "VayDNS log level (debug, info, warning, error)",
				Type:        InputTypeText,
				Description: "VayDNS: log level (debug, info, warning, error). Default: info",
				ShowIf: func(ctx *Context) bool {
					return !ctx.IsInteractive && config.TransportType(ctx.GetString("transport")) == config.TransportVayDNS
				},
			},
			{
				Name:        "record-type",
				Label:       "VayDNS record type (txt, cname, a, aaaa, mx, ns, srv)",
				Type:        InputTypeText,
				Description: "VayDNS: DNS record type that share links give to clients (txt, cname, a, aaaa, mx, ns, srv). With a, the server answers only this one, otherwise all. Default: txt. Cannot use non-txt with --dnstt-compat",
				ShowIf: func(ctx *Context) bool {
					return !ctx.IsInteractive && config.TransportType(ctx.GetString("transport")) == config.TransportVayDNS
				},
			},
		},
	})

}

// TunnelPicker provides interactive tunnel selection.
func TunnelPicker(ctx *Context) (string, error) {
	cfg, err := config.Load()
	if err != nil {
		return "", err
	}

	if len(cfg.Tunnels) == 0 {
		return "", NoTunnelsError()
	}

	states := router.TunnelStates(cfg)
	var options []SelectOption
	for _, t := range cfg.Tunnels {
		status := StateSymbol(states[t.Tag])
		transportName := config.GetTransportTypeDisplayName(t.Transport)
		label := fmt.Sprintf("%s %s (%s → %s)", status, t.Tag, transportName, t.Backend)
		options = append(options, SelectOption{
			Label: label,
			Value: t.Tag,
		})
	}

	ctx.Set("_picker_options", options)
	return "", nil
}

// TransportOptions returns the transports this platform has builds for.
func TransportOptions() []SelectOption {
	var options []SelectOption
	for _, o := range allTransportOptions() {
		if transport.Available(config.TransportType(o.Value)) == nil {
			options = append(options, o)
		}
	}
	return options
}

func allTransportOptions() []SelectOption {
	return []SelectOption{
		{
			Label: "VayDNS",
			Value: string(config.TransportVayDNS),
		},
		{
			Label: "Slipstream",
			Value: string(config.TransportSlipstream),
		},
		{
			Label: "DNSTT",
			Value: string(config.TransportDNSTT),
		},
	}
}

// BackendOptions returns backend options based on context.
func BackendOptions(ctx *Context) []SelectOption {
	cfg, err := config.Load()
	if err != nil {
		return nil
	}

	transport := config.TransportType(ctx.GetString("transport"))
	var options []SelectOption

	for _, b := range cfg.Backends {
		if transport != "" && config.CheckTransportBackend(transport, b.Type) != nil {
			continue
		}

		typeName := config.GetBackendTypeDisplayName(b.Type)
		label := fmt.Sprintf("%s (%s)", b.Tag, typeName)

		// Mark recommended backend
		recommended := false
		if transport == config.TransportSlipstream && b.Type == config.BackendShadowsocks {
			recommended = true
		} else if transport == config.TransportDNSTT && b.Type == config.BackendSOCKS {
			recommended = true
		}

		options = append(options, SelectOption{
			Label:       label,
			Value:       b.Tag,
			Recommended: recommended,
		})
	}

	return options
}

// SetTunnelHandler sets the handler for a tunnel action.
func SetTunnelHandler(actionID string, handler Handler) {
	SetHandler(actionID, handler)
}

// NoTunnelsError returns an error indicating no tunnels exist.
func NoTunnelsError() error {
	return fmt.Errorf("no tunnels configured")
}

// tunnelHasSSHBackend checks if the selected tunnel uses an SSH backend.
func tunnelHasSSHBackend(ctx *Context) bool {
	tag := ctx.GetString("tag")
	if tag == "" || ctx.Config == nil {
		return false
	}
	tunnel := ctx.Config.GetTunnelByTag(tag)
	if tunnel == nil {
		return false
	}
	backend := ctx.Config.GetBackendByTag(tunnel.Backend)
	if backend == nil {
		return false
	}
	return backend.Type == config.BackendSSH
}

// CheckTunnelExists reports a tunnel tag that is not in cfg.
func CheckTunnelExists(cfg *config.Config, tag string) error {
	if cfg.GetTunnelByTag(tag) == nil {
		return TunnelNotFoundError(tag)
	}
	return nil
}
