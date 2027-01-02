package router

import (
	"errors"
	"fmt"
	"os"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/notice"
	"github.com/net2share/dnstm/internal/system"
)

// Router orchestrates multiple tunnels and the DNS router.
type Router struct {
	config    *config.Config
	tunnels   []*Tunnel // in config order, which start, stop and status follow
	dnsrouter *dnsrouter.Service
}

// New creates a new router from configuration.
func New(cfg *config.Config) (*Router, error) {
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}

	r := &Router{
		config:    cfg,
		dnsrouter: dnsrouter.NewService(),
	}

	// Create tunnels from config
	for i := range cfg.Tunnels {
		t := &cfg.Tunnels[i]
		r.tunnels = append(r.tunnels, NewTunnel(t))
	}

	return r, nil
}

// Start starts the router based on the current mode.
// In single mode: starts the active tunnel (binds directly to EXTERNAL_IP:53).
// In multi mode: starts the DNS router and all enabled tunnels.
func (r *Router) Start() error {
	if err := r.preflight(); err != nil {
		return err
	}
	if r.config.IsSingleMode() {
		return r.startSingleMode()
	}
	return r.startMultiMode()
}

// preflight checks and prepares what Start needs, so Restart can fail
// before it stops anything.
func (r *Router) preflight() error {
	if err := system.CreateDnstmUser(); err != nil {
		return fmt.Errorf("failed to create dnstm user: %w", err)
	}
	if r.config.IsSingleMode() {
		active := r.config.Route.Active
		if active == "" {
			return noActiveTunnel(r.config)
		}
		if r.GetTunnel(active) == nil {
			return fmt.Errorf("active tunnel '%s' not found", active)
		}
		if err := RestoreUnit(r.config, active); err != nil {
			return fmt.Errorf("failed to start tunnel %s: %w", active, err)
		}
	}
	return nil
}

func noActiveTunnel(cfg *config.Config) error {
	if len(cfg.Tunnels) > 0 {
		return errors.New("no tunnel is active; choose one with 'dnstm router switch -t <tag>'")
	}
	return errors.New("there are no tunnels yet; add one with 'dnstm tunnel add'")
}

// startSingleMode starts the active tunnel which binds directly to EXTERNAL_IP:53.
func (r *Router) startSingleMode() error {
	active := r.config.Route.Active
	tunnel := r.GetTunnel(active)

	// A DNS router left from multi mode would hold port 53 and come back
	// at boot. If it cannot be stopped, the tunnel's start reports the port.
	if err := r.stopDNSRouter(); err != nil {
		notice.Warnf("%v", err)
	}

	allowPort53()

	if err := FollowAddress(r.config); err != nil {
		notice.Warnf("%v", err)
	}

	if err := tunnel.Start(); err != nil {
		return fmt.Errorf("failed to start tunnel %s: %w", active, err)
	}

	return nil
}

// startMultiMode starts the DNS router and all enabled tunnels.
func (r *Router) startMultiMode() error {
	if err := prepareDNSRouter(r.dnsrouter); err != nil {
		return err
	}

	return r.startTunnelsAndDNSRouter()
}

// startTunnelsAndDNSRouter starts all enabled tunnels and the DNS router that
// forwards to them. One broken tunnel must not keep the others or the router
// down. Tunnels that need the SOCKS proxy come after the router: without the
// proxy, each takes seconds to fail.
func (r *Router) startTunnelsAndDNSRouter() error {
	var errs []error
	start := func(needProxy bool) {
		for _, tunnel := range r.tunnels {
			b := r.config.GetBackendByTag(tunnel.Config.Backend)
			if !tunnel.Config.IsEnabled() || (b != nil && b.BlocksPrivate()) != needProxy {
				continue
			}
			err := RestoreUnit(r.config, tunnel.Tag)
			if err == nil {
				err = tunnel.Start()
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("failed to start tunnel %s: %w", tunnel.Tag, err))
			}
		}
	}
	start(false)
	if err := r.dnsrouter.Start(); err != nil {
		errs = append(errs, fmt.Errorf("failed to start DNS router: %w", err))
	}
	start(true)
	return errors.Join(errs...)
}

// StartDNSRouter restarts the DNS router, which starts it if it is down and
// makes it read the current routes; Restart also enables it. As on every
// router start, it first creates the router's unit if it is missing and
// opens port 53.
func StartDNSRouter() error {
	svc := dnsrouter.NewService()
	if err := prepareDNSRouter(svc); err != nil {
		return err
	}
	return svc.Restart()
}

// prepareDNSRouter creates the DNS router's unit if it is missing and opens
// port 53.
func prepareDNSRouter(svc *dnsrouter.Service) error {
	if !svc.IsServiceInstalled() {
		if err := svc.CreateService(); err != nil {
			return fmt.Errorf("failed to create DNS router service: %w", err)
		}
	}
	allowPort53()
	return nil
}

// Stop stops the router based on the current mode.
func (r *Router) Stop() error {
	if r.config.IsSingleMode() {
		return r.stopSingleMode()
	}
	return r.stopMultiMode()
}

// stopSingleMode stops the active tunnel.
func (r *Router) stopSingleMode() error {
	var lastErr error

	active := r.config.Route.Active
	if active != "" {
		if tunnel := r.GetTunnel(active); tunnel != nil {
			if err := tunnel.Stop(); err != nil {
				lastErr = fmt.Errorf("failed to stop tunnel %s: %w", active, err)
			}
		}
	}

	return lastErr
}

// stopMultiMode stops all tunnels and the DNS router.
func (r *Router) stopMultiMode() error {
	var errs []error
	for _, tunnel := range r.tunnels {
		if err := tunnel.Stop(); err != nil {
			errs = append(errs, fmt.Errorf("failed to stop tunnel %s: %w", tunnel.Tag, err))
		}
	}
	if r.dnsrouter.IsPresent() {
		if err := r.dnsrouter.Stop(); err != nil {
			errs = append(errs, fmt.Errorf("failed to stop DNS router: %w", err))
		}
	}
	return errors.Join(errs...)
}

// IsRunning returns true if any router services are currently active.
func (r *Router) IsRunning() bool {
	if r.config.IsSingleMode() {
		active := r.config.Route.Active
		if active != "" {
			if tunnel := r.GetTunnel(active); tunnel != nil {
				return tunnel.IsActive()
			}
		}
		return false
	}
	// Multi mode - check dnsrouter or any tunnel
	if r.dnsrouter.IsActive() {
		return true
	}
	for _, tunnel := range r.tunnels {
		if tunnel.IsActive() {
			return true
		}
	}
	return false
}

// Restart restarts all services based on current mode. A failure to stop
// one service does not keep the others from starting.
func (r *Router) Restart() error {
	if err := r.preflight(); err != nil {
		return err
	}
	// A unit that could not be stopped may still hold the port: part of
	// the error if the start fails, a warning otherwise (it kept running on
	// its old state).
	stopErr := r.Stop()
	if err := r.Start(); err != nil {
		return errors.Join(err, stopErr)
	}
	if stopErr != nil {
		notice.Warnf("not every service restarted: %v", stopErr)
	}
	return nil
}

// GetTunnel returns a tunnel by tag, or nil.
func (r *Router) GetTunnel(tag string) *Tunnel {
	for _, t := range r.tunnels {
		if t.Tag == tag {
			return t
		}
	}
	return nil
}

// Tunnels returns all tunnels, in config order.
func (r *Router) Tunnels() []*Tunnel {
	return r.tunnels
}

// dnstmCanRead is a seam for tests, as only root can try it.
var dnstmCanRead = system.CheckDnstmUserCanRead

// Initialize initializes the router configuration and directories.
func Initialize() error {
	// Create main config directory with 0755 to allow dnstm user to traverse
	if err := os.MkdirAll(config.ConfigDir, 0755); err != nil {
		return fmt.Errorf("failed to create directory %s: %w", config.ConfigDir, err)
	}

	// Create subdirectories with 0750 (owned by dnstm, so accessible to dnstm)
	subdirs := []string{config.TunnelsDir}
	for _, dir := range subdirs {
		if err := os.MkdirAll(dir, 0750); err != nil {
			return fmt.Errorf("failed to create directory %s: %w", dir, err)
		}
		// Set ownership to dnstm user
		if err := system.ChownDirToDnstm(dir); err != nil {
			return fmt.Errorf("failed to set ownership of %s: %w", dir, err)
		}
	}

	// Create default config if not exists
	if !config.ConfigExists() {
		cfg := config.Default()
		// Ensure built-in backends are added
		cfg.EnsureBuiltinBackends()
		if err := cfg.Save(); err != nil {
			return fmt.Errorf("failed to save default config: %w", err)
		}
	}

	// With a strict umask, the directory was made for root alone.
	if dnstmCanRead(config.TunnelsDir, nil) != nil {
		if err := os.Chmod(config.ConfigDir, 0755); err != nil {
			return fmt.Errorf("failed to let dnstm's services into %s: %w", config.ConfigDir, err)
		}
	}
	return nil
}

// IsInitialized checks if the router has been initialized.
func IsInitialized() bool {
	return config.ConfigExists()
}

// GetDNSRouterService returns the DNS router service.
func (r *Router) GetDNSRouterService() *dnsrouter.Service {
	return r.dnsrouter
}
