package handlers

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"syscall"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/syscmd"
	"github.com/net2share/dnstm/internal/ui"
	"github.com/net2share/dnstm/internal/updater"
	"github.com/net2share/dnstm/internal/version"
	"github.com/net2share/go-corelib/tui"
)

func init() {
	actions.SetSystemHandler(actions.ActionUpdate, HandleUpdate)
}

// HandleUpdate handles the update action.
func HandleUpdate(ctx *actions.Context) error {
	force := ctx.GetBool("force")
	selfOnly := ctx.GetBool("self")
	binariesOnly := ctx.GetBool("binaries")
	checkOnly := ctx.GetBool("check")
	if selfOnly && binariesOnly {
		return actions.NewActionError("--self and --binaries cannot be used together",
			"Use one of them, or neither to update both")
	}
	// A missing binary is put back on a server that is set up; elsewhere
	// update would install binaries and create /etc/dnstm for nothing.
	if err := CheckRequirements(ctx, !config.ConfigExists(), false); err != nil {
		return err
	}

	opts := updater.UpdateOptions{
		SelfOnly:     selfOnly,
		BinariesOnly: binariesOnly,
	}

	currentVersion := version.Version

	// Phase 1: Check for updates (in progress view for TUI)
	if ctx.IsInteractive {
		ctx.Output.BeginProgress("Update")
	}
	ctx.Output.Info("Checking for updates...")

	report, err := updater.CheckForUpdates(currentVersion, opts)
	if err != nil {
		if ctx.IsInteractive {
			ctx.Output.EndProgress()
		}
		return fmt.Errorf("failed to check for updates: %w", err)
	}

	// A part of the check that failed is reported whatever else was found.
	for _, w := range report.Warnings {
		ctx.Output.Warning(w)
	}
	checkFailed := len(report.Warnings) > 0
	unfinished := unfinishedInstall(ctx.IsInteractive)
	if unfinished != "" {
		ctx.Output.Warning(unfinished)
	}
	notice := report.Notice()
	if notice != "" {
		ctx.Output.Info(notice)
	}

	if !report.HasUpdates() {
		// Not "up to date": scripts must be able to tell the two apart.
		if checkFailed {
			return failProgress(ctx, errors.New("could not check for a new dnstm release"))
		}
		ctx.Output.Status("Everything is up to date")
		if ctx.IsInteractive {
			ctx.Output.EndProgress()
		}
		return nil
	}

	// Display available updates
	displayUpdateReport(ctx, report)
	if report.DnstmUpdate != nil && !binariesOnly && !selfOnly {
		ctx.Output.Info(newPinsNote)
	}

	// If dry-run, stop here
	if checkOnly {
		if ctx.IsInteractive {
			ctx.Output.EndProgress()
		}
		return nil
	}

	// Confirm updates
	if !force {
		if ctx.IsInteractive {
			ctx.Output.DismissProgress()
			summary := formatUpdateSummary(report)
			// The progress view with these closes for the dialog.
			if unfinished != "" {
				summary += "\n\n" + unfinished
			}
			if notice != "" {
				summary += "\n\n" + notice
			}
			if checkFailed {
				summary += "\n\n" + strings.Join(report.Warnings, "\n")
			}
			confirm, err := ui.RunConfirm(tui.ConfirmConfig{
				Title:       "Install updates?",
				Description: summary,
			})
			if err != nil {
				return err
			}
			if !confirm {
				return nil
			}
		} else {
			ctx.Output.Info("Run with --force to install updates")
			return nil
		}
	}

	// Phase 2: Perform updates (in progress view for TUI)
	if ctx.IsInteractive {
		ctx.Output.BeginProgress("Updating")
	} else {
		ctx.Output.Println()
	}

	statusFn := statusTo(ctx.Output)

	// The admin may be connected through a tunnel, and a slow download may take
	// longer than that lasts.
	defer holdSignals(syscall.SIGHUP, syscall.SIGPIPE)()
	var errs []error
	var restart []string
	selfUpdated := false
	if report.DnstmUpdate != nil && !binariesOnly {
		if err := updater.PerformSelfUpdate(report.DnstmUpdate.Latest, statusFn); err != nil {
			errs = append(errs, fmt.Errorf("self-update failed: %w", err))
		} else {
			selfUpdated = true
			restart = append(restart, updater.DnstmServices()...)
		}
	}
	// After a self-update the new dnstm installs the binaries, by its own
	// pins (below).
	if len(report.BinaryUpdates) > 0 && !selfOnly && !selfUpdated {
		installed, err := updateBinaries(report.BinaryUpdates, statusFn)
		errs = append(errs, err)
		warnAfterUpdate(ctx, installed)
	}

	// A dropped session or Ctrl-C must not stop the upgrade steps or the
	// restarts halfway.
	release := holdSignals(heldSignals...)
	if selfUpdated {
		err := runNewUpgrades(ctx)
		errs = append(errs, err)
		// The new version would retry failed steps before its update.
		switch {
		case selfOnly:
		case err == nil:
			errs = append(errs, runNewBinaryUpdate(ctx))
		default:
			errs = append(errs, errors.New("the binary updates were skipped; run 'dnstm update --force' again"))
		}
		if err != nil || !config.ConfigExists() { // the new version may not be able to read the config either
			restart, err = restartable(restart)
			errs = append(errs, err)
		}
	}
	restarted, err := updater.RestartRunning(restart, statusFn)
	errs = append(errs, err, checkRestarted(restarted))
	release()

	if err := errors.Join(errs...); err != nil {
		if checkFailed {
			ctx.Output.Warning("The check was incomplete too: " + incompleteCheck(report))
		}
		if selfUpdated {
			ctx.Output.Info(fmt.Sprintf("dnstm itself was updated to %s; restart it to use the new version", report.DnstmUpdate.Latest))
		}
		if ctx.IsInteractive {
			if selfUpdated {
				// This menu is the old version, so it must exit too.
				ctx.Output.Error(err.Error())
				ctx.Output.EndProgress()
				return actions.ErrRestartRequired
			}
		}
		return failProgress(ctx, err)
	}

	if checkFailed {
		ctx.Output.Warning("The updates found were installed, but the check was incomplete: " +
			incompleteCheck(report) + ". Run 'dnstm update' again later")
	} else {
		ctx.Output.Success("Update completed successfully")
	}

	// If dnstm itself was updated, the menu must exit so the user runs the
	// new version.
	if selfUpdated {
		ctx.Output.Info("Please restart dnstm to use the new version")
		if ctx.IsInteractive {
			ctx.Output.EndProgress()
			return actions.ErrRestartRequired
		}
		return nil
	}

	if ctx.IsInteractive {
		ctx.Output.EndProgress()
	}
	return nil
}

// restartable returns the services that can restart after an update of dnstm.
// They read the config when they start, so a broken one would end them: then it
// returns none, and an error that names those that run.
func restartable(names []string) ([]string, error) {
	if _, err := config.Load(); err == nil {
		return names, nil
	}
	names = slices.DeleteFunc(names, func(name string) bool { return !service.IsServiceRunning(name) })
	if len(names) == 0 {
		return nil, nil
	}
	return nil, fmt.Errorf("these still run the old version, as they do not start if the config cannot be read: %s. Correct %s, then run 'systemctl restart %s'",
		strings.Join(names, ", "), config.GetConfigPath(), strings.Join(names, " "))
}

// warnAfterUpdate names the tunnels with a setting that suits a new
// vaydns-server less than the one before.
func warnAfterUpdate(ctx *actions.Context, updates []updater.BinaryUpdate) {
	if !slices.ContainsFunc(updates, func(u updater.BinaryUpdate) bool { return u.Binary == binary.BinaryVayDNSServer }) {
		return
	}
	if cfg, err := config.Load(); err == nil {
		warnQueueSettings(ctx, cfg)
	}
}

// statusTo returns a func that reports the steps of a download or restart.
func statusTo(out actions.OutputWriter) func(msg string) {
	return func(msg string) {
		if strings.HasSuffix(msg, "...") { // begun, not done
			out.Info(msg)
			return
		}
		out.Status(msg)
	}
}

// InstallUnfinished reports whether an install stopped before it set up the
// SOCKS proxy, which update does not make up for.
func InstallUnfinished() bool {
	cfg, err := config.Load()
	if err != nil || proxy.IsInstalled() || proxy.MicrosocksInstalled() {
		return false
	}
	b := cfg.GetBackendByTag(config.BuiltinSocksTag)
	return b != nil && b.IsBuiltinSocks()
}

// unfinishedInstall says that an install did not finish, if so.
func unfinishedInstall(interactive bool) string {
	switch {
	case !InstallUnfinished():
		return ""
	case interactive:
		return "The built-in SOCKS proxy is not set up: an earlier install did not finish. Choose Install in the main menu to finish it"
	}
	return "The built-in SOCKS proxy is not set up: an earlier install did not finish. Run 'dnstm install' to finish it"
}

// incompleteCheck joins the report's warnings into one clause.
func incompleteCheck(report *updater.UpdateReport) string {
	s := strings.Join(report.Warnings, "; ")
	if s != "" {
		s = strings.ToLower(s[:1]) + s[1:]
	}
	return s
}

// newPinsNote says that the binary versions listed are this version's pins.
const newPinsNote = "After updating itself, dnstm updates the binaries to the versions the new release pins."

// formatUpdateSummary builds a summary string of available updates for the confirm dialog.
func formatUpdateSummary(report *updater.UpdateReport) string {
	var lines []string
	if report.DnstmUpdate != nil {
		lines = append(lines, fmt.Sprintf("dnstm: %s → %s", report.DnstmUpdate.Current, report.DnstmUpdate.Latest))
	}
	for _, u := range report.BinaryUpdates {
		current := u.CurrentVersion
		if current == "" {
			current = "(unknown)"
		}
		lines = append(lines, fmt.Sprintf("%s: %s → %s", u.Binary, current, u.LatestVersion))
		if u.Undone {
			lines = append(lines, undoneNote(u))
		}
	}
	var restarts []string
	for _, u := range report.BinaryUpdates {
		for _, name := range u.AffectedServices {
			if name = strings.TrimPrefix(name, router.ServicePrefix); !slices.Contains(restarts, name) {
				restarts = append(restarts, name)
			}
		}
	}
	if len(restarts) > 0 {
		lines = append(lines, "", "Restarts, which disconnects clients for a moment: "+strings.Join(restarts, ", "))
	}
	if report.DnstmUpdate != nil {
		// dnstm's own services restart too. One paragraph: it must fit on a phone.
		lines = append(lines, "", newPinsNote+" Clients of any tunnel may be disconnected for a moment.")
	}
	return strings.Join(lines, "\n")
}

// undoneNote says that the update did not work the last time.
func undoneNote(u updater.BinaryUpdate) string {
	return fmt.Sprintf("tried before: a tunnel did not work with %s, so the old version stayed", u.LatestVersion)
}

// displayUpdateReport shows available updates to the user.
func displayUpdateReport(ctx *actions.Context, report *updater.UpdateReport) {
	ctx.Output.Println()
	ctx.Output.Info("Available updates:")

	if report.DnstmUpdate != nil {
		ctx.Output.Status(fmt.Sprintf("dnstm: %s -> %s",
			report.DnstmUpdate.Current,
			report.DnstmUpdate.Latest))
	}

	for _, update := range report.BinaryUpdates {
		current := update.CurrentVersion
		if current == "" {
			current = "(unknown)"
		}
		ctx.Output.Status(fmt.Sprintf("%s: %s -> %s",
			update.Binary,
			current,
			update.LatestVersion))

		if len(update.AffectedServices) > 0 {
			ctx.Output.Info(fmt.Sprintf("  will restart: %s", strings.Join(update.AffectedServices, ", ")))
		}
		if update.Undone {
			ctx.Output.Info("  " + undoneNote(update))
		}
	}
}

// runNewUpgrades runs the upgrade steps of the new dnstm binary, which
// bring this server in line with it, and shows what they report.
func runNewUpgrades(ctx *actions.Context) error {
	// In its own process group, like every child: a held signal must not
	// reach it.
	// Under this update's lock, which it waits for otherwise.
	cmd := syscmd.Command(binary.DnstmPath, "apply-upgrades")
	cmd.Env = append(os.Environ(), config.LockHeldEnv())
	out, err := cmd.CombinedOutput()
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line != "" {
			ctx.Output.Println(line)
		}
	}
	if err != nil {
		return fmt.Errorf("the new version's upgrade steps failed (%v); they are retried by the next dnstm command", err)
	}
	return nil
}

// ApplyUpgrades is what runNewUpgrades runs. It also fails if this version
// cannot read the config, as the update then restarts services that need it.
func ApplyUpgrades(out UpgradeOutput) error {
	if err := RunPendingUpgrades(out); err != nil || !config.ConfigExists() {
		return err
	}
	_, err := config.Load()
	return err
}

// runNewBinaryUpdate has the new dnstm install the binary updates its own
// pins call for, and restart the services they affect. Its output is shown
// as it comes.
func runNewBinaryUpdate(ctx *actions.Context) error {
	ctx.Output.Info("Updating binaries with the new version...")
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	// In its own process group, like every child: a held signal must not
	// reach it.
	cmd := syscmd.Command(binary.DnstmPath, "update", "--binaries", "--force")
	cmd.Env = append(os.Environ(), config.LockHeldEnv())
	cmd.Stdout, cmd.Stderr = w, w
	err = cmd.Start()
	w.Close()
	if err != nil {
		return fmt.Errorf("could not run the new version to update the binaries: %w", err)
	}
	streamLines(r, func(line string) {
		if line = strings.TrimRight(line, " "); strings.TrimSpace(line) != "" {
			ctx.Output.Println(line)
		}
	})
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("the new version's binary update failed (%v): do what its output above says; for a failed download, run 'dnstm update --force' again", err)
	}
	return nil
}

// streamLines calls fn for each line read from r, of any length, until r
// ends: a child writing to r never blocks on a full pipe.
func streamLines(r io.Reader, fn func(string)) {
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadString('\n')
		if line = strings.TrimRight(line, "\r\n"); line != "" {
			fn(line)
		}
		if err != nil {
			return
		}
	}
}

// checkRestarted checks the services an update restarted. With the SOCKS
// proxy among them, that includes the running tunnels that need it. It stops
// none that wait for the proxy: they start by themselves once it runs.
func checkRestarted(names []string) error {
	cfg, err := config.Load()
	if err != nil {
		return checkRunning(names)
	}
	for i := range cfg.Tunnels {
		if t := &cfg.Tunnels[i]; cfg.IsReverse(t) && slices.Contains(names, reversesvc.ServiceName(t.Tag)) && !slices.Contains(names, router.GetServiceName(t.Tag)) {
			names = append(names, router.GetServiceName(t.Tag)) // restarted with it
		}
	}
	if slices.Contains(names, proxy.ServiceName) {
		for _, t := range proxiedTunnels(cfg, servicesToRun(cfg)) {
			if name := router.GetServiceName(t.Tag); !slices.Contains(names, name) && service.IsServiceRunning(name) {
				names = append(names, name)
			}
		}
	}
	return checkRunning(names)
}
