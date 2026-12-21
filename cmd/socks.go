package cmd

import (
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"syscall"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/ratelog"
	"github.com/net2share/dnstm/internal/socks"
	"github.com/spf13/cobra"
)

var socksCmd = &cobra.Command{
	Use:    "socks",
	Short:  "SOCKS proxy commands",
	Hidden: true,
}

var socksServeCmd = &cobra.Command{
	Use:   "serve",
	Short: "Run the built-in SOCKS5 proxy",
	Long: `Run the SOCKS5 proxy of the built-in socks backend, with its address and
credentials from the config file. It allows only CONNECT, and refuses
destinations on this server and in private and special-purpose ranges.`,
	RunE: runSocksServe,
}

func init() {
	rootCmd.AddCommand(socksCmd)
	socksCmd.AddCommand(socksServeCmd)
}

func runSocksServe(cmd *cobra.Command, args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	b := cfg.GetBackendByTag(config.BuiltinSocksTag)
	if b == nil || b.Type != config.BackendSOCKS {
		return fmt.Errorf("no built-in %q backend in the config", config.BuiltinSocksTag)
	}
	// Without a password anyone who can reach the port can use the proxy:
	// it must not be reachable from outside.
	if ap, err := netip.ParseAddrPort(b.Address); err != nil || !ap.Addr().IsLoopback() {
		return fmt.Errorf("the built-in SOCKS proxy listens only on a loopback address, not %q", b.Address)
	}

	logs := &ratelog.Logger{}
	s := &socks.Server{
		Logf: func(kind, format string, args ...any) {
			logs.Printf(kind, "[socks] "+format, args...)
		},
	}
	auth := "off"
	if b.HasSocksAuth() {
		s.User, s.Password = b.Socks.User, b.Socks.Password
		auth = "on"
	}

	ln, err := net.Listen("tcp", b.Address)
	if err != nil {
		return err
	}
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		log.Printf("Shutting down...")
		s.Close()
	}()

	log.Printf("SOCKS5 proxy listening on %s (authentication %s)", b.Address, auth)
	return s.Serve(ln)
}
