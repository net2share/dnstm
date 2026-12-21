package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/updater"
)

// upgradeSteps bring a server set up by an older dnstm in line with this
// version. They run once each, in order, as root; the state file records how
// many have run. Append new steps; never reorder or remove one. A step that
// fails is retried the next time, so each must be safe to run again.
var upgradeSteps = []upgradeStep{
	{"rename tunnels whose tags are now reserved", renameReservedTunnels},
	{"replace microsocks with the built-in SOCKS proxy", replaceMicrosocks},
}

type upgradeStep struct {
	name string
	run  func(out actions.OutputWriter) error
}

// upgradeStatePath records how many upgrade steps have run. A server set up
// before upgrade steps existed has none.
var upgradeStatePath = filepath.Join(config.ConfigDir, "upgrade.json")

type upgradeState struct {
	Applied int `json:"applied"`
}

// RunPendingUpgrades runs the upgrade steps this server has not run yet. It
// does nothing unless dnstm is installed and this is root. Signals are held
// while steps run; RaiseHeldSignal delivers one afterwards.
func RunPendingUpgrades(out actions.OutputWriter) error {
	if os.Geteuid() != 0 || !config.ConfigExists() {
		return nil
	}
	// Another dnstm may be upgrading: wait for it.
	lock, err := os.OpenFile(upgradeStatePath+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}

	applied, err := upgradesApplied()
	if err != nil || applied >= len(upgradeSteps) {
		return err
	}
	defer holdSignals(heldSignals...)()
	for i := applied; i < len(upgradeSteps); i++ {
		step := upgradeSteps[i]
		if err := step.run(out); err != nil {
			return fmt.Errorf("upgrade step %d (%s) failed: %w", i+1, step.name, err)
		}
		if err := saveUpgradesApplied(i + 1); err != nil {
			return err
		}
	}
	return nil
}

// MarkUpgradesApplied records every upgrade step as run: a new install has
// nothing to upgrade.
func MarkUpgradesApplied() error {
	return saveUpgradesApplied(len(upgradeSteps))
}

func upgradesApplied() (int, error) {
	data, err := os.ReadFile(upgradeStatePath)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var st upgradeState
	if err := json.Unmarshal(data, &st); err != nil {
		return 0, fmt.Errorf("%s: %w", upgradeStatePath, err)
	}
	return st.Applied, nil
}

func saveUpgradesApplied(n int) error {
	data, err := json.Marshal(upgradeState{Applied: n})
	if err != nil {
		return err
	}
	tmp := upgradeStatePath + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0644); err != nil {
		return err
	}
	return os.Rename(tmp, upgradeStatePath)
}

// renameReservedTunnels gives a new tag to tunnels whose tag dnstm now
// reserves for its own services (tunnel units are dnstm-<tag>).
func renameReservedTunnels(out actions.OutputWriter) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	renames := make(map[string]string)
	for _, t := range cfg.Tunnels {
		if config.IsReservedTag(t.Tag) {
			renames[t.Tag] = freeTunnelTag(cfg, t.Tag+"-tunnel", renames)
		}
	}
	if len(renames) == 0 {
		return nil
	}
	return renameTunnels(out, cfg, renames)
}

// freeTunnelTag returns base, or base-2, base-3, ..., whichever no tunnel,
// pending rename or tunnel directory uses.
func freeTunnelTag(cfg *config.Config, base string, renames map[string]string) string {
	taken := func(tag string) bool {
		if cfg.GetTunnelByTag(tag) != nil {
			return true
		}
		for _, v := range renames {
			if v == tag {
				return true
			}
		}
		_, err := os.Stat(filepath.Join(config.TunnelsDir, tag))
		return err == nil
	}
	tag := base
	for i := 2; taken(tag); i++ {
		tag = fmt.Sprintf("%s-%d", base, i)
	}
	return tag
}

// retagTunnel renames t, moving the key paths inside its managed directory.
func retagTunnel(t *config.TunnelConfig, tag string) {
	oldDir := t.Dir()
	t.Tag = tag
	newDir := t.Dir()
	var paths []*string
	if t.Slipstream != nil {
		paths = append(paths, &t.Slipstream.Cert, &t.Slipstream.Key)
	}
	if t.DNSTT != nil {
		paths = append(paths, &t.DNSTT.PrivateKey)
	}
	if t.VayDNS != nil {
		paths = append(paths, &t.VayDNS.PrivateKey)
	}
	for _, p := range paths {
		if rest, ok := strings.CutPrefix(*p, oldDir+"/"); ok {
			*p = filepath.Join(newDir, rest)
		}
	}
}

// renameTunnels renames tunnels (old tag to new): their config, directory
// and unit, which keeps its enabled and running state. Clients do not see
// tags, so they are unaffected.
func renameTunnels(out actions.OutputWriter, cfg *config.Config, renames map[string]string) error {
	type unitState struct{ running, enabled bool }
	states := make(map[string]unitState, len(renames))
	for old := range renames {
		unit := router.GetServiceName(old)
		states[old] = unitState{service.IsServiceRunning(unit), service.IsServiceEnabled(unit)}
	}

	// Rename in the config first, and check the result before changing
	// anything on the system.
	for i := range cfg.Tunnels {
		if tag, ok := renames[cfg.Tunnels[i].Tag]; ok {
			retagTunnel(&cfg.Tunnels[i], tag)
		}
	}
	if tag, ok := renames[cfg.Route.Active]; ok {
		cfg.Route.Active = tag
	}
	if tag, ok := renames[cfg.Route.Default]; ok {
		cfg.Route.Default = tag
	}
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("the config with tunnels renamed is invalid: %w", err)
	}

	for old, tag := range renames {
		// A tunnel tagged dnsrouter shared its unit with the DNS router,
		// which keeps it.
		if unit := router.GetServiceName(old); unit != dnsrouter.ServiceName {
			if states[old].running {
				if err := service.StopService(unit); err != nil {
					return fmt.Errorf("failed to stop %s: %w", unit, err)
				}
			}
			if err := service.RemoveService(unit); err != nil {
				return err
			}
		}
		err := os.Rename(filepath.Join(config.TunnelsDir, old), filepath.Join(config.TunnelsDir, tag))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("failed to move the keys of tunnel %s: %w", old, err)
		}
	}
	if err := cfg.Save(); err != nil {
		return err
	}

	for old, tag := range renames {
		t := cfg.GetTunnelByTag(tag)
		backend := cfg.GetBackendByTag(t.Backend)
		if backend == nil {
			return actions.BackendNotFoundError(t.Backend)
		}
		if err := createTunnelService(t, backend, tunnelServiceMode(cfg, t)); err != nil {
			return fmt.Errorf("tunnel %s: %w", tag, err)
		}
		unit := router.GetServiceName(tag)
		if states[old].enabled {
			if err := service.EnableService(unit); err != nil {
				return err
			}
		}
		if states[old].running {
			if err := service.StartService(unit); err != nil {
				return err
			}
		}
		out.Status(fmt.Sprintf("Renamed tunnel %s to %s: dnstm now reserves '%s' for its own services. Clients are unaffected.", old, tag, old))
	}
	// The DNS router reads the tunnels from the config when it starts.
	if !cfg.IsSingleMode() && service.IsServiceRunning(dnsrouter.ServiceName) {
		return service.RestartService(dnsrouter.ServiceName)
	}
	return nil
}

// replaceMicrosocks moves the socks backend from microsocks to the built-in
// proxy, on the same port with the same credentials (or none), running if
// microsocks was.
func replaceMicrosocks(out actions.OutputWriter) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	// Rewritten as the proxy needs it: readable by the dnstm group only.
	if err := cfg.Save(); err != nil {
		return err
	}

	if proxy.MicrosocksInstalled() {
		running := proxy.MicrosocksRunning()
		if err := proxy.CreateService(); err != nil {
			return err
		}
		// Enabled before microsocks goes, so a retry knows to start it.
		if running {
			if err := service.EnableService(proxy.ServiceName); err != nil {
				return err
			}
		}
		if err := proxy.RemoveMicrosocks(); err != nil {
			return err
		}
		state := "running"
		if !running {
			state = "stopped, as microsocks was"
		}
		out.Status(fmt.Sprintf("Replaced microsocks with the built-in SOCKS proxy on port %d (%s)", cfg.Proxy.Port, state))
		if b := cfg.GetBackendByTag(config.BuiltinSocksTag); b != nil && !b.HasSocksAuth() {
			out.Info("SOCKS authentication is off, as before. To require it: dnstm backend auth -t socks --user USER --password PASSWORD")
		}
	}
	if m, err := updater.LoadManifest(); err == nil && m.GetVersion("microsocks") != "" {
		m.Remove("microsocks")
		if err := m.Save(); err != nil {
			return err
		}
	}
	if proxy.IsInstalled() && service.IsServiceEnabled(proxy.ServiceName) && !proxy.IsRunning() {
		return proxy.Start()
	}
	return nil
}
