package actions

import (
	"errors"
	"fmt"
	"net"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/transport"
)

func init() {
	// Register backend parent action (submenu)
	Register(&Action{
		ID:                ActionBackend,
		Use:               "backend",
		Short:             "Manage backends",
		Long:              "Manage backend services (socks, ssh, shadowsocks, custom)",
		MenuLabel:         "Backends",
		IsSubmenu:         true,
		RequiresInstalled: true,
	})

	// Register backend.list action
	Register(&Action{
		ID:                ActionBackendList,
		Parent:            ActionBackend,
		Use:               "list",
		Short:             "List all backends",
		Long:              "List all configured backend services",
		MenuLabel:         "List",
		RequiresRoot:      true,
		RequiresInstalled: false,
	})

	// Register backend.available action
	Register(&Action{
		ID:                ActionBackendAvailable,
		Parent:            ActionBackend,
		Use:               "available",
		Short:             "Show available backend types",
		Long:              "Show all available backend types and their installation status",
		MenuLabel:         "Available Types",
		RequiresRoot:      true,
		RequiresInstalled: false,
	})

	// Register backend.status action
	Register(&Action{
		ID:                ActionBackendStatus,
		Parent:            ActionBackend,
		Use:               "status",
		Short:             "Show backend status",
		Long:              "Show status and configuration for a backend",
		MenuLabel:         "Status",
		RequiresRoot:      true,
		RequiresInstalled: false,
		Args: &ArgsSpec{
			Name:        "tag",
			Description: "Backend tag",
			Required:    true,
			PickerFunc:  BackendPicker,
			Resolve:     (*config.Config).ResolveBackendTag,
		},
	})

	// Register backend.add action
	// Inputs are ordered for interactive flow: type → tag → type-specific fields
	Register(&Action{
		ID:                ActionBackendAdd,
		Exclusive:         true,
		Parent:            ActionBackend,
		Use:               "add",
		Short:             "Add a new backend",
		Long:              "Add a new backend service",
		MenuLabel:         "Add",
		RequiresRoot:      true,
		RequiresInstalled: false,
		Inputs: []InputField{
			{
				Name:        "type",
				Label:       "Backend Type",
				Type:        InputTypeSelect,
				Required:    true,
				Options:     BackendTypeOptions(), // backend add says which cannot be used here
				OptionsFunc: availableBackendTypeOptions,
				Description: "Type of backend service",
			},
			{
				Name:        "tag",
				Label:       "Tag",
				ShortFlag:   't',
				Type:        InputTypeText,
				Description: "Unique identifier for this backend (generated if omitted)",
				DefaultFunc: func(ctx *Context) string {
					cfg, err := config.Load()
					if err != nil {
						return router.GenerateName()
					}
					return router.GenerateUniqueBackendTag(cfg.Backends)
				},
				MenuCheck: func(ctx *Context, v string) error {
					v = router.NormalizeTag(v)
					if err := router.ValidateTag(v); err != nil {
						return err
					}
					if ctx.Config != nil && ctx.Config.BackendTagTaken(v) != "" {
						return fmt.Errorf("backend '%s' already exists", v)
					}
					return nil
				},
			},
			{
				Name:        "address",
				Label:       "Address",
				ShortFlag:   'a',
				Type:        InputTypeText,
				Required:    true,
				Description: "Custom backend address (host:port)",
				MenuCheck: func(_ *Context, v string) error {
					if _, _, err := net.SplitHostPort(v); err != nil {
						return errors.New("must be a host and a port, such as 127.0.0.1:8080")
					}
					return config.ValidateHostPort(v)
				},
				ShowIf: func(ctx *Context) bool {
					return ctx.GetString("type") == string(config.BackendCustom)
				},
			},
			{
				Name:        "password",
				Label:       "Password",
				ShortFlag:   'p',
				Type:        InputTypePassword,
				Description: "Shadowsocks password (auto-generated if empty)",
				ShowIf: func(ctx *Context) bool {
					return ctx.GetString("type") == string(config.BackendShadowsocks)
				},
			},
			{
				Name:        "method",
				Label:       "Encryption Method",
				ShortFlag:   'm',
				Type:        InputTypeSelect,
				Options:     EncryptionMethodOptions(),
				Description: "Shadowsocks encryption method",
				ShowIf: func(ctx *Context) bool {
					return ctx.GetString("type") == string(config.BackendShadowsocks)
				},
			},
		},
	})

	// Register backend.auth action
	Register(&Action{
		ID:                ActionBackendAuth,
		Exclusive:         true,
		Parent:            ActionBackend,
		Use:               "auth",
		Short:             "Configure SOCKS5 authentication",
		Long:              "Enable, disable, or change SOCKS5 proxy authentication credentials",
		MenuLabel:         "Authentication",
		RequiresRoot:      true,
		RequiresInstalled: false,
		Args: &ArgsSpec{
			Name:        "tag",
			Description: "Backend tag",
			Required:    true,
			PickerFunc:  SocksBackendPicker,
			Resolve:     (*config.Config).ResolveBackendTag,
		},
		Inputs: []InputField{
			{
				Name:        "disable",
				Label:       "Disable authentication",
				Type:        InputTypeBool,
				Description: "Disable SOCKS5 authentication",
			},
			{
				Name:        "user",
				Label:       "Username",
				ShortFlag:   'u',
				Type:        InputTypeText,
				Description: "SOCKS5 username",
				Exact:       true,
				DefaultFunc: func(ctx *Context) string {
					if ctx.Config != nil {
						if b := ctx.Config.GetBackendByTag(ctx.GetString("tag")); b != nil && b.Socks != nil {
							return b.Socks.User
						}
					}
					return ""
				},
				MenuCheck: func(_ *Context, v string) error { return config.CheckSocksLogin("username", v) },
				ShowIf: func(ctx *Context) bool {
					return !ctx.GetBool("disable")
				},
			},
			{
				Name:        "password",
				Label:       "Password",
				ShortFlag:   'p',
				Type:        InputTypePassword,
				Description: "SOCKS5 password",
				MenuCheck:   func(_ *Context, v string) error { return config.CheckSocksLogin("password", v) },
				ShowIf: func(ctx *Context) bool {
					return !ctx.GetBool("disable")
				},
			},
		},
		MenuConfirm: func(ctx *Context) *ConfirmConfig {
			if !ctx.GetBool("disable") {
				return nil
			}
			tag := ctx.GetString("tag")
			question := &ConfirmConfig{Message: fmt.Sprintf("Turn off authentication for '%s'?", tag), DefaultNo: true,
				Description: "The user and password are deleted. Everyone who can use a tunnel to this backend then gets in without them." + domainIsEnough(ctx.Config)}
			if tag != config.BuiltinSocksTag {
				question.Description = "dnstm forgets the user and password and leaves them out of shared URLs. The proxy itself does not change."
			}
			return question
		},
	})

	// Register backend.remove action
	Register(&Action{
		ID:                ActionBackendRemove,
		Exclusive:         true,
		Parent:            ActionBackend,
		Use:               "remove",
		Short:             "Remove a backend",
		Long:              "Remove a backend (fails if in use by tunnels)",
		MenuLabel:         "Remove",
		RequiresRoot:      true,
		RequiresInstalled: false,
		Args: &ArgsSpec{
			Name:        "tag",
			Description: "Backend tag",
			Required:    true,
			PickerFunc:  BackendPicker,
			Resolve:     (*config.Config).ResolveBackendTag,
		},
		Confirm: &ConfirmConfig{
			Message:   "Remove backend?",
			DefaultNo: true,
			ForceFlag: "force",
			Check: func(ctx *Context) error {
				if ctx.Config == nil {
					return nil
				}
				return CheckBackendRemovable(ctx.Config, ctx.GetString("tag"))
			},
		},
	})
}

// BackendPicker provides interactive backend selection.
func BackendPicker(ctx *Context) (string, error) {
	cfg, err := config.Load()
	if err != nil {
		return "", err
	}

	if len(cfg.Backends) == 0 {
		return "", fmt.Errorf("no backends configured")
	}

	var options []SelectOption
	for _, b := range cfg.Backends {
		typeName := config.GetBackendTypeDisplayName(b.Type)
		label := fmt.Sprintf("%s (%s)", b.Tag, typeName)
		if b.IsBuiltIn() {
			label += " [built-in]"
		}
		options = append(options, SelectOption{
			Label: label,
			Value: b.Tag,
		})
	}

	ctx.Set("_picker_options", options)
	return "", nil
}

// SocksBackendPicker provides interactive selection filtered to SOCKS backends only.
func SocksBackendPicker(ctx *Context) (string, error) {
	cfg, err := config.Load()
	if err != nil {
		return "", err
	}

	var options []SelectOption
	for _, b := range cfg.Backends {
		if b.Type != config.BackendSOCKS {
			continue
		}
		label := fmt.Sprintf("%s (SOCKS5)", b.Tag)
		options = append(options, SelectOption{
			Label: label,
			Value: b.Tag,
		})
	}

	if len(options) == 0 {
		return "", fmt.Errorf("no SOCKS backends configured")
	}

	ctx.Set("_picker_options", options)
	return "", nil
}

// BackendTypeOptions returns the available backend type options for adding new backends.
// Note: SOCKS and SSH are built-in backends and cannot be added manually.
func BackendTypeOptions() []SelectOption {
	return []SelectOption{
		{
			Label: "Shadowsocks (SIP003)",
			Value: string(config.BackendShadowsocks),
		},
		{
			Label: "Custom",
			Value: string(config.BackendCustom),
		},
	}
}

// availableBackendTypeOptions returns the backend types usable on this
// platform, for the menu.
func availableBackendTypeOptions(*Context) []SelectOption {
	var options []SelectOption
	for _, o := range BackendTypeOptions() {
		if transport.BackendAvailable(config.BackendType(o.Value)) == nil {
			options = append(options, o)
		}
	}
	return options
}

// SetBackendHandler sets the handler for a backend action.
func SetBackendHandler(actionID string, handler Handler) {
	SetHandler(actionID, handler)
}

// CheckBackendRemovable reports why the backend tag cannot be removed: it
// does not exist, is built in, or tunnels use it.
func CheckBackendRemovable(cfg *config.Config, tag string) error {
	backend := cfg.GetBackendByTag(tag)
	if backend == nil {
		return BackendNotFoundError(tag)
	}
	if backend.IsBuiltIn() {
		return fmt.Errorf("cannot remove built-in backend '%s'", tag)
	}
	if using := cfg.GetTunnelsUsingBackend(tag); len(using) > 0 && backend.Type == config.BackendReverse {
		return NewActionError(fmt.Sprintf("backend '%s' belongs to the reverse tunnel '%s'", tag, using[0].Tag),
			fmt.Sprintf("To remove both: 'dnstm reverse remove -t %s --force'", using[0].Tag))
	} else if len(using) > 0 {
		var tags []string
		for _, t := range using {
			tags = append(tags, t.Tag)
		}
		return BackendInUseError(tag, tags)
	}
	return nil
}

// NoLoginWarning says who can use the SOCKS proxy of backend tag once it needs
// no login, or returns "" for a proxy that dnstm does not run.
func NoLoginWarning(cfg *config.Config, tag string) string {
	if tag != config.BuiltinSocksTag {
		return ""
	}
	return "Everyone who can use a tunnel to this backend now gets in without a user and password." + domainIsEnough(cfg)
}

// domainIsEnough is the sentence to add if a Slipstream tunnel leads to the
// built-in SOCKS proxy: its clients need no key, unlike those of the others.
func domainIsEnough(cfg *config.Config) string {
	if cfg != nil {
		for _, t := range cfg.GetTunnelsUsingBackend(config.BuiltinSocksTag) {
			if t.Transport == config.TransportSlipstream {
				return " With Slipstream, knowing the domain is enough."
			}
		}
	}
	return ""
}
