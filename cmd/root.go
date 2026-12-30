// Package cmd provides the Cobra CLI for dnstm.
package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/net2share/dnstm/internal/actions"
	// Import handlers to register them with actions
	"github.com/net2share/dnstm/internal/handlers"

	"github.com/net2share/dnstm/internal/menu"
	"github.com/net2share/dnstm/internal/transport"
	"github.com/net2share/dnstm/internal/version"
	"github.com/net2share/go-corelib/osdetect"
	"github.com/spf13/cobra"
)

// requireInstalled checks if transport binaries are installed.
func requireInstalled() error {
	if !transport.IsInstalled() {
		missing := transport.GetMissingBinaries()
		return fmt.Errorf("transport binaries not installed. Missing: %s\nRun 'dnstm install' first", strings.Join(missing, ", "))
	}
	return nil
}

var rootCmd = &cobra.Command{
	Use:   "dnstm",
	Short: "DNS Tunnel Manager",
	Long:  "DNS Tunnel Manager - https://github.com/net2share/dnstm",
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := osdetect.RequireRoot(); err != nil {
			return err
		}
		if runPendingUpgrades() {
			// The menu would hide what the upgrade reported.
			fmt.Fprint(os.Stderr, "Press Enter to open the menu...")
			waitForEnter()
		}
		menu.InitTUI()
		return menu.RunInteractive()
	},
}

func init() {
	rootCmd.Version = version.Version
	// Usage helps with a mistyped command or flag, which cobra reports
	// before this runs; after that, an error is about the work itself.
	rootCmd.PersistentPreRun = func(cmd *cobra.Command, args []string) {
		cmd.SilenceUsage = true
	}

	// Register all action-based commands
	RegisterActionsWithRoot(rootCmd)
	if reverse, _, err := rootCmd.Find([]string{actions.ActionReverse}); err == nil {
		reverse.AddCommand(reverseServeCmd)
	}
	rootCmd.SetHelpCommand(newHelpCommand())
}

// Execute runs the root command.
func Execute() {
	rootCmd.SetArgs(joinBoolValues(rootCmd, os.Args[1:]))
	err := rootCmd.Execute()
	// A signal held while services were changing takes effect now that the
	// command has reported its result.
	handlers.RaiseHeldSignal()
	if err != nil {
		os.Exit(1)
	}
}

// SetVersionInfo sets version information for the CLI.
func SetVersionInfo(ver, buildTime string) {
	version.Set(ver, buildTime)
	rootCmd.Version = ver + " (built " + buildTime + ")"
}

// waitForEnter reads stdin up to a newline, unbuffered, so nothing typed
// after it is taken from the menu.
func waitForEnter() {
	b := make([]byte, 1)
	for {
		if n, err := os.Stdin.Read(b); err != nil || (n == 1 && b[0] == '\n') {
			return
		}
	}
}
