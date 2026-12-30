package cmd

import (
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/ratelog"
	"github.com/net2share/dnstm/internal/service"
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

// proxyWait is how long a tunnel's start waits for the proxy, which systemd
// starts just before it. systemd retries a tunnel whose check fails. It must
// end well before systemd restarts a proxy that cannot start: that restarts
// the tunnel too (PartOf=), and a 'systemctl start' of it would never return.
const proxyWait = service.RestartDelay - 2*time.Second

var socksCheckCmd = &cobra.Command{
	Use:   "check <address>",
	Args:  cobra.ExactArgs(1),
	Short: "Check that a service of dnstm listens",
	Long: `Wait until the built-in SOCKS5 proxy, or the service of a reverse tunnel,
listens on the address, and fail if it does not, or if a program of another
user does. It runs as the user of these services, before a tunnel that connects
to that address starts.`,
	RunE: runSocksCheck,
}

func init() {
	rootCmd.AddCommand(socksCmd)
	socksCmd.AddCommand(socksServeCmd, socksCheckCmd)
}

func runSocksCheck(cmd *cobra.Command, args []string) error {
	addr, err := netip.ParseAddrPort(args[0])
	if err != nil {
		return err
	}
	return proxy.WaitListening(addr, os.Geteuid(), proxyWait)
}

func runSocksServe(cmd *cobra.Command, args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	b := cfg.GetBackendByTag(config.BuiltinSocksTag)
	if b == nil || !b.IsBuiltinSocks() {
		return fmt.Errorf("no built-in %q backend in the config", config.BuiltinSocksTag)
	}
	// Refuse rather than serve open: half-set credentials, or an address
	// reachable from outside.
	if err := b.CheckBuiltinSocks(); err != nil {
		return err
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
		s.User2, s.Password2 = b.Socks.ProxyLogin()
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
