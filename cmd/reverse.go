package cmd

import (
	"fmt"
	"os/signal"
	"syscall"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/spf13/cobra"
)

// reverseServeCmd is what the service of a reverse tunnel runs. root.go adds
// it to the commands for users.
var reverseServeCmd = &cobra.Command{
	Use:    "serve <tag>",
	Args:   cobra.ExactArgs(1),
	Short:  "Run a reverse tunnel",
	Hidden: true,
	Long: `Run the reverse tunnel of this tag from the config file. On the server that
needs a way out: take the tunnel's streams, and serve the SOCKS5 proxy for the
programs on it. On the way out: open the tunnel with vaydns-client, and connect
to the destinations.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("failed to load config: %w", err)
		}
		ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()
		return reversesvc.Serve(ctx, cfg, args[0])
	},
}
