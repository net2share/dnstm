package service

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/net2share/dnstm/internal/fsutil"
	"github.com/net2share/dnstm/internal/syscmd"
	"golang.org/x/sys/unix"
)

// ServiceConfig contains configuration for a systemd service.
type ServiceConfig struct {
	Name           string // Service name (e.g., "dnstt-server", "slipstream-server")
	Description    string
	User           string
	Group          string
	Command        []string // Executable path followed by its arguments
	Environment    []string // NAME=value settings for the command
	ReadOnlyPaths  []string // Paths that should be read-only
	ReadWritePaths []string // Paths that should be read-write
	// InaccessiblePaths are hidden from the service; missing ones are ignored.
	InaccessiblePaths []string
	// HiddenDir, if set, is hidden from the service, except for VisiblePaths
	// and ReadOnlyPaths in it.
	HiddenDir        string
	VisiblePaths     []string
	BindToPrivileged bool // Whether service needs CAP_NET_BIND_SERVICE
	// PartOf lists dnstm services this one needs: they are started before
	// it, and it is stopped and restarted with them. That includes systemd's
	// own restart of one that crashed.
	PartOf []string
	// StopsWith is a dnstm service with which this one is stopped and
	// restarted, or "". That one starts it (PartOf, the other way round).
	StopsWith string
	// RuntimeDirectory is a directory in /run for files of the service's own,
	// or "". systemd deletes it when the service stops.
	RuntimeDirectory string
	// StopTimeout, if set, is how long the command has to stop. It stops its
	// child processes itself; those that are left are killed after it.
	StopTimeout time.Duration
	// StartCheck, if set, is a command that must succeed before each start
	// (executable path and arguments). systemd keeps retrying the start.
	StartCheck []string
}

// GetServicePath returns the systemd service file path for a service name.
func GetServicePath(serviceName string) string {
	return filepath.Join(UnitDir, serviceName+".service")
}

// RestartDelay is how long systemd waits before it restarts a service that
// exited (RestartSec=).
const RestartDelay = 5 * time.Second

// UnitDir is where dnstm writes its systemd unit files. It is a variable so
// tests can point it at a temporary directory.
var UnitDir = "/etc/systemd/system"

// InstalledServices returns the names (without ".service") of unit files in
// UnitDir whose name starts with prefix.
func InstalledServices(prefix string) ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(UnitDir, prefix+"*.service"))
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(matches))
	for _, m := range matches {
		names = append(names, strings.TrimSuffix(filepath.Base(m), ".service"))
	}
	return names, nil
}

// RunningWithoutUnit returns the names of the services starting with prefix
// that still run although their unit file was deleted.
func RunningWithoutUnit(prefix string) (names []string) {
	out, _ := syscmd.Command("systemctl", "list-units", "--plain", "--no-legend", "--full", "--state=active,activating,reloading", prefix+"*.service").Output()
	for line := range strings.Lines(string(out)) {
		for _, field := range strings.Fields(line) { // some versions put a dot before it
			if name, ok := strings.CutSuffix(field, ".service"); ok {
				if UnitMissing(name) {
					names = append(names, name)
				}
				break
			}
		}
	}
	return names
}

// UnitMissing reports whether systemd has no unit of this name, or only one
// whose file was deleted.
func UnitMissing(name string) bool {
	path := GetServicePath(name)
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	loaded, err := Property(name, "FragmentPath")
	return err == nil && (loaded == "" || loaded == path)
}

// runSystemctl executes a systemctl command and returns a formatted error on failure.
func runSystemctl(action, serviceName string) error {
	cmd := syscmd.Command("systemctl", action, serviceName)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("failed to %s service: %s: %w", action, strings.TrimSpace(string(output)), err)
	}
	return nil
}

// CreateGenericService writes the unit file for cfg and reloads systemd.
func CreateGenericService(cfg *ServiceConfig) error {
	if cfg.HiddenDir != "" {
		cfg = withLinkTargets(*cfg)
		if !CanSeparate() {
			cfg.HiddenDir = ""
		}
	}
	content, err := RenderUnit(cfg)
	if err != nil {
		return err
	}
	if err := writeUnit(GetServicePath(cfg.Name), []byte(content)); err != nil {
		return fmt.Errorf("failed to write service file: %w", err)
	}
	return DaemonReload()
}

// writeUnit replaces the unit file at path at once: an empty one, left by a
// write cut short, would count as masked. A unit that the admin masked (a link
// to /dev/null) stays masked. Another link is replaced, and never written
// through: what it leads to is the admin's file.
func writeUnit(path string, content []byte) error {
	if target, err := filepath.EvalSymlinks(path); err == nil && target == os.DevNull {
		return nil
	}
	return fsutil.WriteFileAtomic(path, content, 0644)
}

// EditUnit replaces the unit file at path with what edit makes of it. systemd
// must be reloaded then. A missing unit is left alone, and so is a link, which
// is the admin's.
func EditUnit(path string, edit func(string) string) error {
	if fi, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	} else if !fi.Mode().IsRegular() {
		return nil
	}
	old, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	edited := edit(string(old))
	if edited == string(old) {
		return nil
	}
	return writeUnit(path, []byte(edited))
}

// EnableService enables a systemd service.
func EnableService(serviceName string) error {
	return runSystemctl("enable", serviceName)
}

// DisableService disables a systemd service. If its unit is a link to a file
// kept elsewhere, which is the admin's, systemctl deletes the link as well: it
// is put back.
func DisableService(serviceName string) error {
	path := GetServicePath(serviceName)
	target, readErr := os.Readlink(path)
	err := runSystemctl("disable", serviceName)
	if readErr != nil {
		return err
	}
	switch linkErr := os.Symlink(target, path); {
	case errors.Is(linkErr, fs.ErrExist): // left alone, as a masked unit is
		return err
	case linkErr != nil:
		return errors.Join(err, fmt.Errorf("failed to put back the link %s to %s: %w", path, target, linkErr))
	}
	return errors.Join(err, DaemonReload())
}

// StartService starts a systemd service. A failed state and its start-rate
// counter are reset first: an explicit start (often one of several config
// changes in a row) must not be refused by the limit meant for crash loops.
func StartService(serviceName string) error {
	_ = runSystemctl("reset-failed", serviceName)
	return runSystemctl("start", serviceName)
}

// StopService stops a systemd service.
func StopService(serviceName string) error {
	return runSystemctl("stop", serviceName)
}

// RestartService restarts a systemd service, resetting its failed state and
// start-rate counter first (see StartService).
func RestartService(serviceName string) error {
	_ = runSystemctl("reset-failed", serviceName)
	return runSystemctl("restart", serviceName)
}

// IsServiceActive checks if a service is active.
func IsServiceActive(serviceName string) bool {
	return ActiveState(serviceName) == "active"
}

// IsServiceRunning reports whether a service is active or on its way there
// (starting, reloading, or waiting to be restarted after a crash).
func IsServiceRunning(serviceName string) bool {
	return IsRunningState(ActiveState(serviceName))
}

// GaveUp reports whether systemd gave up on a service, as it failed too often.
// One that failed when it was stopped does not count, see State.
func GaveUp(serviceName string) bool {
	return ActiveState(serviceName) == "failed" && States([]string{serviceName})[serviceName].Failing
}

// ActiveState returns the service's state as 'systemctl is-active' gives it.
func ActiveState(serviceName string) string {
	output, _ := syscmd.Command("systemctl", "is-active", serviceName).Output()
	return strings.TrimSpace(string(output))
}

// State is what systemd knows about a service at one moment.
type State struct {
	Active bool
	// Age is how long it has been active.
	Age time.Duration
	// Restarted: systemd restarted it by itself since it was last started.
	Restarted bool
	// Run identifies this run: each start gets a new one.
	Run string
	// Failing: it keeps crashing, or systemd gave up on it. One that only ended
	// with an error when it was stopped does not count.
	Failing bool
}

// Word is the state in one word, for the user.
func (s State) Word() string {
	switch {
	case s.Failing:
		return "Failing"
	case s.Active:
		return "Running"
	}
	return "Stopped"
}

// SettleTime is how long a service that systemd restarted counts as failing:
// longer than it takes to crash, wait and start again.
const SettleTime = RestartDelay + 3*time.Second

// stateProperties are what parseStates reads.
const stateProperties = "Names,ActiveState,SubState,UnitFileState,ActiveEnterTimestampMonotonic,NRestarts,InvocationID,Result,InactiveExitTimestampMonotonic,ActiveExitTimestampMonotonic,ExecMainExitTimestampMonotonic"

// States returns the state of each service, by name. One that systemd does
// not know is not active.
func States(names []string) map[string]State {
	if len(names) == 0 {
		return nil // systemctl would describe itself
	}
	args := []string{"show", "-p", stateProperties}
	for _, name := range names {
		args = append(args, name+".service")
	}
	output, _ := syscmd.Command("systemctl", args...).Output()
	var now unix.Timespec
	_ = unix.ClockGettime(unix.CLOCK_MONOTONIC, &now)
	return parseStates(string(output), time.Duration(now.Nano()))
}

// parseStates reads the output of 'systemctl show' at the monotonic time now.
func parseStates(show string, now time.Duration) map[string]State {
	states := map[string]State{}
	for _, unit := range strings.Split(show, "\n\n") {
		p := map[string]string{}
		for _, line := range strings.Split(unit, "\n") {
			key, value, _ := strings.Cut(line, "=")
			p[key] = value
		}
		since, _ := strconv.ParseInt(p["ActiveEnterTimestampMonotonic"], 10, 64)
		state := State{
			Active:    p["ActiveState"] == "active",
			Age:       now - time.Duration(since)*time.Microsecond,
			Restarted: p["NRestarts"] != "" && p["NRestarts"] != "0",
			Run:       p["InvocationID"],
		}
		switch p["ActiveState"] {
		case "active":
			state.Failing = state.Restarted && state.Age < SettleTime
		case "activating":
			state.Failing = state.Restarted || strings.HasPrefix(p["SubState"], "auto-restart")
		}
		// A unit can have several: the admin may have linked it to another.
		for _, name := range strings.Fields(p["Names"]) {
			name = strings.TrimSuffix(name, ".service")
			if p["ActiveState"] == "failed" {
				state.Failing = isEnabled(name, p["UnitFileState"]) && !wasStopped(p)
			}
			states[name] = state
		}
	}
	return states
}

// wasStopped reports whether a service that failed had been told to stop: then
// systemd calls it active no longer, and its program ends after that. If the
// program ends by itself, that comes first.
func wasStopped(p map[string]string) bool {
	at := func(event string) int64 {
		n, _ := strconv.ParseInt(p[event+"TimestampMonotonic"], 10, 64)
		return n
	}
	return p["Result"] != "start-limit-hit" && at("InactiveExit") < at("ActiveExit") && at("ActiveExit") < at("ExecMainExit")
}

// Property returns a unit property as 'systemctl show' gives it.
func Property(serviceName, property string) (string, error) {
	out, err := syscmd.Command("systemctl", "show", "-p", property, "--value", serviceName).Output()
	if err != nil {
		return "", fmt.Errorf("systemctl show %s: %w", serviceName, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// IsRunningState reports whether an ActiveState counts as running.
func IsRunningState(state string) bool {
	switch state {
	case "active", "activating", "reloading":
		return true
	}
	return false
}

// IsServiceEnabled checks if a service is enabled.
func IsServiceEnabled(serviceName string) bool {
	cmd := syscmd.Command("systemctl", "is-enabled", serviceName)
	output, _ := cmd.Output()
	return isEnabled(serviceName, strings.TrimSpace(string(output)))
}

// isEnabled reports whether a service with this unit file state starts at
// boot. A link to a file with another name is an "alias", enabled or not.
func isEnabled(serviceName, unitFileState string) bool {
	if unitFileState == "alias" {
		_, err := os.Lstat(filepath.Join(UnitDir, "multi-user.target.wants", serviceName+".service"))
		return err == nil
	}
	return unitFileState == "enabled"
}

// IsServiceInstalled checks if a service unit file exists.
func IsServiceInstalled(serviceName string) bool {
	_, err := os.Stat(GetServicePath(serviceName))
	return err == nil
}

// GetServiceLogs returns recent logs of the services, by time. Each line has
// this server's name if hostname is set.
func GetServiceLogs(lines int, hostname bool, services ...string) (string, error) {
	args := []string{"-n", fmt.Sprintf("%d", lines), "--no-pager"}
	for _, name := range services {
		args = append(args, "-u", name)
	}
	if !hostname {
		if output, err := syscmd.Command("journalctl", append(args, "--no-hostname")...).CombinedOutput(); err == nil {
			return string(output), nil
		} // an old one may not know the option
	}
	cmd := syscmd.Command("journalctl", args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("failed to get logs: %w", err)
	}
	return string(output), nil
}

// RemoveService disables a service and deletes its unit file. Disabling
// first removes the [Install] links too; otherwise a unit recreated under the
// same name would come back enabled and start at boot.
func RemoveService(serviceName string) error {
	_ = runSystemctl("disable", serviceName)
	servicePath := GetServicePath(serviceName)
	if err := os.Remove(servicePath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to remove service file: %w", err)
	}
	return DaemonReload()
}

// DaemonReload reloads systemd daemon.
func DaemonReload() error {
	if out, err := syscmd.Command("systemctl", "daemon-reload").CombinedOutput(); err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return fmt.Errorf("systemctl daemon-reload: %s (%w)", msg, err)
		}
		return fmt.Errorf("systemctl daemon-reload: %w", err)
	}
	return nil
}
