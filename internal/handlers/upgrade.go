package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/fsutil"
	"github.com/net2share/dnstm/internal/network"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/system"
	"github.com/net2share/dnstm/internal/transport"
	"github.com/net2share/dnstm/internal/updater"
)

// upgradeSteps bring a server set up by an older dnstm in line with this
// version. They run once each, in order, as root; the state file records how
// many have run. Append new steps; never reorder or remove one. A step that
// fails is retried the next time, so each must be safe to run again.
var upgradeSteps = []upgradeStep{
	// First, as the built-in SOCKS proxy cannot start without it. It was
	// inserted before any release had upgrade steps.
	{"give the dnstm user its dnstm group", giveDnstmUserItsGroup},
	{"rename tunnels whose tags are now reserved", renameReservedTunnels},
	// Before microsocks: a failure there must not leave a DNS router taking
	// port 53 from the single-mode tunnel once the group lets it start.
	{"run the services the mode runs", matchServicesToMode},
	{"replace microsocks with the built-in SOCKS proxy", replaceMicrosocks},
	{"record the binaries older versions installed", recordOlderBinaries},
	{"rewrite the units of Shadowsocks tunnels", rewriteShadowsocksUnits},
	{"open port 53 for TCP", openPort53TCP},
	{"let older VayDNS tunnels accept both client ID sizes", acceptBothClientIDSizes},
	// Nothing to do: older versions, which would drop the config of reverse
	// tunnels, notice the step.
	{"add reverse tunnels to the config", func(UpgradeOutput) error { return nil }},
	{"show each tunnel only its own files", separateTunnels},
}

// separateTunnels gives the tunnel programs the mode binary.RunOnly and the
// units of older versions the settings of service.Separate, and restarts the
// tunnels. One that does not run with the settings, such as with a drop-in that
// needs another file in /etc/dnstm, gets its old unit back. If this was cut
// off, nobody knows which units the tunnels run with and which ran before. So
// all restart again, and all that fail get their old unit back.
func separateTunnels(out UpgradeOutput) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	// If the step cannot be recorded, it must not restart them each time.
	applied, err := upgradesApplied()
	if err == nil {
		err = saveUpgradesApplied(applied)
	}
	if err != nil {
		return err
	}
	if err := updater.MakeRunOnly(); err != nil {
		out.Info("Not every tunnel program could get its new mode: " + err.Error())
	}
	if len(cfg.Tunnels) == 0 {
		return nil
	}
	can := service.CanSeparate()
	if !can {
		out.Info("This server does not allow systemd to hide files from a service, so the tunnels still see all files in " + config.ConfigDir)
	}
	var names []string
	for i := range cfg.Tunnels {
		t := &cfg.Tunnels[i]
		name := router.GetServiceName(t.Tag)
		if program := service.Program(name); program != "" {
			if _, err := os.Stat(program); err != nil { // it may run, but cannot start again
				out.Warning(fmt.Sprintf("%s still sees all files in %s: %v", name, config.ConfigDir, err))
				continue
			}
		}
		names = append(names, name)
		if !can {
			continue
		}
		if err := service.Separate(&service.ServiceConfig{Name: name, HiddenDir: config.ConfigDir, VisiblePaths: []string{t.Dir()}, ReadOnlyPaths: configuredKeyPaths(t)}); err != nil {
			out.Warning(fmt.Sprintf("%s still sees all files in %s: %v", name, config.ConfigDir, err))
		}
	}
	if err := service.DaemonReload(); err != nil {
		return err
	}
	states := serviceStates(names)
	run := slices.DeleteFunc(names, func(name string) bool { return !states[name].Failing && !service.IsServiceRunning(name) })
	if can && len(run) > 0 {
		out.Status("The tunnels restart, so that each sees only its own files in " + config.ConfigDir)
	}
	if _, err := updater.RestartRunning(run, out.Status); err != nil {
		out.Info(err.Error())
	}

	var failed, undone []string
	var errs []error
	for down := notRunning(run); len(down) > 0; down = notRunning(run) {
		failed = append(failed, down...)
		run = slices.DeleteFunc(run, func(name string) bool { return slices.Contains(down, name) })
		down = slices.DeleteFunc(down, func(name string) bool {
			had, err := service.UndoSeparate(name, config.ConfigDir)
			errs = append(errs, err)
			return !had
		})
		if len(down) == 0 {
			continue
		}
		if err := service.DaemonReload(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		for _, name := range down { // also if systemd gave up on it
			if err := updater.Restart(name, out.Status); err != nil {
				out.Info(err.Error())
			}
		}
		undone = append(undone, down...)
	}
	// Those that still do not run failed for another reason, also before this.
	down := notRunning(failed)
	undone = slices.DeleteFunc(undone, func(name string) bool { return slices.Contains(down, name) })
	if len(undone) > 0 {
		out.Warning(fmt.Sprintf("These run only if they see all files in %s: %s. If they use a file there that you added with 'systemctl edit', move it to another place", config.ConfigDir, strings.Join(undone, ", ")))
	}
	if err := downError(down); err != nil {
		out.Info(err.Error())
	}
	return errors.Join(errs...)
}

// clientIDSize2 is the option as units have it since v0.8.0, and before that
// without quotes.
var clientIDSize2 = regexp.MustCompile(`(?m)^(ExecStart=.*) "?-clientid-size"? "?2"?( |$)`)

// acceptBothClientIDSizes takes the size out of the units of VayDNS tunnels
// that have one of 2, so that clients can use 4 bytes too. vaydns-server up
// to v0.2.9 takes 2 bytes without it, as before.
func acceptBothClientIDSizes(out UpgradeOutput) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	units, err := dropClientIDSize2(cfg, service.GetServicePath)
	// Those that systemd has not read since: from now, or from an earlier try
	// that failed below. The others must not restart each time this runs again.
	units = slices.DeleteFunc(units, func(unit string) bool {
		need, e := service.Property(unit, "NeedDaemonReload")
		return e == nil && need == "no"
	})
	if len(units) == 0 {
		return err
	}
	if e := service.DaemonReload(); e != nil {
		return errors.Join(err, e)
	}
	// The update of vaydns-server that follows restarts them. Without one, as
	// after a step that failed, it is up to this one.
	manifest, e := updater.LoadManifest()
	if e == nil && updater.IsNewer(manifest.GetVersion(string(binary.BinaryVayDNSServer)), binary.DefaultBinaries[binary.BinaryVayDNSServer].PinnedVersion) {
		return err
	}
	restarted, e := updater.RestartRunning(units, out.Status)
	if e := errors.Join(e, checkRunning(restarted)); e != nil {
		out.Info(e.Error())
	}
	return err
}

// dropClientIDSize2 edits the units, and returns those of all tunnels that
// accept both sizes. One that fails does not keep the others from theirs.
func dropClientIDSize2(cfg *config.Config, path func(unit string) string) (units []string, err error) {
	var errs []error
	for i := range cfg.Tunnels {
		t := &cfg.Tunnels[i]
		if t.Transport != config.TransportVayDNS || !t.VayDNS.AcceptsBothClientIDSizes() {
			continue
		}
		unit := router.GetServiceName(t.Tag)
		units = append(units, unit)
		if err := service.EditUnit(path(unit), func(s string) string { return clientIDSize2.ReplaceAllString(s, "$1$2") }); err != nil {
			errs = append(errs, fmt.Errorf("tunnel %s: %w", t.Tag, err))
		}
	}
	return units, errors.Join(errs...)
}

var allowPort53 = network.AllowPort53 // replaced in tests

// openPort53TCP opens port 53 for TCP too, on which the DNS router answers.
// v0.8.1 opened it for UDP alone, and told admins that they could close it. A
// failure is only a warning, as the host may manage its firewall otherwise.
func openPort53TCP(out UpgradeOutput) error {
	if err := allowPort53(); err != nil {
		out.Warning("Failed to open port 53 in the firewall: " + err.Error())
	}
	return nil
}

// rewriteShadowsocksUnits rewrites the units of the Shadowsocks tunnels and
// restarts the running ones. Up to v0.8.0, ssserver logged the sites clients
// failed to reach, and a tunnel with block_private ran while another program
// held the port of the SOCKS proxy it connects out through.
func rewriteShadowsocksUnits(out UpgradeOutput) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	var errs []error
	var restarted []string
	for _, t := range shadowsocksTunnels(cfg) {
		b, unit := cfg.GetBackendByTag(t.Backend), router.GetServiceName(t.Tag)
		if !service.IsServiceInstalled(unit) {
			continue
		}
		before, _ := os.ReadFile(service.GetServicePath(unit))
		// Keep the address it listens on: its clients may use one that
		// dnstm would not choose now.
		bind, err := transport.GeneratedBind(t)
		if err == nil {
			bind.Proxy = cfg.GetBackendByTag(config.BuiltinSocksTag)
			err = writeTunnelUnit(t, b, bind)
		} else { // no usable config file: it cannot run as it is
			err = createTunnelService(cfg, t, b, tunnelServiceMode(cfg, t))
		}
		// A later step hides files from it, and can undo that.
		if hidden, e := service.UndoSeparate(unit, config.ConfigDir); hidden || e != nil {
			err = errors.Join(err, e, service.DaemonReload())
		}
		if err != nil { // the others still get theirs
			errs = append(errs, fmt.Errorf("tunnel %s: %w", t.Tag, err))
			continue
		}
		// Unchanged when the step runs again after it failed for another.
		after, err := os.ReadFile(service.GetServicePath(unit))
		if (err == nil && bytes.Equal(before, after)) || !service.IsServiceRunning(unit) {
			continue
		}
		restarted = append(restarted, unit)
		// With block_private and no proxy it does not start, and systemd
		// keeps trying.
		if err := service.RestartService(unit); err != nil {
			out.Info(fmt.Sprintf("tunnel %s did not start: %v", t.Tag, err))
		}
	}
	if len(restarted) == 0 {
		return errors.Join(errs...)
	}
	out.Status("Restarted the Shadowsocks tunnels: their logs no longer name the sites clients fail to reach, and those with block_private run only while the SOCKS proxy does")
	if err := checkRunning(restarted); err != nil {
		out.Info(err.Error())
	}
	return errors.Join(errs...)
}

// shadowsocksTunnels returns the tunnels with a Shadowsocks backend.
func shadowsocksTunnels(cfg *config.Config) (tunnels []*config.TunnelConfig) {
	for i := range cfg.Tunnels {
		if b := cfg.GetBackendByTag(cfg.Tunnels[i].Backend); b != nil && b.Type == config.BackendShadowsocks {
			tunnels = append(tunnels, &cfg.Tunnels[i])
		}
	}
	return tunnels
}

// recordOlderBinaries lists in versions.json the binaries on disk that are
// not in it, as uninstall removes only those. Up to v0.7.1, install recorded
// the others whether it had downloaded or found them, and left out
// dnstt-server, whose version it did not know. update replaces an unknown
// version.
func recordOlderBinaries(UpgradeOutput) error {
	manifest, err := updater.LoadManifest()
	if err != nil {
		return fmt.Errorf("%s is unreadable; 'dnstm install --force' writes a new one: %w", updater.GetManifestPath(), err)
	}
	mgr := binary.NewDefaultManager()
	changed := false
	for _, def := range binary.ServerBinaries() {
		name := string(def.Type)
		if _, err := mgr.GetPath(def.Type); err == nil && manifest.GetVersion(name) == "" {
			manifest.SetVersion(name, "unknown")
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return manifest.Save()
}

type upgradeStep struct {
	name string
	run  func(out UpgradeOutput) error
}

// UpgradeOutput receives what upgrade steps report.
type UpgradeOutput interface {
	Status(msg string)
	Info(msg string)
	Warning(msg string)
}

// NoteWriter is an UpgradeOutput that writes plain lines, so upgrade notes
// can go to stderr and never mix with a command's output (config export).
type NoteWriter struct {
	W     io.Writer
	Wrote bool
}

func (n *NoteWriter) Status(msg string)  { n.Wrote = true; fmt.Fprintln(n.W, "• "+msg) }
func (n *NoteWriter) Info(msg string)    { n.Wrote = true; fmt.Fprintln(n.W, "ℹ "+msg) }
func (n *NoteWriter) Warning(msg string) { n.Wrote = true; fmt.Fprintln(n.W, "⚠ "+msg) }

// upgradeStatePath records how many upgrade steps have run. A server set up
// before upgrade steps existed has none.
var upgradeStatePath = filepath.Join(config.ConfigDir, "upgrade.json")

type upgradeState struct {
	Applied int `json:"applied"`
}

// RunPendingUpgrades runs the upgrade steps this server has not run yet. It
// does nothing unless dnstm is installed, this is root, and this binary is
// the installed one: the steps set up services that run it. Signals are held
// while steps run; RaiseHeldSignal delivers one afterwards. It warns when a
// newer dnstm has run steps this one does not have, whatever binary this is.
func RunPendingUpgrades(out UpgradeOutput) error {
	if os.Geteuid() != 0 || !config.ConfigExists() {
		return nil
	}
	if err := undoCutOffUpdate(out); err != nil {
		out.Warning("Failed to put back the programs of an update that was cut off: " + err.Error())
	}
	// Checked before the lock, so commands run while the menu changes
	// something do not wait for it.
	applied, err := upgradesApplied()
	if err == nil && applied > len(upgradeSteps) {
		// It counts steps, so only a release that adds one is noticed: a
		// release that adds config fields should add a step too.
		out.Warning("A newer dnstm has set up this server. This version drops the settings it does not know when it changes the config. To install the latest: dnstm update --force")
	}
	if !isInstalledBinary() {
		return nil
	}
	// An update or the admin may have put it there. This fails only for a file
	// that cannot be changed, and the services run with any mode.
	_ = binary.MakeRunOnly(binary.DnstmPath)
	if err != nil || applied >= len(upgradeSteps) {
		return err
	}
	// Another dnstm may be upgrading, or changing the server: wait for it.
	unlock, err := config.Lock(true, func() {
		out.Info("Waiting for another dnstm command to finish...")
	})
	if err != nil {
		return err
	}
	defer unlock()

	applied, err = upgradesApplied()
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

// isInstalledBinary reports whether this process runs binary.DnstmPath.
func isInstalledBinary() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	self, err1 := os.Stat(exe)
	installed, err2 := os.Stat(binary.DnstmPath)
	return err1 == nil && err2 == nil && os.SameFile(self, installed)
}

// startedInstalled is whether this process was binary.DnstmPath at its start.
var startedInstalled = isInstalledBinary()

// ReplacedSinceStart reports whether another dnstm was installed over the one
// this process, such as an open menu, was started from. It would write files
// as the old version knows them, losing what the new one added.
func ReplacedSinceStart() bool {
	// Not os.Executable, which keeps the path from the start.
	self, err1 := os.Stat("/proc/self/exe")
	installed, err2 := os.Stat(binary.DnstmPath)
	return startedInstalled && err1 == nil && err2 == nil && !os.SameFile(self, installed)
}

// MarkUpgradesApplied records every upgrade step as run: a new install has
// nothing to upgrade.
func MarkUpgradesApplied() error {
	return saveUpgradesApplied(len(upgradeSteps))
}

func upgradesApplied() (int, error) {
	var st upgradeState
	found, err := readJSON(upgradeStatePath, &st)
	if err != nil || !found {
		return 0, err
	}
	return st.Applied, nil
}

func saveUpgradesApplied(n int) error {
	return writeJSON(upgradeStatePath, upgradeState{Applied: n})
}

// readJSON reads path into v; a missing file is not an error.
func readJSON(path string, v any) (found bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	return true, nil
}

func writeJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, append(data, '\n'), 0644)
}

// tunnelRename is one tunnel of a rename, with its unit's state before.
type tunnelRename struct {
	Old, New         string
	Running, Enabled bool
}

// renamePlanPath holds a rename in progress, so a retry finishes it with the
// same tags and unit states.
var renamePlanPath = filepath.Join(config.ConfigDir, "upgrade-renames.json")

// renameReservedTunnels gives a new tag to tunnels whose tag dnstm now
// reserves for its own services (tunnel units are dnstm-<tag>).
func renameReservedTunnels(out UpgradeOutput) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	var plan []tunnelRename
	found, err := readJSON(renamePlanPath, &plan)
	if err != nil {
		return err
	}
	if !found {
		if plan = planRenames(cfg); len(plan) == 0 {
			return nil
		}
		// Check the renamed config before recording anything: a config
		// that is invalid for another reason must not leave a plan behind.
		scratch, err := config.Load()
		if err != nil {
			return err
		}
		if retagConfig(scratch, plan) {
			if err := scratch.Validate(); err != nil {
				return fmt.Errorf("the config with tunnels renamed is invalid: %w", err)
			}
		}
		if err := writeJSON(renamePlanPath, plan); err != nil {
			return err
		}
	}
	if err := applyRenames(out, cfg, plan); err != nil {
		return err
	}
	return os.Remove(renamePlanPath)
}

// unitRunState reports whether a unit is running and enabled; a seam for tests.
var unitRunState = func(unit string) (running, enabled bool) {
	return service.IsServiceRunning(unit), service.IsServiceEnabled(unit)
}

// planRenames picks a new tag for each tunnel with a reserved tag, and
// records its unit's state.
func planRenames(cfg *config.Config) []tunnelRename {
	var plan []tunnelRename
	for _, t := range cfg.Tunnels {
		if !config.IsReservedTag(t.Tag) {
			continue
		}
		taken := func(tag string) bool {
			return cfg.TunnelTagTaken(tag) != "" || slices.ContainsFunc(plan, func(r tunnelRename) bool { return strings.EqualFold(r.New, tag) })
		}
		running, enabled := unitRunState(router.GetServiceName(t.Tag))
		plan = append(plan, tunnelRename{
			Old:     t.Tag,
			New:     freeTunnelTag(t.Tag+"-tunnel", taken),
			Running: running,
			Enabled: enabled,
		})
	}
	return plan
}

// freeTunnelTag returns base, or base-2, base-3, ..., whichever is not taken
// and has no tunnel directory (an orphaned one must not be reused).
func freeTunnelTag(base string, taken func(string) bool) string {
	free := func(tag string) bool {
		_, err := os.Stat(filepath.Join(config.TunnelsDir, tag))
		return !taken(tag) && errors.Is(err, fs.ErrNotExist)
	}
	tag := base
	for i := 2; !free(tag); i++ {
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

// retagConfig renames the plan's tunnels still under their old tag, and the
// routes to them. It reports whether it changed anything.
func retagConfig(cfg *config.Config, plan []tunnelRename) bool {
	changed := false
	for _, r := range plan {
		if t := cfg.GetTunnelByTag(r.Old); t != nil {
			retagTunnel(t, r.New)
			changed = true
		}
		if cfg.Route.Active == r.Old {
			cfg.Route.Active = r.New
			changed = true
		}
		if cfg.Route.Default == r.Old {
			cfg.Route.Default = r.New
			changed = true
		}
	}
	return changed
}

// applyRenames carries out a rename plan: config, key directories, then
// units, which keep their enabled and running state. Each part skips what
// an earlier attempt did. Clients do not see tags, so they are unaffected.
func applyRenames(out UpgradeOutput, cfg *config.Config, plan []tunnelRename) error {
	// A tunnel removed or renamed by hand since the plan was made is left out.
	plan = slices.DeleteFunc(slices.Clone(plan), func(r tunnelRename) bool {
		return cfg.GetTunnelByTag(r.Old) == nil && cfg.GetTunnelByTag(r.New) == nil
	})
	if len(plan) == 0 {
		return nil
	}
	changed := retagConfig(cfg, plan)
	if changed {
		if err := cfg.Validate(); err != nil {
			return fmt.Errorf("the config with tunnels renamed is invalid: %w", err)
		}
	}
	for _, r := range plan {
		oldDir := filepath.Join(config.TunnelsDir, r.Old)
		if _, err := os.Stat(oldDir); err == nil {
			if err := os.Rename(oldDir, filepath.Join(config.TunnelsDir, r.New)); err != nil {
				return fmt.Errorf("failed to move the keys of tunnel %s: %w", r.Old, err)
			}
		}
	}
	if changed {
		if err := cfg.Save(); err != nil {
			return err
		}
	}

	routerUnitRestored := false
	for _, r := range plan {
		oldUnit := router.GetServiceName(r.Old)
		switch {
		case oldUnit == dnsrouter.ServiceName:
			// The tunnel's unit had replaced the DNS router's: stop it and
			// put the router's back.
			if service.IsServiceRunning(oldUnit) {
				if err := service.StopService(oldUnit); err != nil {
					return fmt.Errorf("failed to stop %s: %w", oldUnit, err)
				}
			}
			if err := dnsrouter.NewService().CreateService(); err != nil {
				return err
			}
			routerUnitRestored = true
		case service.IsServiceInstalled(oldUnit):
			if service.IsServiceRunning(oldUnit) {
				if err := service.StopService(oldUnit); err != nil {
					return fmt.Errorf("failed to stop %s: %w", oldUnit, err)
				}
			}
			if err := service.RemoveService(oldUnit); err != nil {
				return err
			}
		}

		t := cfg.GetTunnelByTag(r.New)
		if t == nil {
			return fmt.Errorf("tunnel %s (was %s) is not in the config", r.New, r.Old)
		}
		backend := cfg.GetBackendByTag(t.Backend)
		if backend == nil {
			return actions.BackendNotFoundError(t.Backend)
		}
		if err := createTunnelService(cfg, t, backend, tunnelServiceMode(cfg, t)); err != nil {
			return fmt.Errorf("tunnel %s: %w", r.New, err)
		}
		unit := router.GetServiceName(r.New)
		if r.Enabled {
			if err := service.EnableService(unit); err != nil {
				return err
			}
		}
		if r.Running {
			if err := service.StartService(unit); err != nil {
				return err
			}
		}
		out.Status(fmt.Sprintf("Renamed tunnel %s to %s: dnstm now reserves '%s' for its own services. Clients are unaffected.", r.Old, r.New, r.Old))
	}

	// The DNS router reads the tunnels from the config when it starts; in
	// single mode it does not run.
	svc := dnsrouter.NewService()
	switch {
	case cfg.IsSingleMode() && routerUnitRestored:
		return svc.Disable()
	case cfg.IsSingleMode():
		return nil
	case routerUnitRestored || svc.IsActive():
		if err := svc.Enable(); err != nil {
			return err
		}
		return svc.Restart()
	}
	return nil
}

// replaceMicrosocks moves the socks backend from microsocks to the built-in
// proxy, on the same port with the same credentials (or none), running and
// enabled as microsocks was. microsocks stays until the built-in proxy has
// started and stayed up.
func replaceMicrosocks(out UpgradeOutput) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	// The built-in proxy listens on the backend's address and needs it on
	// loopback. microsocks listened on 127.0.0.1:<proxy port> whatever the
	// backend said, so an address it would refuse never worked: use that.
	b := cfg.GetBackendByTag(config.BuiltinSocksTag)
	if b != nil && b.IsBuiltinSocks() && cfg.Proxy.Port != 0 && b.CheckBuiltinSocks() != nil {
		b.Address = fmt.Sprintf("127.0.0.1:%d", cfg.Proxy.Port)
	}
	// Saved as the proxy needs it: readable by the dnstm group only.
	if err := cfg.Save(); err != nil {
		return err
	}

	if proxy.MicrosocksInstalled() {
		running, enabled := proxy.MicrosocksRunning(), proxy.MicrosocksEnabled()
		if err := proxy.CreateService(); err != nil {
			return err
		}
		// A running microsocks is swapped for the built-in proxy on its
		// port, and kept unless that stays up. A stopped one is not checked
		// against: its port may be held by the admin's own proxy.
		if running {
			if err := proxy.StopMicrosocks(); err != nil {
				return err
			}
			err := service.StartService(proxy.ServiceName)
			if err == nil {
				err = checkRunning([]string{proxy.ServiceName})
			}
			if err != nil {
				_ = service.StopService(proxy.ServiceName)
				if serr := proxy.StartMicrosocks(); serr != nil {
					return fmt.Errorf("the built-in SOCKS proxy did not start (%v), and restarting microsocks failed too: %w", err, serr)
				}
				return fmt.Errorf("the built-in SOCKS proxy did not start, so microsocks stays: %w", err)
			}
		}
		if running || enabled {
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
		out.Status(fmt.Sprintf("Replaced microsocks with the built-in SOCKS proxy on %s (%s)", proxyAddress(cfg), state))
		if b != nil && !b.HasSocksAuth() {
			out.Info("SOCKS authentication is off, as before. To require it: dnstm backend auth -t socks --user USER --password-stdin")
		}
	}
	if m, err := updater.LoadManifest(); err == nil && m.GetVersion("microsocks") != "" {
		m.Remove("microsocks")
		if err := m.Save(); err != nil {
			return err
		}
	}
	return nil
}

// giveDnstmUserItsGroup repairs servers where an older dnstm created the
// dnstm user without a dnstm group: the services, which run with
// Group=dnstm, never started. Once the group is there, the enabled services
// the mode runs and that are not running start; one that still fails is
// reported, and does not stop the upgrade.
func giveDnstmUserItsGroup(out UpgradeOutput) error {
	repaired, created, err := system.RepairDnstmGroup(config.ConfigDir)
	if err != nil || !repaired {
		return err
	}
	if !created {
		out.Status("Made the dnstm group the dnstm user's primary group")
		return nil
	}
	out.Status("Gave the dnstm user its own dnstm group: its services could not start without it")
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	names, err := service.InstalledServices(router.ServicePrefix)
	if err != nil {
		return err
	}
	var started []string
	for _, name := range names {
		if !runsInMode(cfg, name) || !service.IsServiceEnabled(name) || service.IsServiceActive(name) {
			continue
		}
		if err := service.RestartService(name); err != nil {
			out.Info(fmt.Sprintf("%s did not start: %v", name, err))
			continue
		}
		started = append(started, name)
	}
	if err := checkRunning(started); err != nil {
		out.Info(err.Error())
	}
	return nil
}

// runsInMode reports whether the mode runs the dnstm service name: single
// mode runs only the active tunnel, never the DNS router.
func runsInMode(cfg *config.Config, name string) bool {
	if !cfg.IsSingleMode() || name == proxy.ServiceName {
		return true
	}
	return name == router.GetServiceName(cfg.Route.Active)
}

// matchServicesToMode makes the services match the mode, as older versions
// left them:
//   - In single mode, v0.7.1 started a tunnel when it was added and left the
//     previous active tunnel enabled after a switch, so such tunnels ran on
//     loopback, unused, and came back at every boot. They are stopped and
//     disabled, as is a DNS router left running, which would take port 53
//     from the active tunnel.
//   - In multi mode, v0.7.1 never enabled the DNS router, so it stayed down
//     after a reboot. It is enabled, and started if it is down while a
//     tunnel runs or is enabled (if every tunnel is stopped too, someone
//     stopped them all, and it stays stopped).
func matchServicesToMode(out UpgradeOutput) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.IsSingleMode() {
		return stopWhatSingleModeDoesNotRun(out, cfg)
	}
	return enableMultiModeRouter(out, cfg)
}

func stopWhatSingleModeDoesNotRun(out UpgradeOutput, cfg *config.Config) error {
	var stopped []string
	for _, t := range cfg.Tunnels {
		name := router.GetServiceName(t.Tag)
		if t.Tag == cfg.Route.Active || !service.IsServiceInstalled(name) {
			continue
		}
		if !service.IsServiceEnabled(name) && !service.IsServiceRunning(name) {
			continue
		}
		if err := service.StopService(name); err != nil {
			return err
		}
		if err := service.DisableService(name); err != nil {
			return err
		}
		stopped = append(stopped, t.Tag)
	}
	if len(stopped) > 0 {
		out.Status("Stopped tunnels that single mode does not run: " + strings.Join(stopped, ", "))
	}
	routerStopped := false
	if service.IsServiceInstalled(dnsrouter.ServiceName) &&
		(service.IsServiceEnabled(dnsrouter.ServiceName) || service.IsServiceRunning(dnsrouter.ServiceName)) {
		if err := service.StopService(dnsrouter.ServiceName); err != nil {
			return err
		}
		if err := service.DisableService(dnsrouter.ServiceName); err != nil {
			return err
		}
		routerStopped = true
		out.Status("Stopped the DNS router, which single mode does not run")
	}
	// The active tunnel may have lost port 53 to the router.
	active := router.GetServiceName(cfg.Route.Active)
	if routerStopped && cfg.Route.Active != "" && service.IsServiceEnabled(active) && !service.IsServiceActive(active) {
		if err := service.RestartService(active); err != nil {
			out.Info(fmt.Sprintf("%s did not start: %v", active, err))
		}
	}
	return nil
}

func enableMultiModeRouter(out UpgradeOutput, cfg *config.Config) error {
	name := dnsrouter.ServiceName
	if len(cfg.Tunnels) == 0 || !service.IsServiceInstalled(name) || service.IsServiceEnabled(name) {
		return nil
	}
	if service.IsServiceRunning(name) {
		if err := service.EnableService(name); err != nil {
			return err
		}
		out.Status("Enabled the DNS router, so it starts at boot")
		return nil
	}
	tunnelUp := false
	for _, t := range cfg.Tunnels {
		unit := router.GetServiceName(t.Tag)
		if service.IsServiceRunning(unit) || service.IsServiceEnabled(unit) {
			tunnelUp = true
			break
		}
	}
	if !tunnelUp {
		return nil
	}
	if err := service.EnableService(name); err != nil {
		return err
	}
	if err := service.StartService(name); err != nil {
		out.Info(fmt.Sprintf("Enabled the DNS router, but it did not start: %v", err))
		return nil
	}
	if err := checkRunning([]string{name}); err != nil {
		out.Info("Enabled the DNS router, but " + err.Error())
		return nil
	}
	out.Status("Started the DNS router, which was down (older versions did not start it at boot)")
	return nil
}
