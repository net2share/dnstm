package actions

import (
	"fmt"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/router"
)

func init() {
	// Register router parent action (submenu)
	Register(&Action{
		ID:                ActionRouter,
		Use:               "router",
		Short:             "Manage DNS tunnel router",
		Long:              "Manage the multi-transport DNS router",
		MenuLabel:         "Router",
		IsSubmenu:         true,
		RequiresInstalled: true,
	})

	// Register router.status action
	Register(&Action{
		ID:                ActionRouterStatus,
		Parent:            ActionRouter,
		Use:               "status",
		Short:             "Show router status",
		Long:              "Show the status of the router, DNS router, and all tunnels",
		MenuLabel:         "Status",
		RequiresRoot:      true,
		RequiresInstalled: false,
	})

	// Register router.start action
	Register(&Action{
		ID:                ActionRouterStart,
		Exclusive:         true,
		Parent:            ActionRouter,
		Use:               "start",
		Short:             "Start the router",
		Long:              "Start or restart tunnels based on current mode.\n\nIf already running, restarts to pick up any configuration changes.\n\nIn single-tunnel mode: starts the active tunnel.\nIn multi-tunnel mode: starts DNS router and all enabled tunnels.",
		MenuLabel:         "Start/Restart",
		RequiresRoot:      true,
		RequiresInstalled: true,
	})

	// Register router.stop action
	Register(&Action{
		ID:                ActionRouterStop,
		Exclusive:         true,
		Parent:            ActionRouter,
		Use:               "stop",
		Short:             "Stop the router",
		Long:              "Stop tunnels based on current mode.\n\nIn single-tunnel mode: stops the active tunnel.\nIn multi-tunnel mode: stops DNS router and all tunnels.",
		MenuLabel:         "Stop",
		RequiresRoot:      true,
		RequiresInstalled: false,
		MenuConfirm:       confirmStop,
	})

	// Register router.restart action
	Register(&Action{
		ID:                ActionRouterRestart,
		Exclusive:         true,
		Parent:            ActionRouter,
		Use:               "restart",
		Short:             "Restart the router",
		Long:              "Restart all tunnels based on current mode.",
		MenuLabel:         "Restart",
		RequiresRoot:      true,
		RequiresInstalled: true,
	})

	// Register router.logs action
	Register(&Action{
		ID:                ActionRouterLogs,
		Parent:            ActionRouter,
		Use:               "logs",
		Short:             "Show router logs",
		Long:              "Show recent logs of the DNS router. It does not run in single mode: there, show those of the active tunnel.",
		MenuLabel:         "Logs",
		RequiresRoot:      true,
		RequiresInstalled: false,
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

	// Register router.mode action
	Register(&Action{
		ID:                ActionRouterMode,
		Exclusive:         true,
		Parent:            ActionRouter,
		Use:               "mode [single|multi]",
		Short:             "Show or set operating mode",
		Long:              "Show or set the operating mode of dnstm.\n\nModes:\n  single  Single-tunnel mode with direct port 53 binding\n  multi   Multi-tunnel mode with DNS router\n\nWithout arguments, shows the current mode.",
		MenuLabel:         "Mode",
		RequiresRoot:      true,
		RequiresInstalled: false,
		Inputs: []InputField{
			{
				Name:            "mode",
				Label:           "Operating Mode",
				Type:            InputTypeSelect,
				Required:        true,
				Description:     "Single: one tunnel at a time. Multi: all tunnels at once, each with its own domain.",
				OptionsFunc:     currentModeOptions,
				DefaultFunc:     currentMode,
				InteractiveOnly: true,
			},
		},
		MenuConfirm: confirmMode,
	})

	// Register router.switch action
	Register(&Action{
		ID:                ActionRouterSwitch,
		Exclusive:         true,
		Parent:            ActionRouter,
		Use:               "switch",
		Short:             "Switch active tunnel",
		Long:              "Switch the active tunnel in single-tunnel mode.\n\nUse --tag/-t to name the tunnel; in the menu, a picker lists them.\n\nThis command is only available in single-tunnel mode.\nUse 'dnstm router mode single' to switch to single-tunnel mode first.",
		MenuLabel:         "Switch Active",
		RequiresRoot:      true,
		RequiresInstalled: true,
		Args: &ArgsSpec{
			Name:        "tag",
			Description: "Tunnel tag to switch to",
			Required:    false,
			PickerFunc:  TunnelPicker,
			Resolve:     (*config.Config).ResolveTunnelTag,
		},
		ShowInMenu: func(ctx *Context) bool {
			// Only show in single mode
			return ctx.Config != nil && ctx.Config.IsSingleMode()
		},
	})
}

// SetRouterHandler sets the handler for a router action.
func SetRouterHandler(actionID string, handler Handler) {
	SetHandler(actionID, handler)
}

func currentMode(ctx *Context) string {
	if ctx.Config == nil {
		return ""
	}
	return ctx.Config.Route.Mode
}

func currentModeOptions(ctx *Context) []SelectOption {
	options := OperatingModeOptions()
	for i := range options {
		if options[i].Value == currentMode(ctx) {
			options[i].Label += " (current)"
		}
	}
	return options
}

// confirmMode says which tunnels a mode switch stops and starts.
func confirmMode(ctx *Context) *ConfirmConfig {
	mode := ctx.GetString("mode")
	if ctx.Config == nil || mode == currentMode(ctx) || len(ctx.Config.Tunnels) < 2 {
		return nil
	}
	if mode == "multi" {
		return &ConfirmConfig{Message: "Switch to multi mode?", DefaultNo: true,
			Check:       func(ctx *Context) error { return router.CheckMultiMode(ctx.Config) },
			Description: WithSharedDomains("Every tunnel starts, also those you stopped. Clients of the active one are disconnected for a moment.", ctx.Config.Tunnels)}
	}
	return &ConfirmConfig{Message: "Switch to single mode?", DefaultNo: true,
		Description: fmt.Sprintf("Only '%s' will run; its clients are disconnected for a moment. All other tunnels stop.", router.SingleModeTunnel(ctx.Config))}
}

// confirmStop says what Stop does beyond this moment.
func confirmStop(ctx *Context) *ConfirmConfig {
	if ctx.Config == nil || len(ctx.Config.Tunnels) == 0 {
		return nil
	}
	what := "Every tunnel stops"
	if ctx.Config.IsSingleMode() {
		if ctx.Config.Route.Active == "" {
			return nil
		}
		what = fmt.Sprintf("'%s' stops", ctx.Config.Route.Active)
	}
	return &ConfirmConfig{Message: "Stop the router?", DefaultNo: true,
		Description: what + " and stays off, also after a reboot. If you are connected through a tunnel, you lose this connection."}
}
