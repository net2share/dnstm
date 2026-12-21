package cmd

import (
	"fmt"
	"os"

	"github.com/net2share/dnstm/internal/handlers"
	"github.com/net2share/go-corelib/osdetect"
	"github.com/spf13/cobra"
)

// applyUpgradesCmd runs the upgrade steps of this binary. 'dnstm update'
// runs it with the new binary after a self-update.
var applyUpgradesCmd = &cobra.Command{
	Use:          "apply-upgrades",
	Short:        "Run pending upgrade steps",
	Hidden:       true,
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := osdetect.RequireRoot(); err != nil {
			return err
		}
		return handlers.RunPendingUpgrades(&handlers.NoteWriter{W: os.Stdout})
	},
}

func init() {
	rootCmd.AddCommand(applyUpgradesCmd)
}

// runPendingUpgrades runs the upgrade steps a root command finds pending,
// reporting on stderr, so a command's output (config export) stays clean.
// A failure is reported, not fatal: the command may be what fixes it, and
// the steps are retried next time. A signal that came meanwhile ends dnstm
// before the command runs. It returns whether it reported anything.
func runPendingUpgrades() bool {
	notes := &handlers.NoteWriter{W: os.Stderr}
	if err := handlers.RunPendingUpgrades(notes); err != nil {
		fmt.Fprintf(os.Stderr, "⚠ %v (retried by the next dnstm command)\n", err)
		notes.Wrote = true
	}
	handlers.RaiseHeldSignal()
	return notes.Wrote
}
