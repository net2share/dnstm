package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/handlers"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/go-corelib/osdetect"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"golang.org/x/term"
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
		usage := input.Description
		if usage == "" {
			usage = input.Label
		}
		switch input.Type {
		case actions.InputTypeText, actions.InputTypePassword:
			if input.ShortFlag != 0 {
				cmd.Flags().StringP(input.Name, string(input.ShortFlag), input.Default, usage)
			} else {
				cmd.Flags().String(input.Name, input.Default, usage)
			}
		case actions.InputTypeNumber:
			defaultVal := 0
			if input.Default != "" {
				if v, err := strconv.Atoi(input.Default); err == nil {
					defaultVal = v
				}
			}
			if input.ShortFlag != 0 {
				cmd.Flags().IntP(input.Name, string(input.ShortFlag), defaultVal, usage)
			} else {
				cmd.Flags().Int(input.Name, defaultVal, usage)
			}
		case actions.InputTypeSelect:
			if input.ShortFlag != 0 {
				cmd.Flags().StringP(input.Name, string(input.ShortFlag), input.Default, usage)
			} else {
				cmd.Flags().String(input.Name, input.Default, usage)
			}
		case actions.InputTypeBool:
			// Boolean flags are CLI-only (not shown in interactive mode)
			if input.ShortFlag != 0 {
				cmd.Flags().BoolP(input.Name, string(input.ShortFlag), false, usage)
			} else {
				cmd.Flags().Bool(input.Name, false, usage)
			}
		case actions.InputTypeList:
			cmd.Flags().StringSlice(input.Name, nil, usage)
		}
		if input.Type == actions.InputTypePassword {
			cmd.Flags().Bool(input.Name+stdinSuffix, false, "Read the "+input.Name+" from standard input, which keeps it out of the process list")
			cmd.MarkFlagsMutuallyExclusive(input.Name, input.Name+stdinSuffix)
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
		// Flags after "help <command>" are that command's, so they are
		// parsed in submenuHelpTarget rather than against the submenu.
		cmd.DisableFlagParsing = true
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
		if action.ID == actions.ActionReverseAdd {
			hint = " (give the domain with --domain/-d)"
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

		// Before the lock, as it may wait for someone to type.
		if err := readStdinFlags(action, cmd); err != nil {
			return err
		}
		args, err := readStdinLink(action, cmd, args)
		if err != nil {
			return err
		}

		// Before the config is read: what is read must not change meanwhile.
		if action.Exclusive && !looksOnly(action, cmd, args) {
			unlock, err := config.Lock(false, nil)
			if err != nil {
				return err
			}
			defer handlers.HoldLock(unlock)()
		}

		// Build context
		ctx := &actions.Context{
			Args:          args,
			Values:        make(map[string]interface{}),
			Output:        handlers.NewTUIOutput(),
			IsInteractive: false,
			Given:         make(map[string]bool),
		}
		cmd.Flags().Visit(func(f *pflag.Flag) { ctx.Given[f.Name] = true })

		// Load config if needed
		if router.IsInitialized() {
			cfg, _ := router.Load()
			ctx.Config = cfg
		}

		// Collect tag from --tag/-t flag (not from positional args)
		if action.Args != nil && action.Args.Name == "tag" {
			tagVal, _ := cmd.Flags().GetString("tag")
			if tagVal != "" && action.Args.Resolve != nil && ctx.Config != nil {
				resolved, err := action.Args.Resolve(ctx.Config, tagVal)
				if err != nil {
					return err
				}
				tagVal = resolved
			}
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
			case actions.InputTypeList:
				val, _ := cmd.Flags().GetStringSlice(input.Name)
				ctx.Values[input.Name] = strings.Join(val, ",")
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
				if d := action.Confirm.Describe(ctx); d != "" {
					msg += ". " + d
				}
				return errors.New(msg)
			}
		}

		return action.Run(ctx)
	}

	return cmd
}

// stdinSuffix ends the name of the flag that reads a password input from
// standard input: --password-stdin for --password.
const stdinSuffix = "-stdin"

// maxStdinPassword is far more than a password needs.
const maxStdinPassword = 4096

// readStdinFlags sets a password flag from standard input if its -stdin flag
// is given.
func readStdinFlags(action *actions.Action, cmd *cobra.Command) error {
	for _, input := range action.Inputs {
		if input.Type != actions.InputTypePassword || input.InteractiveOnly {
			continue
		}
		if on, _ := cmd.Flags().GetBool(input.Name + stdinSuffix); !on {
			continue
		}
		password, err := promptOrReadPassword(cmd, input.Name)
		if err != nil {
			return fmt.Errorf("--%s%s: %w", input.Name, stdinSuffix, err)
		}
		if err := cmd.Flags().Set(input.Name, password); err != nil {
			return err
		}
	}
	return nil
}

// readStdinLink replaces - as the link of reverse join by the one on standard
// input: like a password, it is a secret.
func readStdinLink(action *actions.Action, cmd *cobra.Command, args []string) ([]string, error) {
	if action.ID != actions.ActionReverseJoin || !slices.Equal(args, []string{"-"}) {
		return args, nil
	}
	link, err := promptOrReadPassword(cmd, "link")
	return []string{link}, err
}

// promptOrReadPassword asks for the password, without showing it, when
// standard input is a terminal.
func promptOrReadPassword(cmd *cobra.Command, name string) (string, error) {
	in := cmd.InOrStdin()
	f, ok := in.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return readPassword(in, name)
	}
	defer restoreTerminalOnSignal(int(f.Fd()))()
	fmt.Fprintf(cmd.ErrOrStderr(), "Enter %s: ", name)
	b, err := term.ReadPassword(int(f.Fd()))
	fmt.Fprintln(cmd.ErrOrStderr())
	if err != nil {
		return "", err
	}
	return readPassword(bytes.NewReader(b), name)
}

// restoreTerminalOnSignal keeps a signal that ends dnstm while it reads a
// password from leaving the terminal without echo, until stop is called.
func restoreTerminalOnSignal(fd int) (stop func()) {
	state, err := term.GetState(fd)
	if err != nil {
		return func() {}
	}
	ch := make(chan os.Signal, 1)
	done := make(chan struct{})
	signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		select {
		case s := <-ch:
			term.Restore(fd, state)
			signal.Stop(ch)
			syscall.Kill(os.Getpid(), s.(syscall.Signal)) // now ends dnstm
		case <-done:
			signal.Stop(ch)
		}
	}()
	return func() { close(done) }
}

// readPassword reads all of r, one line, and returns it without its line
// ending. name is what it is, for the messages.
func readPassword(r io.Reader, name string) (string, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxStdinPassword+3))
	if err != nil {
		return "", err
	}
	s := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	switch {
	case s == "":
		return "", fmt.Errorf("no %s on standard input", name)
	case len(s) > maxStdinPassword:
		return "", fmt.Errorf("the %s is too long", name)
	case name != "link" && strings.ContainsAny(s, "\r\n"): // a link may be broken into lines
		return "", errors.New("expected a single line")
	}
	return s, nil
}

// BuildAllCommands builds all Cobra commands from registered actions.
func BuildAllCommands() []*cobra.Command {
	var commands []*cobra.Command

	for _, action := range actions.TopLevel() {
		commands = append(commands, buildWithChildren(action))
	}

	return commands
}

// buildWithChildren builds the command of an action and those below it.
func buildWithChildren(action *actions.Action) *cobra.Command {
	cmd := BuildCobraCommand(action)
	for _, child := range actions.GetChildren(action.ID) {
		cmd.AddCommand(buildWithChildren(child))
	}
	return cmd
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
// args shows: the submenu itself (also for -h or --help), or with
// "help <command> [flags]" that command.
func submenuHelpTarget(cmd *cobra.Command, args []string) (*cobra.Command, error) {
	if len(args) == 0 {
		return cmd, nil
	}
	if args[0] == "help" {
		rest := args[1:]
		if len(rest) == 0 {
			return cmd, nil
		}
		target, flags, err := helpTarget(cmd, rest)
		if err != nil {
			return nil, err
		}
		if err := parseHelpFlags(target, flags, cmd.CommandPath()+" help"); err != nil {
			return nil, err
		}
		return target, nil
	}
	if slices.Contains(args, "-h") || slices.Contains(args, "--help") {
		return cmd, nil
	}
	if strings.HasPrefix(args[0], "-") {
		return nil, fmt.Errorf("unknown flag: %s", args[0])
	}
	return nil, fmt.Errorf("unknown command %q for %q%s", args[0], cmd.CommandPath(), suggestionsFor(cmd, args[0]))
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

// looksOnly reports whether this run of an exclusive action only shows
// something, so it needs no lock.
func looksOnly(action *actions.Action, cmd *cobra.Command, args []string) bool {
	switch action.ID {
	case actions.ActionRouterMode:
		return len(args) == 0
	case actions.ActionUpdate:
		// Without --force it only lists the updates.
		check, _ := cmd.Flags().GetBool("check")
		force, _ := cmd.Flags().GetBool("force")
		return check || !force
	}
	return false
}
