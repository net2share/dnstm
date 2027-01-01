package handlers

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/reverse"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/updater"
)

// downloadBinaries is a seam for tests.
var downloadBinaries = updater.DownloadBinaryUpdates

// updateBinaries installs the updates, restarts what uses them, and returns
// those that are in place. The admin may be connected through one of the
// tunnels, so none may stay down because of an update: if one that runs does not
// work with a new program, the old one stays or comes back. All tunnels share
// the program, so that holds for the others too.
func updateBinaries(updates []updater.BinaryUpdate, statusFn updater.StatusFunc) (installed []updater.BinaryUpdate, err error) {
	var errs []error
	var undone []updater.BinaryUpdate
	// Until all is downloaded and checked, nothing changes, and Ctrl-C ends it.
	ready, err := downloadBinaries(updates, statusFn)
	if err != nil {
		errs = append(errs, fmt.Errorf("binary update failed: %w", err))
	}
	ready = slices.DeleteFunc(ready, func(u updater.BinaryUpdate) bool {
		err := checkSettings(u)
		if err != nil {
			undone = append(undone, u)
			errs = append(errs, err)
		}
		return err != nil
	})

	// Nothing must stop the rest halfway.
	defer holdSignals(heldSignals...)()
	ran := working(servicesOf(ready))
	for _, u := range ready {
		if err := u.Install(); err != nil {
			errs = append(errs, fmt.Errorf("binary update failed: %s: %w", u.Binary, err))
			continue
		}
		installed = append(installed, u)
	}
	services := servicesOf(installed)
	_, err = updater.RestartRunning(services, statusFn)
	errs = append(errs, err)
	down := notWorking(services)
	cause := "" // a service that did not run with a new program
	for {
		var kept, back []updater.BinaryUpdate
		for _, u := range installed {
			i := slices.IndexFunc(u.AffectedServices, func(name string) bool { return slices.Contains(down, name) && slices.Contains(ran, name) })
			if i < 0 || !u.Replaced() {
				kept = append(kept, u)
				continue
			}
			cause = cmp.Or(cause, u.AffectedServices[i])
			back = append(back, u)
			errs = append(errs, putBack(u, u.AffectedServices[i], statusFn))
		}
		if len(back) == 0 {
			break
		}
		installed, undone = kept, append(undone, back...)
		for _, name := range servicesOf(back) {
			if slices.Contains(ran, name) { // also if systemd gave up on it
				errs = append(errs, updater.Restart(name, statusFn))
			}
		}
		down = notWorking(services)
	}
	if cause != "" {
		errs = append(errs, fmt.Errorf("look for the cause with 'journalctl -u %s' before you update again", cause))
	}
	errs = append(errs, downError(down), updater.FinishBinaryUpdates(installed, undone))
	return installed, errors.Join(errs...)
}

// servicesOf returns the services that use the programs, each once.
func servicesOf(updates []updater.BinaryUpdate) (names []string) {
	for _, u := range updates {
		for _, name := range u.AffectedServices {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	return names
}

// putBack puts back the old program, as the service does not run with the new
// one, and returns that as an error.
func putBack(u updater.BinaryUpdate, name string, statusFn updater.StatusFunc) error {
	statusFn(fmt.Sprintf("%s does not run with %s %s. Putting back %s...", name, u.Binary, u.LatestVersion, oldVersion(u)))
	if err := u.PutBack(); err != nil { // the next command tries it again
		return fmt.Errorf("%s does not run with %s %s, and %s could not be put back: %w", name, u.Binary, u.LatestVersion, oldVersion(u), err)
	}
	return fmt.Errorf("%s is back at %s, because %s did not run with %s", u.Binary, oldVersion(u), name, u.LatestVersion)
}

// checkSettings reports the running tunnels whose settings the new program
// does not take.
func checkSettings(u updater.BinaryUpdate) error {
	var refused []string
	for _, name := range working(u.AffectedServices) {
		if err := u.CheckSettings(name); err != nil {
			refused = append(refused, fmt.Sprintf("tunnel '%s': %v", strings.TrimPrefix(name, router.ServicePrefix), err))
		}
	}
	if len(refused) == 0 {
		return nil
	}
	// Short, as on a phone only the last lines are in view.
	return fmt.Errorf("%s stays at %s, as %s does not start with the settings of %s\nits tunnels still run; correct the settings with 'dnstm config load <file>', then update again", u.Binary, oldVersion(u), u.LatestVersion, strings.Join(refused, "\nand of "))
}

// oldVersion names the version before the update.
func oldVersion(u updater.BinaryUpdate) string {
	if u.CurrentVersion == "" || u.CurrentVersion == "unknown" {
		return "the old version"
	}
	return u.CurrentVersion
}

// working returns the services that run and do not keep crashing.
func working(names []string) []string {
	states := serviceStates(names)
	return slices.DeleteFunc(slices.Clone(names), func(name string) bool {
		return !states[name].Active || states[name].Failing || clientEnded(name)
	})
}

// notWorking is notRunning, with the services whose vaydns-client has ended.
func notWorking(names []string) []string {
	down := notRunning(names)
	for _, name := range names {
		if !slices.Contains(down, name) && clientEnded(name) {
			down = append(down, name)
		}
	}
	return down
}

// clientEnded reports whether this is the way out of a reverse tunnel whose
// vaydns-client does not run. The service itself goes on, and tries again.
func clientEnded(name string) bool {
	tag, ok := strings.CutPrefix(name, reversesvc.ServicePrefix)
	if !ok {
		return false
	}
	s, err := readReverseState(tag)
	return err == nil && strings.HasPrefix(s.Problem, reverse.ClientEnded)
}

// undoCutOffUpdate puts back the programs of an update that was cut off, as by
// a power cut. Tunnels that run are left alone: they take the old program when
// they start the next time.
func undoCutOffUpdate(out UpgradeOutput) error {
	if !updater.CutOff() {
		return nil
	}
	unlock, err := config.Lock(false, nil)
	if err != nil {
		return nil // an update is at work
	}
	defer unlock()
	back, err := updater.UndoCutOffUpdate()
	if len(back) == 0 {
		return err
	}
	var programs, names []string
	for _, b := range back {
		programs = append(programs, string(b))
		names = append(names, updater.ServicesForBinary(b)...)
	}
	out.Warning(fmt.Sprintf("The last update was cut off. The programs from before it are back: %s. To update again, run 'dnstm update --force'", strings.Join(programs, ", ")))
	slices.Sort(names) // one can use two programs
	names = slices.Compact(names)
	run := working(names)
	_, e := updater.RestartRunning(slices.DeleteFunc(names, func(name string) bool { return slices.Contains(run, name) }), out.Status)
	return errors.Join(err, e)
}
