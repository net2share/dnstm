package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

// newHelpCommand replaces cobra's help command, which shows the nearest help
// and exits 0 for a mistyped or extra word. Flags after the command name are
// that command's, as in "dnstm help tunnel status -t x".
func newHelpCommand() *cobra.Command {
	return &cobra.Command{
		Use:                "help [command]",
		Short:              "Help about any command",
		DisableFlagParsing: true,
		ValidArgsFunction: func(c *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
			target, _, err := helpTarget(c.Root(), args)
			if err != nil {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			var names []cobra.Completion
			for _, sub := range target.Commands() {
				if sub.IsAvailableCommand() {
					names = append(names, cobra.CompletionWithDesc(sub.Name(), sub.Short))
				}
			}
			return names, cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(c *cobra.Command, args []string) error {
			target, flags, err := helpTarget(c.Root(), args)
			if err != nil {
				return err
			}
			if err := parseHelpFlags(target, flags, c.CommandPath()); err != nil {
				return err
			}
			return target.Help()
		},
	}
}

// helpTarget follows the command names in args from root and returns the
// command they name and the words from the first flag on.
func helpTarget(root *cobra.Command, args []string) (*cobra.Command, []string, error) {
	target := root
	for i, a := range args {
		if strings.HasPrefix(a, "-") {
			return target, args[i:], nil
		}
		var next *cobra.Command
		// "help" names only the root's help command, as in "dnstm help help".
		if a != "help" || (i == 0 && target == root && root.Parent() == nil) {
			for _, sub := range target.Commands() {
				if sub.Name() == a || sub.HasAlias(a) {
					next = sub
					break
				}
			}
		}
		if next == nil {
			// A last "help" after a group names the group, as in
			// "dnstm help tunnel help" and "dnstm tunnel help help".
			last := i == len(args)-1 || strings.HasPrefix(args[i+1], "-")
			if a == "help" && last && target.HasSubCommands() && target.Parent() != nil {
				return target, args[i+1:], nil
			}
			if a == "help" || !target.HasSubCommands() {
				return nil, nil, fmt.Errorf("unexpected argument %q for %q", a, helpPath(root))
			}
			return nil, nil, fmt.Errorf("unknown command %q for %q%s", a, target.CommandPath(), suggestionsFor(target, a))
		}
		target = next
	}
	return target, nil, nil
}

// parseHelpFlags checks flags given after a command's name in a help
// request against that command, so a mistyped flag is reported.
func parseHelpFlags(target *cobra.Command, flags []string, helpPath string) error {
	target.InitDefaultHelpFlag()
	target.InitDefaultVersionFlag()
	if len(flags) == 0 {
		return nil
	}
	if target.DisableFlagParsing { // a group: it has no flags but help
		for _, f := range flags {
			if f != "-h" && f != "--help" {
				if strings.HasPrefix(f, "-") {
					return fmt.Errorf("unknown flag: %s", f)
				}
				return fmt.Errorf("unexpected argument %q for %q", f, helpPath)
			}
		}
		return nil
	}
	if err := target.ParseFlags(joinBoolValuesFor(target, flags)); err != nil {
		return err
	}
	if extra := target.Flags().Args(); len(extra) > 0 {
		return fmt.Errorf("unexpected argument %q for %q", extra[0], helpPath)
	}
	return nil
}

// helpPath names the help command a lookup from root belongs to: "dnstm
// help" for the root, or "dnstm tunnel help" for a submenu.
func helpPath(root *cobra.Command) string {
	return root.CommandPath() + " help"
}
