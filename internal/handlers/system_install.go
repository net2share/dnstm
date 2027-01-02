package handlers

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/network"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/system"
	"github.com/net2share/dnstm/internal/transport"
	"github.com/net2share/dnstm/internal/updater"
)

const installPath = binary.DnstmPath

func init() {
	actions.SetSystemHandler(actions.ActionInstall, HandleInstall)
}

// HandleInstall performs system installation.
func HandleInstall(ctx *actions.Context) error {
	force := ctx.GetBool("force")
	if !binary.CPUSupported() {
		return fmt.Errorf("this CPU cannot run dnstm's 32-bit ARM builds: they need ARMv7 with VFPv3")
	}
	// A reinstall keeps the upgrade state: steps that failed must still run.
	newInstall := !router.IsInitialized()

	// An install with binaries or the SOCKS proxy missing is finished, like
	// a reinstall: one that failed or was interrupted part way skipped the
	// steps after that point.
	if router.IsInitialized() && !force && transport.IsInstalled() && proxy.IsInstalled() {
		return fmt.Errorf("dnstm is already installed. Use --force to reinstall")
	}

	// Empty unless --mode was passed.
	modeStr := ctx.GetString("mode")
	if modeStr != "" && modeStr != "single" && modeStr != "multi" {
		return fmt.Errorf("invalid mode: %s (must be 'single' or 'multi')", modeStr)
	}
	var setMode, switchTo string
	if newInstall {
		setMode, _ = installMode(true, "", modeStr)
	} else {
		prev, err := config.Load()
		if err != nil {
			return fmt.Errorf("failed to load config: %w", err)
		}
		_, switchTo = installMode(false, prev.Route.Mode, modeStr)
		// Refuse a switch to multi mode that cannot happen (shared domains)
		// before changing anything. A switch to single picks an active
		// tunnel itself, as router mode does.
		if switchTo == "multi" {
			probe := *prev
			probe.Route.Mode = switchTo
			if err := probe.Validate(); err != nil {
				return fmt.Errorf("cannot switch to %s mode: %w", switchTo, err)
			}
		}
	}

	if ctx.IsInteractive {
		ctx.Output.BeginProgress("Install dnstm")
	} else {
		ctx.Output.Println()
	}

	ctx.Output.Info("Installing dnstm components...")

	// Step 0: Ensure dnstm binary is installed at the standard path
	newBinary, err := ensureDnstmInstalled(ctx)
	if err != nil {
		return failProgress(ctx, fmt.Errorf("failed to install dnstm binary: %w", err))
	}
	if err := binary.MakeRunOnly(installPath); err != nil {
		ctx.Output.Warning(err.Error())
	}

	// Step 1: Create dnstm user
	ctx.Output.Info("Creating dnstm user...")
	if err := system.CreateDnstmUser(); err != nil {
		return failProgress(ctx, fmt.Errorf("failed to create dnstm user: %w", err))
	}
	// One left by an older version may lack its group; a new install records
	// the upgrade step that repairs it as run.
	if _, _, err := system.RepairDnstmGroup(config.ConfigDir); err != nil {
		return failProgress(ctx, fmt.Errorf("failed to give the dnstm user its group: %w", err))
	}
	ctx.Output.Status("dnstm user ready")

	// Step 2: Initialize router
	ctx.Output.Info("Initializing router...")
	if err := router.Initialize(); err != nil {
		return failProgress(ctx, fmt.Errorf("failed to initialize router: %w", err))
	}
	ctx.Output.Status("Router initialized")
	// A new install is current: no upgrade step applies to it, even if
	// this install fails and is finished by a later one.
	if newInstall {
		if err := MarkUpgradesApplied(); err != nil {
			ctx.Output.Warning("Failed to record the upgrade state: " + err.Error())
		}
	}

	// Step 3: Set operating mode and ensure built-in backends
	cfg, err := config.Load()
	if err != nil {
		return failProgress(ctx, fmt.Errorf("failed to load config: %w", err))
	}
	if setMode != "" {
		cfg.Route.Mode = setMode
	}
	cfg.EnsureBuiltinBackends()
	if err := cfg.Save(); err != nil {
		return failProgress(ctx, fmt.Errorf("failed to save config: %w", err))
	}
	mode := cfg.Route.Mode
	if mode == "" {
		mode = "single"
	}
	ctx.Output.Status(fmt.Sprintf("Mode: %s", GetModeDisplayName(mode)))

	// Step 4: Create DNS router service
	svc := dnsrouter.NewService()
	if err := svc.CreateService(); err != nil {
		ctx.Output.Warning("DNS router service: " + err.Error())
	} else {
		ctx.Output.Status("DNS router service created")
	}

	// Step 5: Install binaries
	ctx.Output.Println()
	ctx.Output.Info("Installing transport binaries...")

	statusFn := statusTo(ctx.Output)

	redownload := ctx.GetBool("redownload")
	install := transport.EnsureInstalled
	if redownload {
		install = transport.Redownload
	}
	downloaded := map[binary.BinaryType]bool{}
	for _, bin := range binariesFor(cfg) {
		got, err := install(bin, statusFn)
		if err != nil {
			recordInstalledBinaries(ctx, downloaded)
			return failProgress(ctx, err)
		}
		downloaded[bin] = got
		if got { // at once: uninstall keeps what is not recorded
			recordInstalledBinaries(ctx, downloaded)
		}
	}
	if got, err := install(binary.BinarySSHTunUser, statusFn); err != nil {
		ctx.Output.Warning("sshtun-user: " + err.Error())
	} else {
		downloaded[binary.BinarySSHTunUser] = got
		// A copy found is kept as it is; a new one may meet sshd settings
		// an older one left.
		if got {
			recordInstalledBinaries(ctx, downloaded)
			if err := updater.RefreshSSHTunUser(statusFn); err != nil {
				ctx.Output.Warning(err.Error())
			}
		}
	}
	if note := transport.UnavailableNote(); note != "" {
		ctx.Output.Info(note)
	}

	// The built-in SOCKS proxy is dnstm itself, serving the socks backend.
	proxyErr := ensureSocksProxy(ctx, cfg, newBinary)
	if proxyErr != nil {
		ctx.Output.Warning("SOCKS proxy: " + proxyErr.Error())
	}

	// Step 6: Configure firewall
	ctx.Output.Println()
	ctx.Output.Info("Configuring firewall...")
	switch err := network.AllowPort53(); {
	case network.DetectFirewall() == network.FirewallNone:
		ctx.Output.Status("No firewall found; nothing to open")
	case err != nil:
		ctx.Output.Warning("Firewall configuration: " + err.Error())
	default:
		ctx.Output.Status("Firewall configured (port 53 UDP/TCP)")
	}

	// Step 7: Record the binaries' versions
	recordInstalledBinaries(ctx, downloaded)

	if switchTo != "" {
		ctx.Output.Info(fmt.Sprintf("Switching to %s...", GetModeDisplayName(switchTo)))
		if err := switchModeServices(ctx, cfg, switchTo); err != nil {
			return failProgress(ctx, fmt.Errorf("reinstalled, but %w", err))
		}
		ctx.Output.Status(fmt.Sprintf("Switched to %s", GetModeDisplayName(switchTo)))
		warnSharedDomains(ctx, cfg)
	} else if redownload { // a switch restarts them itself
		if err := restartTunnels(statusFn); err != nil {
			return failProgress(ctx, fmt.Errorf("reinstalled, but not every tunnel runs: %w", err))
		}
	}

	reportInstalled(ctx, cfg, proxyErr)

	// Show next steps (different for CLI vs interactive)
	if ctx.IsInteractive {
		ctx.Output.Println()
		ctx.Output.Info("Next: Select 'Backends' > 'Add' for custom backends (optional)")
		ctx.Output.Info("Next: Select 'Tunnels' > 'Add' to create a tunnel")
		ctx.Output.EndProgress()
	} else {
		ctx.Output.Println()
		ctx.Output.Info("Next: add a tunnel, in the menu ('dnstm') or with options ('dnstm tunnel add --help')")
	}

	return nil
}

// reportInstalled says that the install is done, and what would keep tunnels
// from working.
func reportInstalled(ctx *actions.Context, cfg *config.Config, proxyErr error) {
	if name, _ := dnsService(cfg); !isServiceActive(name) {
		if taken := dnsPortTaken(cfg); taken != "" && ownHolder(cfg, taken) == "" {
			ctx.Output.Warning(fmt.Sprintf("Tunnels cannot take queries: %s; stop it before you start one", taken))
		}
	}
	if proxyErr != nil {
		ctx.Output.Warning("Installation complete, but the SOCKS proxy does not run as it should: see above")
		return
	}
	ctx.Output.Success("Installation complete!")
}

// restartTunnels restarts the running tunnels, which otherwise keep the
// binaries they started with, and checks that they stay up.
func restartTunnels(statusFn updater.StatusFunc) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	var names []string
	for _, t := range cfg.Tunnels {
		names = append(names, router.GetServiceName(t.Tag))
	}
	for _, e := range cfg.Exits {
		names = append(names, reversesvc.ServiceName(e.Tag))
	}
	defer holdChange()()
	restarted, err := updater.RestartRunning(names, statusFn)
	return errors.Join(err, checkRestarted(restarted))
}

// ensureDnstmInstalled copies the running binary to installPath, unless it
// is already there, and reports whether it copied it.
func ensureDnstmInstalled(ctx *actions.Context) (bool, error) {
	currentExe, err := os.Executable()
	if err != nil {
		return false, fmt.Errorf("failed to get current executable: %w", err)
	}

	// If already running from install path, nothing to do
	if currentExe == installPath {
		ctx.Output.Status("dnstm binary already at " + installPath)
		return false, nil
	}

	// Check if install path exists and is the same file
	destInfo, err := os.Stat(installPath)
	if err == nil {
		srcInfo, err := os.Stat(currentExe)
		if err == nil && os.SameFile(srcInfo, destInfo) {
			ctx.Output.Status("dnstm binary already at " + installPath)
			return false, nil
		}
	}

	// Copy current binary to install path
	ctx.Output.Info("Installing dnstm binary to " + installPath + "...")

	src, err := os.Open(currentExe)
	if err != nil {
		return false, fmt.Errorf("failed to open source binary: %w", err)
	}
	defer src.Close()

	// Create temp file first, then rename (atomic)
	tmpPath := installPath + ".tmp"
	dst, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0755)
	if err != nil {
		return false, fmt.Errorf("failed to create destination: %w", err)
	}

	_, err = io.Copy(dst, src)
	if err := errors.Join(err, dst.Chmod(0755)); err != nil { // whatever the umask is
		dst.Close()
		os.Remove(tmpPath)
		return false, fmt.Errorf("failed to copy binary: %w", err)
	}
	dst.Close()

	// Rename temp to final (atomic on same filesystem)
	if err := os.Rename(tmpPath, installPath); err != nil {
		os.Remove(tmpPath)
		return false, fmt.Errorf("failed to install binary: %w", err)
	}

	ctx.Output.Status("dnstm binary installed to " + installPath)
	return true, nil
}

// recordInstalledBinaries brings the version manifest in line with what is
// on disk: the pinned version of each binary just downloaded; for a binary
// found already there, the version recorded before, or none, so that update
// treats it as unknown and replaces it; and no entry for a missing binary.
func recordInstalledBinaries(ctx *actions.Context, downloaded map[binary.BinaryType]bool) {
	manifest, err := updater.LoadManifest()
	if err != nil {
		ctx.Output.Warning("The version manifest is unreadable (" + err.Error() + "); starting a new one")
		manifest = updater.NewManifest()
	}
	mgr := binary.NewDefaultManager()
	for _, def := range binary.ManagedBinaries() {
		if def.PinnedVersion == "" {
			continue
		}
		name := string(def.Type)
		if downloaded[def.Type] {
			manifest.SetVersion(name, def.PinnedVersion)
		} else if _, err := mgr.GetPath(def.Type); err != nil {
			manifest.Remove(name)
		}
	}
	if err := manifest.Save(); err != nil {
		ctx.Output.Warning("Failed to save the version manifest: " + err.Error())
	}
}

// ensureSocksProxy writes the SOCKS proxy's unit and starts it, on the
// configured port or, the first time, on a free one. A running proxy is
// restarted only if its unit or the dnstm binary changed, or if it does not
// listen on that port, so its sessions survive a reinstall.
func ensureSocksProxy(ctx *actions.Context, cfg *config.Config, newBinary bool) error {
	if cfg.Proxy.Port == 0 {
		port, err := proxy.FindAvailablePort()
		if err != nil {
			return err
		}
		cfg.Proxy.Port = port
		cfg.UpdateSocksBackendPort(port)
		if err := cfg.Save(); err != nil {
			return fmt.Errorf("failed to save the proxy port: %w", err)
		}
	}
	active := service.IsServiceActive(proxy.ServiceName)
	unit := service.GetServicePath(proxy.ServiceName)
	before, _ := os.ReadFile(unit)
	if err := proxy.CreateService(); err != nil {
		return err
	}
	after, err := os.ReadFile(unit)
	b := cfg.GetBackendByTag(config.BuiltinSocksTag)
	switch {
	case !active:
		err = proxy.Start()
	case newBinary || err != nil || !bytes.Equal(before, after):
		err = proxy.Restart() // to run the new binary or unit
	case b != nil && !portInUse(b.Address): // it was started with a config that is gone
		if left := unknownTunnels(cfg); len(left) > 0 {
			return fmt.Errorf("it still has the port and login of an older config, for tunnels that run but are not in the config now: %s. Before you add a tunnel that needs it, run 'systemctl restart %s'", strings.Join(left, ", "), proxy.ServiceName)
		}
		err = proxy.Restart()
	}
	if err != nil {
		return err
	}
	// systemd reports a service that cannot start, as in some containers,
	// as started.
	if err := checkRunning([]string{proxy.ServiceName}); err != nil {
		return err
	}
	auth := "no authentication"
	if b != nil && b.HasSocksAuth() {
		auth = "user " + b.Socks.User
	}
	ctx.Output.Status(fmt.Sprintf("SOCKS proxy running on %s (%s)", proxyAddress(cfg), auth))
	return nil
}

// unknownTunnels returns the running tunnel services that the config does not
// have, as after it was lost.
func unknownTunnels(cfg *config.Config) []string {
	units, _ := router.InstalledTunnelUnits()
	return slices.DeleteFunc(units, func(name string) bool {
		return cfg.GetTunnelByTag(strings.TrimPrefix(name, router.ServicePrefix)) != nil || !isServiceActive(name)
	})
}

// binariesFor returns the programs that a server with this config needs.
func binariesFor(cfg *config.Config) []binary.BinaryType {
	return append(transport.RequiredBinaries(), updater.OnDemandFor(cfg)...)
}

// ensureUsable is a seam for tests.
var ensureUsable = transport.EnsureUsable

// installOnDemand installs the programs that not every server gets, but one
// with this config needs.
func installOnDemand(ctx *actions.Context, cfg *config.Config) error {
	for _, bin := range updater.OnDemandFor(cfg) {
		if err := installUsable(ctx, bin); err != nil {
			return err
		}
	}
	return nil
}

func installUsable(ctx *actions.Context, bin binary.BinaryType) error {
	ctx.Output.Info(fmt.Sprintf("Checking %s...", bin))
	// update and uninstall leave one alone that is not in the manifest.
	defer holdSignals(heldSignals...)()
	downloaded, err := ensureUsable(bin, ctx.Output.Info)
	if err != nil {
		return fmt.Errorf("failed to install %s: %w", bin, err)
	}
	if downloaded {
		recordInstalledBinaries(ctx, map[binary.BinaryType]bool{bin: true})
		if signalHeld() {
			return errors.New("interrupted")
		}
		ctx.Output.Status(fmt.Sprintf("%s installed", bin))
	} else {
		ctx.Output.Status(fmt.Sprintf("%s ready", bin))
	}
	return nil
}

// installMode decides the operating mode for an install. A new install
// gets the requested mode, or single. A reinstall keeps its mode (none
// means single); a different requested mode is switched to, services
// included, once everything is in place.
func installMode(newInstall bool, current, requested string) (set, switchTo string) {
	if newInstall {
		if requested == "" {
			requested = "single"
		}
		return requested, ""
	}
	if current == "" {
		current = "single"
	}
	if requested != "" && requested != current {
		return "", requested
	}
	return "", ""
}
