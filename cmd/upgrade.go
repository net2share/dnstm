package cmd

import (
	"github.com/net2share/dnstm/internal/handlers"
	"github.com/net2share/go-corelib/osdetect"
	"github.com/spf13/cobra"
)

// applyUpgradesCmd runs the upgrade steps of this binary. 'dnstm update'
// runs it with the new binary after a self-update.
var applyUpgradesCmd = &cobra.Command{
	Use:    "apply-upgrades",
	Short:  "Run pending upgrade steps",
	Hidden: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := osdetect.RequireRoot(); err != nil {
			return err
		}
		return handlers.RunPendingUpgrades(handlers.NewTUIOutput())
	},
}

func init() {
	rootCmd.AddCommand(applyUpgradesCmd)
}

// runPendingUpgrades runs the upgrade steps a root command finds pending.
// A failure is reported, not fatal: the command may be what fixes it, and
// the steps are retried next time. A signal that came meanwhile ends dnstm
// before the command runs.
func runPendingUpgrades() {
	out := handlers.NewTUIOutput()
	if err := handlers.RunPendingUpgrades(out); err != nil {
		out.Warning(err.Error() + " (retried by the next dnstm command)")
	}
	handlers.RaiseHeldSignal()
}
