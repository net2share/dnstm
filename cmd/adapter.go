package cmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/handlers"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/go-corelib/osdetect"
	"github.com/spf13/cobra"
)

// BuildCobraCommand builds a Cobra command from an action.
func BuildCobraCommand(action *actions.Action) *cobra.Command {
	cmd := &cobra.Command{
		Use:    action.Use,
		Short:  action.Short,
		Long:   action.Long,
		Hidden: action.Hidden,
	}

	// Add flags for inputs
	for _, input := range action.Inputs {
		if input.InteractiveOnly {
			continue
		}
		switch input.Type {
		case actions.InputTypeText, actions.InputTypePassword:
			if input.ShortFlag != 0 {
				cmd.Flags().StringP(input.Name, string(input.ShortFlag), input.Default, input.Label)
			} else {
				cmd.Flags().String(input.Name, input.Default, input.Label)
			}
		case actions.InputTypeNumber:
			defaultVal := 0
			if input.Default != "" {
				if v, err := strconv.Atoi(input.Default); err == nil {
					defaultVal = v
				}
			}
			if input.ShortFlag != 0 {
				cmd.Flags().IntP(input.Name, string(input.ShortFlag), defaultVal, input.Label)
			} else {
				cmd.Flags().Int(input.Name, defaultVal, input.Label)
			}
		case actions.InputTypeSelect:
			if input.ShortFlag != 0 {
				cmd.Flags().StringP(input.Name, string(input.ShortFlag), input.Default, input.Label)
			} else {
				cmd.Flags().String(input.Name, input.Default, input.Label)
			}
		case actions.InputTypeBool:
			// Boolean flags are CLI-only (not shown in interactive mode)
			cmd.Flags().Bool(input.Name, false, input.Label)
		}
	}

	// Register --tag/-t flag from Args when no Input already defines it
	if action.Args != nil && action.Args.Name == "tag" {
		hasTagInput := false
		for _, input := range action.Inputs {
			if input.Name == "tag" {
				hasTagInput = true
				break
			}
		}
		if !hasTagInput {
			cmd.Flags().StringP("tag", "t", "", action.Args.Description)
		}
	}

	// Handle confirmation flag
	if action.Confirm != nil && action.Confirm.ForceFlag != "" {
		cmd.Flags().BoolP(action.Confirm.ForceFlag, "f", false, "Skip confirmation")
	}

	// A submenu shows its help, or with "help <command>" that command's;
	// anything else after it must be one of its commands. (Cobra would show
	// the help and exit 0 for a typo.)
	if action.IsSubmenu {
		cmd.DisableFlagsInUseLine = true
		cmd.ValidArgsFunction = func(cmd *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
			if len(args) == 1 && args[0] == "help" {
				var names []cobra.Completion
				for _, c := range cmd.Commands() {
					if c.IsAvailableCommand() {
						names = append(names, c.Name())
					}
				}
				return names, cobra.ShellCompDirectiveNoFileComp
			}
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		cmd.Args = func(cmd *cobra.Command, args []string) error {
			_, err := submenuHelpTarget(cmd, args)
			return err
		}
		cmd.RunE = func(cmd *cobra.Command, args []string) error {
			target, err := submenuHelpTarget(cmd, args)
			if err != nil {
				return err
			}
			target.InitDefaultHelpFlag() // cobra adds -h only to a command it runs
			return target.Help()
		}
		return cmd
	}

	// Positional arguments are only those the usage line names; anything
	// else (such as a tag without --tag) is an error rather than ignored.
	_, maxArgs := positionalArgs(action.Use)
	choices := argChoices(action.Use)
	cmd.ValidArgsFunction = func(_ *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
		switch {
		case len(args) >= maxArgs:
			return nil, cobra.ShellCompDirectiveNoFileComp
		case len(choices) > 0:
			return choices, cobra.ShellCompDirectiveNoFileComp
		default:
			return nil, cobra.ShellCompDirectiveDefault // a file
		}
	}
	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if len(args) <= maxArgs {
			return nil // a missing required one is reported by the handler
		}
		hint := ""
		if cmd.Flags().Lookup("tag") != nil {
			hint = " (name the tunnel or backend with --tag/-t)"
		}
		return fmt.Errorf("unexpected argument %q for %q%s", args[maxArgs], cmd.CommandPath(), hint)
	}

	// Set up the run function
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if action.ID != actions.ActionUninstall {
			runPendingUpgrades()
		}

		// Check root requirement
		if action.RequiresRoot {
			if err := osdetect.RequireRoot(); err != nil {
				return err
			}
		}

		// Check installed requirement
		if action.RequiresInstalled {
			if err := requireInstalled(); err != nil {
				return err
			}
		}

		// Build context
		ctx := &actions.Context{
			Ctx:           context.Background(),
			Args:          args,
			Values:        make(map[string]interface{}),
			Output:        handlers.NewTUIOutput(),
			IsInteractive: false,
		}

		// Load config if needed
		if router.IsInitialized() {
			cfg, _ := router.Load()
			ctx.Config = cfg
		}

		// Collect tag from --tag/-t flag (not from positional args)
		if action.Args != nil && action.Args.Name == "tag" {
			tagVal, _ := cmd.Flags().GetString("tag")
			ctx.Values["tag"] = tagVal
			if action.Args.Required && tagVal == "" {
				return fmt.Errorf("--tag/-t is required\n\nUsage: %s", cmd.UseLine())
			}
		}

		// Collect values from flags
		for _, input := range action.Inputs {
			if input.InteractiveOnly {
				continue
			}
			switch input.Type {
			case actions.InputTypeText, actions.InputTypePassword, actions.InputTypeSelect:
				val, _ := cmd.Flags().GetString(input.Name)
				ctx.Values[input.Name] = val
			case actions.InputTypeNumber:
				val, _ := cmd.Flags().GetInt(input.Name)
				ctx.Values[input.Name] = val
			case actions.InputTypeBool:
				val, _ := cmd.Flags().GetBool(input.Name)
				ctx.Values[input.Name] = val
			}
		}

		// Check flag values the way the interactive form does.
		for _, input := range action.Inputs {
			if input.InteractiveOnly || !cmd.Flags().Changed(input.Name) {
				continue
			}
			if err := checkFlagValue(ctx, input); err != nil {
				return err
			}
		}

		// Handle confirmation flag
		if action.Confirm != nil && action.Confirm.ForceFlag != "" {
			force, _ := cmd.Flags().GetBool(action.Confirm.ForceFlag)
			ctx.Values[action.Confirm.ForceFlag] = force
		}

		// Require non-tag arguments in CLI mode
		if action.Args != nil && action.Args.Name != "tag" && action.Args.Required && len(args) == 0 {
			return fmt.Errorf("%s is required\n\nUsage: %s", action.Args.Name, cmd.UseLine())
		}

		// Handle confirmation — require --force in CLI mode
		if action.Confirm != nil {
			if action.Confirm.Check != nil {
				if err := action.Confirm.Check(ctx); err != nil {
					return err
				}
			}
			if !ctx.GetBool(action.Confirm.ForceFlag) {
				msg := fmt.Sprintf("'%s' needs --force to confirm", cmd.CommandPath())
				if d := action.Confirm.Description; d != "" {
					msg += ". " + d
				}
				return errors.New(msg)
			}
		}

		return action.Run(ctx)
	}

	return cmd
}

// BuildAllCommands builds all Cobra commands from registered actions.
func BuildAllCommands() []*cobra.Command {
	var commands []*cobra.Command

	// Build top-level commands
	for _, action := range actions.TopLevel() {
		cmd := BuildCobraCommand(action)

		// Add child commands
		for _, child := range actions.GetChildren(action.ID) {
			childCmd := BuildCobraCommand(child)
			cmd.AddCommand(childCmd)
		}

		commands = append(commands, cmd)
	}

	return commands
}

// RegisterActionsWithRoot adds all action-based commands to a root command.
func RegisterActionsWithRoot(root *cobra.Command) {
	for _, cmd := range BuildAllCommands() {
		root.AddCommand(cmd)
	}
}

// checkFlagValue checks an explicitly set flag against the input's fixed
// choices and validator, as the interactive form does.
func checkFlagValue(ctx *actions.Context, input actions.InputField) error {
	var value string
	switch input.Type {
	case actions.InputTypeText, actions.InputTypePassword, actions.InputTypeSelect:
		value = ctx.GetString(input.Name)
	case actions.InputTypeNumber:
		value = strconv.Itoa(ctx.GetInt(input.Name))
	default:
		return nil
	}

	// Fixed choices only: choices that depend on the config (backend and
	// tunnel tags) are checked by the handlers, with more specific errors.
	if input.Type == actions.InputTypeSelect && len(input.Options) > 0 {
		valid := make([]string, len(input.Options))
		for i, o := range input.Options {
			valid[i] = o.Value
		}
		if !slices.Contains(valid, value) {
			return fmt.Errorf("invalid --%s %q (valid: %s)", input.Name, value, strings.Join(valid, ", "))
		}
	}
	if input.Validate != nil && value != "" {
		if err := input.Validate(value); err != nil {
			return fmt.Errorf("invalid --%s: %w", input.Name, err)
		}
	}
	return nil
}

// positionalArgs counts the positional arguments a command's usage line
// names: "<name>" is required, "[name]" optional.
func positionalArgs(use string) (required, total int) {
	fields := strings.Fields(use)
	for _, f := range fields[min(1, len(fields)):] {
		switch {
		case strings.HasPrefix(f, "<"):
			required++
			total++
		case strings.HasPrefix(f, "["):
			total++
		}
	}
	return required, total
}

// submenuHelpTarget returns the command whose help a submenu invoked with
// args shows: the submenu itself, or with "help <command>" that command.
func submenuHelpTarget(cmd *cobra.Command, args []string) (*cobra.Command, error) {
	if len(args) == 0 {
		return cmd, nil
	}
	name, rest := args[0], args[1:]
	if name == "help" {
		if len(rest) == 0 || (len(rest) == 1 && rest[0] == "help") {
			return cmd, nil
		}
		name, rest = rest[0], rest[1:]
		for _, c := range cmd.Commands() {
			if c.Name() == name || c.HasAlias(name) {
				if len(rest) > 0 {
					return nil, fmt.Errorf("unexpected argument %q for %q", rest[0], cmd.CommandPath()+" help")
				}
				return c, nil
			}
		}
	}
	return nil, fmt.Errorf("unknown command %q for %q%s", name, cmd.CommandPath(), suggestionsFor(cmd, name))
}

// argChoices returns the values a usage line lists for its argument, as in
// "mode [single|multi]".
func argChoices(use string) []cobra.Completion {
	fields := strings.Fields(use)
	if len(fields) < 2 {
		return nil
	}
	arg := strings.Trim(fields[1], "[]<>")
	if !strings.Contains(arg, "|") {
		return nil
	}
	return strings.Split(arg, "|")
}

// suggestionsFor formats cobra's suggestions for a mistyped subcommand.
func suggestionsFor(cmd *cobra.Command, typed string) string {
	if cmd.SuggestionsMinimumDistance <= 0 {
		cmd.SuggestionsMinimumDistance = 2 // cobra's default for its own suggestions
	}
	s := cmd.SuggestionsFor(typed)
	if len(s) == 0 {
		return ""
	}
	return "\n\nDid you mean this?\n\t" + strings.Join(s, "\n\t")
}
