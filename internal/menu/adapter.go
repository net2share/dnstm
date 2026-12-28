package menu

import (
	"errors"
	"fmt"
	"strings"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/handlers"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/ui"
	"github.com/net2share/go-corelib/tui"
)

// isInfoViewAction checks if an action uses TUI info/progress view and shouldn't require WaitForEnter.
func isInfoViewAction(actionID string) bool {
	switch actionID {
	// Info views
	case actions.ActionRouterStatus, actions.ActionRouterLogs, actions.ActionTunnelLogs, actions.ActionTunnelStatus, actions.ActionTunnelShare,
		actions.ActionBackendStatus, actions.ActionBackendAvailable, actions.ActionBackendAdd:
		return true
	// Progress views
	case actions.ActionRouterSwitch, actions.ActionRouterStart, actions.ActionRouterStop,
		actions.ActionRouterMode,
		actions.ActionTunnelAdd, actions.ActionTunnelRemove,
		actions.ActionTunnelStart, actions.ActionTunnelStop, actions.ActionTunnelRestart,
		actions.ActionBackendRemove,
		actions.ActionInstall, actions.ActionUninstall:
		return true
	}
	return false
}

// newActionContext creates a new interactive action context.
func newActionContext() *actions.Context {
	ctx := &actions.Context{
		Values:        make(map[string]interface{}),
		Output:        handlers.NewTUIOutput(),
		IsInteractive: true,
	}

	// Load config
	if router.IsInitialized() {
		cfg, _ := config.Load()
		ctx.Config = cfg
	}

	return ctx
}

// handleConfirmation shows a confirmation prompt if the action requires one.
// titleSuffix is appended to the message (e.g. "'tunnel-tag'") when present.
func handleConfirmation(ctx *actions.Context, action *actions.Action, titleSuffix string) error {
	question := action.Confirm
	if action.MenuConfirm != nil {
		question = action.MenuConfirm(ctx)
	}
	if question == nil {
		return nil
	}
	if question.Check != nil {
		if err := question.Check(ctx); err != nil {
			return err
		}
	}

	title := question.Message
	if titleSuffix != "" {
		title = fmt.Sprintf("%s '%s'?", strings.TrimSuffix(title, "?"), titleSuffix)
	}

	confirm, err := ui.RunConfirm(tui.ConfirmConfig{
		Title:       title,
		Description: question.Description,
		Default:     !question.DefaultNo,
	})
	if err != nil {
		return err
	}
	if !confirm {
		return errCancelled
	}
	return nil
}

// BuildMenuOptions builds menu options from child actions.
func BuildMenuOptions(parentID string) []tui.MenuOption {
	var options []tui.MenuOption

	// Load config for ShowInMenu checks
	var cfg *config.Config
	if router.IsInitialized() {
		cfg, _ = config.Load()
	}

	children := actions.GetChildren(parentID)
	for _, action := range children {
		// Check ShowInMenu condition
		if action.ShowInMenu != nil {
			ctx := &actions.Context{Config: cfg}
			if !action.ShowInMenu(ctx) {
				continue
			}
		}

		// Skip hidden actions
		if action.Hidden {
			continue
		}

		label := action.MenuLabel
		if label == "" {
			label = action.Short
		}

		// Add arrow for submenus
		if action.IsSubmenu {
			label += " →"
		}

		options = append(options, tui.MenuOption{
			Label: label,
			Value: action.ID,
		})
	}

	return options
}

// RunAction executes an action in interactive mode.
func RunAction(actionID string) error {
	action := actions.Get(actionID)
	if action == nil {
		return fmt.Errorf("unknown action: %s", actionID)
	}

	ctx := newActionContext()
	if err := requireBinaries(action, ctx); err != nil {
		return err
	}

	// Handle argument collection
	if action.Args != nil {
		if action.Args.PickerFunc != nil {
			// Use picker for selection from existing items
			selected, err := runPickerForAction(ctx, action)
			if err != nil {
				if err == actions.ErrCancelled {
					return errCancelled
				}
				return err
			}
			// For pickers, empty selection always means user cancelled (selected Back or pressed ESC)
			if selected == "" {
				return errCancelled
			}
			ctx.Values[action.Args.Name] = selected
		} else if action.Args.Required {
			// Prompt for text input when no picker is available and arg is required
			value, confirmed, err := ui.RunInput(tui.InputConfig{
				Title:       action.Args.Name,
				Description: action.Args.Description,
			})
			if err != nil {
				return err
			}
			if !confirmed {
				return errCancelled
			}
			if value == "" {
				return fmt.Errorf("%s is required", action.Args.Name)
			}
			ctx.Values[action.Args.Name] = value
		}
		// For optional args without picker, let the handler deal with it
	}

	// Collect inputs interactively
	if err := collectInputs(ctx, action); err != nil {
		return err
	}

	if err := handleConfirmation(ctx, action, ""); err != nil {
		return err
	}

	return runHandler(action, ctx)
}

// errReplaced refuses a change from a menu that is older than the installed
// dnstm. It is not ErrRestartRequired, which ends the menu without a word
// because the update has shown its own result.
var errReplaced = errors.New(actions.ErrRestartRequired.Error())

// runHandler runs the action. A signal held while it changed services takes
// effect as soon as it has reported its result, not when the menu is left.
// It checks the binaries again: one can go while the action asks for input.
func runHandler(action *actions.Action, ctx *actions.Context) error {
	defer handlers.RaiseHeldSignal()
	if err := requireBinaries(action, ctx); err != nil {
		return err
	}
	if action.Exclusive {
		unlock, err := config.Lock(false, nil)
		if err != nil {
			return err
		}
		// Released at the first screen that waits for the user, who may walk
		// away from it; the change is done by then.
		defer handlers.HoldLock(unlock)()
		if handlers.ReplacedSinceStart() {
			return errReplaced
		}
		// The menu read the config before the lock: read it again. One that
		// cannot be read is left to the handler, as on the command line:
		// uninstall works without it.
		if router.IsInitialized() {
			fresh, err := config.Load()
			if err != nil {
				ctx.Config = nil
			} else if err := refresh(action, ctx, fresh); err != nil {
				return err
			}
		}
	}
	return action.Run(ctx)
}

// refresh gives the action the config as it is now. It refuses if another
// session has changed what the menu asked about, or should have asked about.
func refresh(action *actions.Action, ctx *actions.Context, fresh *config.Config) error {
	question := func() string {
		if action.MenuConfirm != nil {
			if q := action.MenuConfirm(ctx); q != nil {
				return q.Message + q.Description
			}
		}
		return ""
	}
	answered := question()
	if ctx.Config != nil {
		*ctx.Config = *fresh
	} else {
		ctx.Config = fresh
	}
	if now := question(); now != "" && now != answered {
		return errors.New("the configuration was just changed elsewhere, so nothing was done")
	}
	return nil
}

// requireBinaries refuses an action that needs every transport binary while
// one is missing, as the CLI does. Router mode needs them only to change the
// mode, which is all the menu uses it for.
func requireBinaries(action *actions.Action, ctx *actions.Context) error {
	if !action.RequiresInstalled && action.ID != actions.ActionRouterMode {
		return nil
	}
	return handlers.CheckRequirements(ctx, true, false)
}

// collectInputs collects action inputs interactively via TUI forms.
func collectInputs(ctx *actions.Context, action *actions.Action) error {
	for _, input := range action.Inputs {
		// Check ShowIf condition
		if input.ShowIf != nil && !input.ShowIf(ctx) {
			continue
		}

		var value interface{}
		var err error

		switch input.Type {
		case actions.InputTypeText, actions.InputTypePassword:
			var val string
			var confirmed bool
			baseDescription := input.Description
			defaultVal := input.Default
			if input.DefaultFunc != nil {
				defaultVal = input.DefaultFunc(ctx)
			}

			// Loop until valid input or cancel
			var validationErr error
			for {
				description := baseDescription
				if defaultVal != "" && description != "" {
					description = fmt.Sprintf("%s (default: %s)", description, defaultVal)
				} else if defaultVal != "" {
					description = fmt.Sprintf("Default: %s", defaultVal)
				}
				// Show validation error from previous attempt
				if validationErr != nil {
					errMsg := tui.WarnStyle.Render("⚠ " + validationErr.Error())
					if description != "" {
						description = fmt.Sprintf("%s\n%s", description, errMsg)
					} else {
						description = errMsg
					}
				}

				val, confirmed, err = ui.RunInput(tui.InputConfig{
					Title:       input.Label,
					Description: description,
					Value:       defaultVal,
					Password:    input.Type == actions.InputTypePassword,
				})
				if err != nil {
					return err
				}
				if !confirmed {
					return errCancelled
				}
				// Apply default if empty
				if val == "" && defaultVal != "" {
					val = defaultVal
				}
				// Check if required and still empty
				if input.Required && val == "" {
					validationErr = fmt.Errorf("%s is required", input.Label)
					continue
				}
				// Run custom validation if defined
				if input.Validate != nil && val != "" {
					if validationErr = input.Validate(val); validationErr != nil {
						continue
					}
				}
				break
			}
			value = val

		case actions.InputTypeNumber:
			var val string
			var confirmed bool
			baseDescription := input.Description
			defaultVal := input.Default
			if input.DefaultFunc != nil {
				defaultVal = input.DefaultFunc(ctx)
			}

			// Loop until valid input or cancel
			var validationErr error
			for {
				description := baseDescription
				if defaultVal != "" && description != "" {
					description = fmt.Sprintf("%s (default: %s)", description, defaultVal)
				} else if defaultVal != "" {
					description = fmt.Sprintf("Default: %s", defaultVal)
				}
				// Show validation error from previous attempt
				if validationErr != nil {
					errMsg := tui.WarnStyle.Render("⚠ " + validationErr.Error())
					if description != "" {
						description = fmt.Sprintf("%s\n%s", description, errMsg)
					} else {
						description = errMsg
					}
				}

				val, confirmed, err = ui.RunInput(tui.InputConfig{
					Title:       input.Label,
					Description: description,
					Placeholder: defaultVal,
					Value:       defaultVal,
				})
				if err != nil {
					return err
				}
				if !confirmed {
					return errCancelled
				}
				// Apply default if empty
				if val == "" && defaultVal != "" {
					val = defaultVal
				}
				// Check if required and still empty
				if input.Required && val == "" {
					validationErr = fmt.Errorf("%s is required", input.Label)
					continue
				}
				// Run custom validation if defined
				if input.Validate != nil && val != "" {
					if validationErr = input.Validate(val); validationErr != nil {
						continue
					}
				}
				break
			}
			var intVal int
			fmt.Sscanf(val, "%d", &intVal)
			value = intVal

		case actions.InputTypeSelect:
			var tuiOptions []tui.MenuOption
			options := input.Options
			if input.OptionsFunc != nil {
				options = input.OptionsFunc(ctx)
			}
			preset, selected := "", 0
			if input.DefaultFunc != nil {
				preset = input.DefaultFunc(ctx)
			}
			for i, opt := range options {
				if opt.Value == preset {
					selected = i
				}
				label := opt.Label
				if opt.Recommended {
					label += " (Recommended)"
				}
				tuiOptions = append(tuiOptions, tui.MenuOption{
					Label: label,
					Value: opt.Value,
				})
			}
			// An optional field can be skipped. Skip has its own value, so
			// esc (an empty value) cancels instead.
			if !input.Required {
				tuiOptions = append(tuiOptions, tui.MenuOption{
					Label: "Skip",
					Value: skipValue,
				})
			}
			// Get description (static or dynamic)
			selectDescription := input.Description
			if input.DescriptionFunc != nil {
				selectDescription = input.DescriptionFunc(ctx)
			}
			val, err := ui.RunMenu(tui.MenuConfig{
				Title:       input.Label,
				Description: selectDescription,
				Options:     tuiOptions,
				Selected:    selected,
			})
			if err != nil {
				return err
			}
			if val == "" {
				return errCancelled
			}
			if val == skipValue {
				continue
			}
			value = val

		case actions.InputTypeBool:
			// Boolean flags are CLI-only (e.g., --force, --all).
			// In interactive mode, they are skipped as their default is false.
			// For yes/no prompts in interactive mode, use action.Confirm or InputTypeSelect.
			continue
		}

		ctx.Values[input.Name] = value
	}
	return nil
}

// skipValue is the value of the Skip option of an optional select.
const skipValue = "\x00skip"

// runPickerForAction shows a picker for an action's argument.
func runPickerForAction(ctx *actions.Context, action *actions.Action) (string, error) {
	// Call the picker function to populate options
	_, err := action.Args.PickerFunc(ctx)
	if err != nil {
		return "", err
	}

	// Get options from context using shared helper
	options := actions.GetPickerOptions(ctx)
	if len(options) == 0 { // the pickers report an empty list themselves
		return "", fmt.Errorf("nothing to select")
	}

	// Convert to tui options
	var tuiOptions []tui.MenuOption
	for _, opt := range options {
		tuiOptions = append(tuiOptions, tui.MenuOption{
			Label: opt.Label,
			Value: opt.Value,
		})
	}
	tuiOptions = append(tuiOptions, tui.MenuOption{Label: "Back", Value: ""})

	// Show picker
	selected, err := ui.RunMenu(tui.MenuConfig{
		Title:   fmt.Sprintf("Select %s", action.Args.Name),
		Options: tuiOptions,
	})
	if err != nil {
		return "", err
	}

	return selected, nil
}

// RunSubmenu runs a submenu loop for a parent action.
func RunSubmenu(parentID string) error {
	action := actions.Get(parentID)
	if action == nil {
		return fmt.Errorf("unknown action: %s", parentID)
	}

	for {
		// Build options dynamically based on current state
		var options []tui.MenuOption

		// Load config for dynamic menu building
		var cfg *config.Config
		if router.IsInitialized() {
			var err error
			if cfg, err = config.Load(); err != nil && parentID == actions.ActionRouter {
				return fmt.Errorf("cannot read the configuration: %w", err)
			}
		}

		// For router submenu, build options manually to include mode and switch labels
		if parentID == actions.ActionRouter {
			modeName := "unknown"
			isSingleMode := false
			if cfg != nil {
				modeName = handlers.GetModeDisplayName(cfg.Route.Mode)
				isSingleMode = cfg.IsSingleMode()
			}

			options = append(options, tui.MenuOption{
				Label: fmt.Sprintf("Mode: %s", modeName),
				Value: actions.ActionRouterMode,
			})

			// Switch Active is only relevant in single mode
			if isSingleMode {
				activeLabel := "Switch Active: (none)"
				if cfg != nil && cfg.Route.Active != "" {
					activeLabel = fmt.Sprintf("Switch Active: %s", cfg.Route.Active)
				}
				options = append(options, tui.MenuOption{Label: activeLabel, Value: actions.ActionRouterSwitch})
			}

			options = append(options,
				tui.MenuOption{Label: "Status", Value: actions.ActionRouterStatus},
				tui.MenuOption{Label: "Start/Restart", Value: actions.ActionRouterStart},
				tui.MenuOption{Label: "Stop", Value: actions.ActionRouterStop},
				tui.MenuOption{Label: "Logs", Value: actions.ActionRouterLogs},
			)
		} else {
			options = BuildMenuOptions(parentID)
		}

		options = append(options, tui.MenuOption{Label: "Back", Value: "back"})

		title := action.MenuLabel
		if title == "" {
			title = action.Short
		}

		choice, err := ui.RunMenu(tui.MenuConfig{
			Title:   title,
			Options: options,
		})
		if err != nil || choice == "" || choice == "back" {
			return errCancelled
		}

		// Check if choice is a submenu
		childAction := actions.Get(choice)
		if childAction != nil && childAction.IsSubmenu {
			if err := RunSubmenu(choice); err != errCancelled {
				tui.WaitForEnter()
			}
			continue
		}

		// Run the action
		if err := RunAction(choice); err != nil {
			if err == errCancelled {
				continue
			}
			_ = ui.ShowMessage(tui.AppMessage{Type: "error", Message: err.Error()})
		} else {
			// Skip WaitForEnter for actions that use TUI info view
			if !isInfoViewAction(choice) {
				tui.WaitForEnter()
			}
		}
	}
}
