package router

import (
	"errors"
	"fmt"
	"time"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/network"
	"github.com/net2share/dnstm/internal/notice"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/transport"
)

// Mode and tunnel switches resolve everything they need (backends, bind
// addresses, the external IP, and each unit's command line with its binary
// and key paths) before they stop anything, and return on the
// first failure. They do not roll back themselves: callers run them inside a
// snapshot of the config and services and restore it on error. A failure
// before anything was touched wraps ErrNotApplied, so there is nothing to
// restore.

// ErrNotApplied marks a switch that failed before changing anything.
var ErrNotApplied = errors.New("nothing was changed")

func notApplied(err error) error {
	return fmt.Errorf("%w (%w)", err, ErrNotApplied)
}

// SwitchMode switches the operating mode of dnstm.
func (r *Router) SwitchMode(newMode string) error {
	if r.config.Route.Mode == newMode {
		return nil
	}

	switch newMode {
	case "single":
		return r.switchToSingleMode()
	case "multi":
		return r.switchToMultiMode()
	default:
		return notApplied(fmt.Errorf("unknown mode: %s", newMode))
	}
}

// SingleModeTunnel returns the tag of the tunnel that a switch to single mode
// makes the active one, or "" without tunnels.
func SingleModeTunnel(cfg *config.Config) string {
	if cfg.GetTunnelByTag(cfg.Route.Active) != nil {
		return cfg.Route.Active
	}
	for _, t := range cfg.Tunnels {
		if t.IsEnabled() {
			return t.Tag
		}
	}
	if len(cfg.Tunnels) > 0 {
		return cfg.Tunnels[0].Tag
	}
	return ""
}

// switchToSingleMode transitions from multi to single mode.
func (r *Router) switchToSingleMode() error {
	active := SingleModeTunnel(r.config)

	var unit *pendingUnit
	if active != "" {
		var err error
		if unit, err = r.prepareUnit(active, ServiceModeSingle); err != nil {
			return notApplied(err)
		}
	}

	// Stop the DNS router (Stop also disables it) and every tunnel.
	if err := r.stopDNSRouter(); err != nil {
		return err
	}
	for _, tunnel := range r.tunnels {
		if err := tunnel.Stop(); err != nil {
			return fmt.Errorf("failed to stop tunnel %s: %w", tunnel.Tag, err)
		}
	}
	if err := waitForPort53(); err != nil {
		return err
	}
	allowPort53()

	r.config.Route.Mode = "single"
	r.config.Route.Active = active
	for i := range r.config.Tunnels {
		enabled := r.config.Tunnels[i].Tag == active
		r.config.Tunnels[i].Enabled = &enabled
	}
	if unit != nil {
		if err := unit.write(); err != nil {
			return err
		}
	}
	if err := r.config.Save(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	if active != "" {
		if err := r.GetTunnel(active).Start(); err != nil {
			return fmt.Errorf("failed to start tunnel %s: %w", active, err)
		}
	}
	return nil
}

// CheckMultiMode refuses a switch to multi mode if two tunnels have the same
// domain. DNS names ignore case.
func CheckMultiMode(cfg *config.Config) error {
	if a, b, domain := config.SameDomain(cfg.Tunnels); a != nil {
		return fmt.Errorf("cannot switch to multi-mode: tunnels '%s' and '%s' share the same domain '%s'", a.Tag, b.Tag, domain)
	}
	return nil
}

// switchToMultiMode transitions from single to multi mode.
func (r *Router) switchToMultiMode() error {
	if err := CheckMultiMode(r.config); err != nil {
		return notApplied(err)
	}

	units := make([]*pendingUnit, 0, len(r.config.Tunnels))
	for _, t := range r.config.Tunnels {
		u, err := r.prepareUnit(t.Tag, ServiceModeMulti)
		if err != nil {
			return notApplied(err)
		}
		units = append(units, u)
	}

	// Stop the single-mode tunnel (and a stray DNS router) so the DNS router
	// can take port 53.
	if err := r.stopDNSRouter(); err != nil {
		return err
	}
	for _, tunnel := range r.tunnels {
		if err := tunnel.Stop(); err != nil {
			return fmt.Errorf("failed to stop tunnel %s: %w", tunnel.Tag, err)
		}
	}
	if err := waitForPort53(); err != nil {
		return err
	}
	allowPort53()

	r.config.Route.Mode = "multi"
	for i := range r.config.Tunnels {
		enabled := true
		r.config.Tunnels[i].Enabled = &enabled
	}
	if r.config.Route.Default == "" && len(r.config.Tunnels) > 0 {
		r.config.Route.Default = r.config.Route.Active
		if r.config.GetTunnelByTag(r.config.Route.Default) == nil {
			r.config.Route.Default = r.config.Tunnels[0].Tag
		}
	}
	for _, u := range units {
		if err := u.write(); err != nil {
			return err
		}
	}
	if err := r.config.Save(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	if !r.dnsrouter.IsServiceInstalled() {
		if err := r.dnsrouter.CreateService(); err != nil {
			return fmt.Errorf("failed to create DNS router service: %w", err)
		}
	}
	return r.startTunnelsAndDNSRouter() // all are enabled above
}

// SwitchActiveTunnel makes tag the active tunnel in single mode. Switching to
// the tunnel that is already active restarts it if it is not running.
func (r *Router) SwitchActiveTunnel(tag string) error {
	if !r.config.IsSingleMode() {
		return notApplied(fmt.Errorf("switch is only available in single mode; use 'dnstm router mode single' first"))
	}

	newTunnel := r.GetTunnel(tag)
	if newTunnel == nil {
		return notApplied(fmt.Errorf("tunnel '%s' does not exist", tag))
	}
	current := r.config.Route.Active
	if current == tag && newTunnel.IsActive() && !service.UnitMissing(newTunnel.ServiceName) {
		return nil
	}

	newUnit, err := r.prepareUnit(tag, ServiceModeSingle)
	if err != nil {
		return notApplied(err)
	}
	var oldUnit *pendingUnit
	if current != tag && r.config.GetTunnelByTag(current) != nil {
		if oldUnit, err = r.prepareUnit(current, ServiceModeMulti); err != nil {
			return notApplied(err)
		}
	}

	if err := r.stopDNSRouter(); err != nil {
		return err
	}
	// Rewriting a unit stops its tunnel first (also one in a crash loop), so
	// rebinding the old tunnel to loopback frees port 53.
	if oldUnit != nil {
		if err := oldUnit.write(); err != nil {
			return err
		}
	}
	if err := newUnit.write(); err != nil {
		return err
	}
	if err := waitForPort53(); err != nil {
		return err
	}
	allowPort53()

	for i := range r.config.Tunnels {
		t := &r.config.Tunnels[i]
		switch t.Tag {
		case tag:
			enabled := true
			t.Enabled = &enabled
		case current:
			enabled := false
			t.Enabled = &enabled
		}
	}
	r.config.Route.Active = tag
	if err := r.config.Save(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	// Start also enables the systemd service.
	if err := newTunnel.Start(); err != nil {
		return fmt.Errorf("failed to start tunnel %s: %w", tag, err)
	}
	return nil
}

// stopDNSRouter stops (and disables) the DNS router if it is installed:
// before a switch to single mode or of the active tunnel (it would hold
// port 53), or before multi mode starts it afresh.
func (r *Router) stopDNSRouter() error {
	if !r.dnsrouter.IsPresent() {
		return nil
	}
	if err := r.dnsrouter.Stop(); err != nil {
		return fmt.Errorf("failed to stop DNS router: %w", err)
	}
	return nil
}

// pendingUnit is a tunnel unit to regenerate, planned before anything stops.
type pendingUnit struct {
	tag  string
	plan *transport.TunnelBuildResult
}

func (r *Router) prepareUnit(tag string, mode ServiceMode) (*pendingUnit, error) {
	t := r.config.GetTunnelByTag(tag)
	if t == nil {
		return nil, fmt.Errorf("tunnel '%s' does not exist", tag)
	}
	opts, err := NewServiceGenerator().GetBindOptions(r.config, t, mode)
	if err != nil {
		return nil, fmt.Errorf("tunnel '%s': %w", tag, err)
	}
	return r.planUnit(t, opts)
}

func (r *Router) planUnit(t *config.TunnelConfig, opts *transport.BuildOptions) (*pendingUnit, error) {
	b := r.config.GetBackendByTag(t.Backend)
	if b == nil {
		return nil, fmt.Errorf("backend '%s' not found for tunnel '%s'", t.Backend, t.Tag)
	}
	plan, err := transport.NewBuilder().PlanTunnelService(t, b, opts)
	if err != nil {
		return nil, fmt.Errorf("tunnel '%s': failed to build service: %w", t.Tag, err)
	}
	return &pendingUnit{tag: t.Tag, plan: plan}, nil
}

// write regenerates the unit; a running tunnel is stopped first.
func (u *pendingUnit) write() error {
	if err := u.plan.ReplaceService(GetServiceName(u.tag)); err != nil {
		return fmt.Errorf("tunnel '%s': %w", u.tag, err)
	}
	return nil
}

// waitForPort53 waits for port 53 on the external address to be free after
// dnstm's own services stopped. Whatever else holds it is reported, never
// killed: it may be unrelated to dnstm.
func waitForPort53() error {
	if network.WaitForPortAvailable(53, 10*time.Second) {
		return nil
	}
	ip, _ := network.GetExternalIP()
	if holders := network.PortHolders(53, ip); holders != "" {
		return fmt.Errorf("port 53 is in use by %s; stop it and try again", holders)
	}
	if err := network.CheckUDPPort(53); err != nil {
		return fmt.Errorf("port 53 is not available: %w", err)
	}
	return fmt.Errorf("port 53 is not available")
}

// allowPort53 opens port 53 in the firewall; a failure is only a warning, as
// the host may manage its firewall otherwise.
func allowPort53() {
	if err := network.AllowPort53(); err != nil {
		notice.Warnf("failed to open port 53 in the firewall: %v", err)
	}
}
