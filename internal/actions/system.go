package actions

func init() {
	// Register uninstall action
	Register(&Action{
		ID:           ActionUninstall,
		Exclusive:    true,
		Use:          "uninstall",
		Short:        "Completely uninstall dnstm",
		Long:         "Remove all dnstm components from the system.\n\nThis will:\n  - Stop and remove all tunnel services\n  - Stop and remove DNS router service\n  - Stop and remove the SOCKS proxy service\n  - Remove all configuration in /etc/dnstm\n  - Remove dnstm user\n  - Remove transport binaries (dnstt-server, slipstream-server, ssserver, vaydns-server, sshtun-user, and vaydns-client if dnstm installed it)\n  - Remove firewall rules\n\nNote: The dnstm binary itself is kept for easy reinstallation.",
		MenuLabel:    "Uninstall",
		RequiresRoot: true,
		Confirm: &ConfirmConfig{
			Message: "Uninstall dnstm?",
			Description: "This deletes all tunnels, the keys in /etc/dnstm and all backends. " +
				"SSH tunnel users stay: to delete them too, use SSH Tunnel Users (dnstm ssh-users) first.",
			DefaultNo: true,
			ForceFlag: "force",
		},
	})

	// Register install action
	Register(&Action{
		ID:           ActionInstall,
		Exclusive:    true,
		Use:          "install",
		Short:        "Install transport binaries and configure system",
		Long:         "Install all transport binaries and configure the system for DNS tunneling.\n\nThis will:\n  - Create dnstm system user\n  - Initialize router configuration and directories\n  - Set operating mode (single for a new install; a reinstall keeps its mode)\n  - Create DNS router service\n  - Download and install transport binaries\n  - Configure firewall rules (port 53 UDP/TCP)\n\nOptionally use --mode to set the operating mode (on a reinstall, a different mode is switched to):\n  single  Single-tunnel mode (default) - one tunnel at a time\n  multi   Multi-tunnel mode - multiple tunnels with DNS router\n\nA reinstall (--force) keeps the binaries that are there. Add --redownload to replace them, for example when one is broken.",
		MenuLabel:    "Install",
		RequiresRoot: true,
		Inputs: []InputField{
			{
				Name:      "force",
				Label:     "Reinstall over an existing install, keeping the binaries that are there",
				Type:      InputTypeBool,
				ShortFlag: 'f',
			},
			{
				Name:        "redownload",
				Label:       "Download the binaries again",
				Type:        InputTypeBool,
				Description: "Download every binary again, replacing broken or custom ones, and restart the running tunnels",
			},
			{
				Name:      "mode",
				Label:     "Operating mode (default single; a reinstall keeps the current mode)",
				ShortFlag: 'm',
				Type:      InputTypeSelect,
				Options:   OperatingModeOptions(),
				// Skip mode selection in interactive mode - defaults to single,
				// user will be prompted to switch to multi when adding second tunnel
				ShowIf: func(ctx *Context) bool { return !ctx.IsInteractive },
			},
		},
	})

	// Register ssh-users action (TUI-only, hidden from CLI help)
	Register(&Action{
		ID:           ActionSSHUsers,
		Use:          "ssh-users",
		Short:        "Manage SSH tunnel users",
		Long:         "Launch sshtun-user for managing SSH tunnel users and hardening",
		MenuLabel:    "SSH Tunnel Users",
		Hidden:       true,
		RequiresRoot: true,
		// It needs only sshtun-user, which its handler checks.
		RequiresInstalled: false,
	})

	// Register update action
	Register(&Action{
		ID:                ActionUpdate,
		Exclusive:         true,
		Use:               "update",
		Short:             "Check for and install updates",
		Long:              "Check for available updates to dnstm and transport binaries.\n\nThis will:\n  - Check for a newer version of dnstm\n  - Check for updates to dnstt-server, slipstream-server, ssserver, sshtun-user, vaydns-server (and vaydns-client, where a reverse tunnel needs it)\n  - Download and verify new versions, replacing each binary in place\n  - Restart the services that use an updated binary and run or keep failing (the DNS router, SOCKS proxy and reverse tunnels after a dnstm update)\n  - Keep the old binary, or put it back, if a running tunnel does not work with the new one",
		MenuLabel:         "Update",
		RequiresRoot:      true,
		RequiresInstalled: false,
		Inputs: []InputField{
			{
				Name:      "force",
				Label:     "Install the updates (without it, only list them)",
				Type:      InputTypeBool,
				ShortFlag: 'f',
			},
			{
				Name:  "self",
				Label: "Only update dnstm (not with --binaries)",
				Type:  InputTypeBool,
			},
			{
				Name:  "binaries",
				Label: "Only update transport binaries (not with --self)",
				Type:  InputTypeBool,
			},
			{
				Name:  "check",
				Label: "Check for updates without installing",
				Type:  InputTypeBool,
			},
		},
	})
}

// SetSystemHandler sets the handler for a system action.
func SetSystemHandler(actionID string, handler Handler) {
	SetHandler(actionID, handler)
}
