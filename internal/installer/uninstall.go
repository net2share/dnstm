package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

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
	"github.com/net2share/dnstm/internal/updater"
)

// transportBinaries are the binaries install puts in /usr/local/bin.
var transportBinaries = []string{
	"/usr/local/bin/dnstt-server",
	"/usr/local/bin/slipstream-server",
	"/usr/local/bin/ssserver",
	"/usr/local/bin/sshtun-user",
	"/usr/local/bin/vaydns-server",
}

// PerformFullUninstall removes all dnstm components from the system. Every
// step runs even if an earlier one failed; the failures are returned at the
// end, with the progress view (interactive) still open.
func PerformFullUninstall(output actions.OutputWriter, isInteractive bool) error {
	if isInteractive {
		output.BeginProgress("Uninstall")
	} else {
		output.Println()
	}

	output.Info("Performing full uninstall...")

	var errs []error
	report := func(done string, what string, err error) {
		if err != nil {
			output.Warning(fmt.Sprintf("%s: %v", what, err))
			errs = append(errs, fmt.Errorf("%s: %w", what, err))
			return
		}
		output.Status(done)
	}
	const totalSteps = 7

	// Tunnels are found by their unit files, not the config, which may be
	// missing or unreadable.
	output.Step(1, totalSteps, "Removing all tunnels...")
	report("Tunnels removed", "tunnels", removeTunnelUnits())

	output.Step(2, totalSteps, "Removing DNS router service...")
	report("DNS router service removed", "DNS router service", stopThenRemove(dnsrouter.ServiceName, dnsrouter.NewService().Remove))

	output.Step(3, totalSteps, "Removing SOCKS proxy service...")
	proxyErr := stopThenRemove(proxy.ServiceName, proxy.Remove)
	// Older versions leave microsocks on servers not yet upgraded.
	manifest, manifestErr := updater.LoadManifest()
	if manifestErr != nil {
		output.Warning(fmt.Sprintf("%s is unreadable, so no binary is removed: %v", updater.GetManifestPath(), manifestErr))
	}
	listed := manifest != nil && manifest.GetVersion("microsocks") != ""
	if proxy.MicrosocksIsOurs() || listed && !proxy.MicrosocksInstalled() {
		proxyErr = errors.Join(proxyErr, proxy.RemoveMicrosocks())
	} else if proxy.MicrosocksInstalled() {
		output.Info("Kept the microsocks service: dnstm did not set it up")
	}
	report("SOCKS proxy service removed", "SOCKS proxy service", proxyErr)

	// The configuration goes last, as it says what dnstm added.
	var kept []string
	output.Step(4, totalSteps, "Removing firewall rules...")
	unmarked, err := network.RemovePort53Rules()
	kept = append(kept, unmarked...)
	report("Firewall rules removed", "firewall rules", err)

	output.Step(5, totalSteps, "Removing transport binaries...")
	var binErrs []error
	if err := updater.RemoveWorkDir(); err != nil {
		binErrs = append(binErrs, err)
	}
	for _, bin := range binariesOf(manifest) {
		if manifest == nil || manifest.GetVersion(filepath.Base(bin)) == "" {
			if _, err := os.Lstat(bin); err == nil {
				kept = append(kept, "rm "+bin)
			}
			continue
		}
		if err := os.Remove(bin); err != nil && !errors.Is(err, fs.ErrNotExist) {
			binErrs = append(binErrs, err)
		}
	}
	report("Binaries removed", "binaries", errors.Join(binErrs...))

	output.Step(6, totalSteps, "Removing dnstm user...")
	report("User removed", "dnstm user", system.RemoveDnstmUser())

	output.Step(7, totalSteps, "Removing configuration directory...")
	report("Configuration removed", "configuration", removeConfig(config.ConfigDir, err != nil || len(binErrs) > 0))

	if len(kept) > 0 {
		output.Info("Kept, as dnstm has no record of adding them. To remove them, if nothing else needs them:")
		for _, cmd := range kept {
			output.Println("  " + cmd)
		}
	}

	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("uninstall incomplete: %w\nFix the cause and run 'dnstm uninstall --force' again", err)
	}

	output.Success("Uninstallation complete!")
	if len(kept) == 0 {
		output.Info("All dnstm components have been removed.")
	}
	output.Info("Note: The dnstm binary is still available for reinstallation.")
	output.Info("      To fully remove: rm /usr/local/bin/dnstm")

	if sshTunnelsSetUp() {
		output.Info("The SSH setup made with SSH Tunnel Users is still there, with any users it created. To remove it, install dnstm again and use SSH Tunnel Users.")
	}

	if isInteractive {
		output.EndProgress()
	} else {
		output.Println()
	}
	return nil
}

// binariesOf returns the binaries that uninstall looks after. vaydns-client is
// one only if dnstm installed it, for a reverse tunnel: any other is not even
// worth a word.
func binariesOf(manifest *updater.VersionManifest) []string {
	client := string(binary.BinaryVayDNSClient)
	if manifest == nil || manifest.GetVersion(client) == "" {
		return transportBinaries
	}
	return append(slices.Clone(transportBinaries), filepath.Join(binary.DefaultInstallDir, client))
}

// sshTunnelFiles are the sshd settings that sshtun-user writes.
var sshTunnelFiles = "/etc/ssh/sshd_config.d/99-tunnel-*.conf"

// sshTunnelsSetUp reports whether sshtun-user has set up this server.
func sshTunnelsSetUp() bool {
	files, _ := filepath.Glob(sshTunnelFiles)
	return len(files) > 0
}

// removeConfig removes dir. With keepRecords, what says which binaries and
// firewall rules are dnstm's stays, for a second run after a failure.
func removeConfig(dir string, keepRecords bool) error {
	if !keepRecords {
		return os.RemoveAll(dir)
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	errs := []error{err}
	for _, e := range entries {
		if e.Name() != updater.VersionManifestFile && e.Name() != network.FirewalldMarksFile {
			errs = append(errs, os.RemoveAll(filepath.Join(dir, e.Name())))
		}
	}
	return errors.Join(errs...)
}

// removeTunnelUnits stops and removes every dnstm unit except the DNS router
// and the SOCKS proxy, which have their own steps.
func removeTunnelUnits() error {
	names, err := router.InstalledTunnelUnits()
	if err != nil {
		return err
	}
	reverse, err := reversesvc.Installed()
	if err != nil {
		return err
	}
	reverse = append(reverse, service.RunningWithoutUnit(reversesvc.ServicePrefix)...)
	var errs []error
	// These first: a tunnel would stop its own without waiting for it.
	for _, name := range append(reverse, names...) {
		if err := stopThenRemove(name, func() error { return service.RemoveService(name) }); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

// stopThenRemove stops a running unit, then removes it. A unit that cannot
// be stopped keeps its file, so running uninstall again retries it.
func stopThenRemove(name string, remove func() error) error {
	if service.IsServiceRunning(name) {
		if err := service.StopService(name); err != nil {
			return err
		}
	}
	return remove()
}
