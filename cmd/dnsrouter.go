package cmd

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/network"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/transport"
	"github.com/spf13/cobra"
)

var dnsrouterCmd = &cobra.Command{
	Use:    "dnsrouter",
	Short:  "DNS router commands",
	Hidden: true,
}

var dnsrouterServeCmd = &cobra.Command{
	Use:   "serve",
	Short: "Start the DNS router server",
	RunE:  runDNSRouterServe,
}

func init() {
	rootCmd.AddCommand(dnsrouterCmd)
	dnsrouterCmd.AddCommand(dnsrouterServeCmd)
}

// dnsRoutes derives the routes from the enabled tunnels.
func dnsRoutes(cfg *config.Config) (routes []dnsrouter.Route) {
	for _, t := range cfg.Tunnels {
		if t.IsEnabled() {
			route := dnsrouter.Route{Backend: fmt.Sprintf("127.0.0.1:%d", t.Port)}
			if t.Transport == config.TransportVayDNS {
				route.TCP = true
				route.TellsApart = transport.TellsResolversApart(router.GetServiceName(t.Tag))
			}
			for _, route.Domain = range t.AllDomains() {
				routes = append(routes, route)
			}
		}
	}
	return routes
}

func runDNSRouterServe(cmd *cobra.Command, args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	// Derive default backend
	defaultBackend := ""
	if cfg.Route.Default != "" {
		if t := cfg.GetTunnelByTag(cfg.Route.Default); t != nil {
			defaultBackend = fmt.Sprintf("127.0.0.1:%d", t.Port)
		}
	}

	// Resolve listen address (0.0.0.0 → external IP). A config edited by
	// hand may lack it; an empty address would listen on a random port.
	addr := cfg.Listen.Address
	if addr == "" {
		addr = config.DefaultListenAddress
	}

	// Wait for signal
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	for {
		listenAddr := resolveListen(addr)

		// Create forwarder using factory
		forwarder, err := dnsrouter.NewForwarder(
			dnsrouter.ForwarderTypeNative,
			dnsrouter.ForwarderConfig{
				ListenAddr:     listenAddr,
				Routes:         dnsRoutes(cfg),
				DefaultBackend: defaultBackend,
			},
		)
		if err != nil {
			return fmt.Errorf("failed to create forwarder: %w", err)
		}

		// Start forwarder
		if err := forwarder.Start(); err != nil {
			return fmt.Errorf("failed to start forwarder: %w", err)
		}

		log.Printf("DNS router running")
		moved := make(chan string, 1)
		go func() {
			if now := laterAddress(context.Background(), addr, listenAddr); now != "" {
				moved <- now
			}
		}()
		select {
		case <-sigCh:
			log.Printf("Shutting down...")
			return forwarder.Stop()
		case now := <-moved:
			log.Printf("The server now has the address %s, moving there", now)
			if err := forwarder.Stop(); err != nil {
				return err
			}
		}
	}
}

// Replaced in tests.
var (
	isUplink      = network.ExternalIPIsUplink
	resolveListen = network.ResolveListenAddress
	addressCheck  = 5 * time.Second
)

// laterAddress waits for the server's own address, if the router has started
// before the server had it, and listens on another one, such as that of Docker's
// bridge, where no resolver reaches it. It returns "" if the router can stay.
func laterAddress(ctx context.Context, configured, used string) string {
	if configured == used { // set by the admin
		return ""
	}
	for first := true; !isUplink(); first = false {
		if first {
			log.Printf("The address %s may not be the server's own; the router looks for a better one every %v", used, addressCheck)
		}
		select {
		case <-ctx.Done():
			return ""
		case <-time.After(addressCheck):
		}
	}
	if now := resolveListen(configured); now != used { // also one that came while the router started
		return now
	}
	return ""
}
