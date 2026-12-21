package router

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/net2share/dnstm/internal/certs"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/keys"
	"github.com/net2share/dnstm/internal/notice"
	"github.com/net2share/dnstm/internal/system"
)

// Router orchestrates multiple tunnels and the DNS router.
type Router struct {
	config    *config.Config
	tunnels   map[string]*Tunnel
	dnsrouter *dnsrouter.Service
}

// New creates a new router from configuration.
func New(cfg *config.Config) (*Router, error) {
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}

	r := &Router{
		config:    cfg,
		tunnels:   make(map[string]*Tunnel),
		dnsrouter: dnsrouter.NewService(),
	}

	// Create tunnels from config
	for i := range cfg.Tunnels {
		t := &cfg.Tunnels[i]
		r.tunnels[t.Tag] = NewTunnel(t)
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
			return fmt.Errorf("no active tunnel configured; use 'dnstm tunnel add' first")
		}
		if r.tunnels[active] == nil {
			return fmt.Errorf("active tunnel '%s' not found", active)
		}
	}
	return nil
}

// startSingleMode starts the active tunnel which binds directly to EXTERNAL_IP:53.
func (r *Router) startSingleMode() error {
	active := r.config.Route.Active
	tunnel := r.tunnels[active]

	// A DNS router left from multi mode would hold port 53 and come back
	// at boot. If it cannot be stopped, the tunnel's start reports the port.
	if err := r.stopDNSRouter(); err != nil {
		notice.Warnf("%v", err)
	}

	allowPort53()

	// Start the tunnel
	if err := tunnel.Start(); err != nil {
		return fmt.Errorf("failed to start tunnel %s: %w", active, err)
	}

	return nil
}

// startMultiMode starts the DNS router and all enabled tunnels.
func (r *Router) startMultiMode() error {
	// Create DNS router service if needed
	if !r.dnsrouter.IsServiceInstalled() {
		if err := r.dnsrouter.CreateService(); err != nil {
			return fmt.Errorf("failed to create DNS router service: %w", err)
		}
	}

	allowPort53()

	// Start all enabled tunnels first, then the DNS router. One broken tunnel
	// must not keep the others or the router down.
	var errs []error
	for tag, tunnel := range r.tunnels {
		if tunnel.Config.IsEnabled() {
			if err := tunnel.Start(); err != nil {
				errs = append(errs, fmt.Errorf("failed to start tunnel %s: %w", tag, err))
			}
		}
	}
	if err := r.dnsrouter.Start(); err != nil {
		errs = append(errs, fmt.Errorf("failed to start DNS router: %w", err))
	}
	return errors.Join(errs...)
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
		if tunnel, ok := r.tunnels[active]; ok {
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
	for tag, tunnel := range r.tunnels {
		if err := tunnel.Stop(); err != nil {
			errs = append(errs, fmt.Errorf("failed to stop tunnel %s: %w", tag, err))
		}
	}
	if r.dnsrouter.IsServiceInstalled() {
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
			if tunnel, ok := r.tunnels[active]; ok {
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

// AddTunnel adds a new tunnel.
func (r *Router) AddTunnel(cfg *config.TunnelConfig) error {
	if err := ValidateTag(cfg.Tag); err != nil {
		return err
	}

	if _, exists := r.tunnels[cfg.Tag]; exists {
		return fmt.Errorf("tunnel %s already exists", cfg.Tag)
	}

	if cfg.Port == 0 {
		cfg.Port = r.config.AllocateNextPort()
	}

	// Generate or reuse certificate/keys
	if err := r.ensureCryptoMaterial(cfg); err != nil {
		return err
	}

	// Create tunnel
	tunnel := NewTunnel(cfg)

	// Update config
	r.config.Tunnels = append(r.config.Tunnels, *cfg)
	r.tunnels[cfg.Tag] = tunnel

	// In single mode: auto-set as active if first tunnel
	if r.config.IsSingleMode() {
		if r.config.Route.Active == "" {
			r.config.Route.Active = cfg.Tag
		}
	} else {
		// In multi mode: restart DNS router to pick up new route
		if r.dnsrouter.IsActive() {
			if err := r.dnsrouter.Restart(); err != nil {
				return fmt.Errorf("failed to restart DNS router: %w", err)
			}
		}
		// Set as default if first tunnel
		if r.config.Route.Default == "" {
			r.config.Route.Default = cfg.Tag
		}
	}

	// Save config
	if err := r.config.Save(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	return nil
}

// RemoveTunnel removes a tunnel.
func (r *Router) RemoveTunnel(tag string) error {
	tunnel, exists := r.tunnels[tag]
	if !exists {
		return fmt.Errorf("tunnel %s not found", tag)
	}

	// Remove service
	if err := tunnel.RemoveService(); err != nil {
		return fmt.Errorf("failed to remove service: %w", err)
	}

	// Remove tunnel config directory
	if err := tunnel.RemoveConfigDir(); err != nil {
		return fmt.Errorf("failed to remove config directory: %w", err)
	}

	// Remove from config
	var newTunnels []config.TunnelConfig
	for _, t := range r.config.Tunnels {
		if t.Tag != tag {
			newTunnels = append(newTunnels, t)
		}
	}
	r.config.Tunnels = newTunnels
	delete(r.tunnels, tag)

	// Handle mode-specific cleanup
	if r.config.IsSingleMode() {
		// Clear active if removing the active tunnel
		if r.config.Route.Active == tag {
			r.config.Route.Active = ""
		}
	} else {
		// Update default route if needed
		if r.config.Route.Default == tag {
			r.config.Route.Default = ""
			// Set to first available tunnel
			if len(r.config.Tunnels) > 0 {
				r.config.Route.Default = r.config.Tunnels[0].Tag
			}
		}

		// Restart DNS router to pick up removed route
		if r.dnsrouter.IsActive() {
			if err := r.dnsrouter.Restart(); err != nil {
				return fmt.Errorf("failed to restart DNS router: %w", err)
			}
		}
	}

	// Save config
	if err := r.config.Save(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	return nil
}

// GetTunnel returns a tunnel by tag.
func (r *Router) GetTunnel(tag string) *Tunnel {
	return r.tunnels[tag]
}

// GetAllTunnels returns all tunnels.
func (r *Router) GetAllTunnels() map[string]*Tunnel {
	return r.tunnels
}

// GetConfig returns the current configuration.
func (r *Router) GetConfig() *config.Config {
	return r.config
}

// Reload reloads the configuration and restarts the DNS router if active.
func (r *Router) Reload() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	r.config = cfg

	// Recreate tunnels
	r.tunnels = make(map[string]*Tunnel)
	for i := range cfg.Tunnels {
		t := &cfg.Tunnels[i]
		r.tunnels[t.Tag] = NewTunnel(t)
	}

	// Restart DNS router in multi mode to pick up config changes
	if r.config.IsMultiMode() && r.dnsrouter.IsActive() {
		if err := r.dnsrouter.Restart(); err != nil {
			return fmt.Errorf("failed to restart DNS router: %w", err)
		}
	}

	return nil
}

// ensureCryptoMaterial ensures certificates or keys exist for the tunnel.
func (r *Router) ensureCryptoMaterial(cfg *config.TunnelConfig) error {
	tunnelDir := filepath.Join(config.TunnelsDir, cfg.Tag)
	if err := os.MkdirAll(tunnelDir, 0750); err != nil {
		return fmt.Errorf("failed to create tunnel directory: %w", err)
	}

	if cfg.Transport == config.TransportSlipstream {
		certInfo, err := certs.GetOrCreateInDir(tunnelDir, cfg.Domain)
		if err != nil {
			return fmt.Errorf("failed to get certificate: %w", err)
		}

		// Update slipstream config with cert paths
		if cfg.Slipstream == nil {
			cfg.Slipstream = &config.SlipstreamConfig{}
		}
		cfg.Slipstream.Cert = certInfo.CertPath
		cfg.Slipstream.Key = certInfo.KeyPath
	} else if cfg.Transport == config.TransportDNSTT {
		keyInfo, err := keys.GetOrCreateInDir(tunnelDir)
		if err != nil {
			return fmt.Errorf("failed to get keys: %w", err)
		}

		if cfg.DNSTT == nil {
			cfg.DNSTT = &config.DNSTTConfig{MTU: 1232}
		}
		cfg.DNSTT.PrivateKey = keyInfo.PrivateKeyPath
	}

	return nil
}

// SetDefaultRoute sets the default routing tunnel.
func (r *Router) SetDefaultRoute(tag string) error {
	if tag != "" {
		if _, exists := r.tunnels[tag]; !exists {
			return fmt.Errorf("tunnel %s not found", tag)
		}
	}

	r.config.Route.Default = tag

	if err := r.config.Save(); err != nil {
		return err
	}

	// Restart DNS router to pick up new default route
	if r.dnsrouter.IsActive() {
		if err := r.dnsrouter.Restart(); err != nil {
			return err
		}
	}

	return nil
}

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

// GetModeDisplayName returns a human-readable name for a mode.
func GetModeDisplayName(mode string) string {
	switch mode {
	case "single":
		return "Single-tunnel"
	case "multi":
		return "Multi-tunnel"
	default:
		return mode
	}
}
