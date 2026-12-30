package updater

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/syscmd"
	"github.com/net2share/dnstm/internal/version"
	"github.com/net2share/go-corelib/binman"
)

// UpdateOptions configures the update behavior.
type UpdateOptions struct {
	SelfOnly     bool // Only update dnstm
	BinariesOnly bool // Only update transport binaries
}

// UpdateReport contains information about available updates.
type UpdateReport struct {
	DnstmUpdate   *VersionInfo
	NewMajor      string // newest dnstm release, if of a later major version; never installed
	BinaryUpdates []BinaryUpdate
	Warnings      []string
}

// VersionInfo contains version details.
type VersionInfo struct {
	Current string
	Latest  string
}

// BinaryUpdate contains update information for a binary.
type BinaryUpdate struct {
	Binary           binary.BinaryType
	CurrentVersion   string
	LatestVersion    string
	AffectedServices []string
}

// HasUpdates returns true if there are any available updates.
func (r *UpdateReport) HasUpdates() bool {
	return r.DnstmUpdate != nil || len(r.BinaryUpdates) > 0
}

// StatusFunc is a callback for reporting status messages.
type StatusFunc func(message string)

// Notice says that a new major version exists, or is empty.
func (r *UpdateReport) Notice() string {
	if r.NewMajor == "" {
		return ""
	}
	return fmt.Sprintf("dnstm %s, a new major version, is out. Update does not install it; see https://github.com/net2share/dnstm/releases/tag/%s", r.NewMajor, r.NewMajor)
}

// getReleases is a variable so tests can replace it.
var getReleases = binman.GetLatestReleaseOfMajor

// CheckForUpdates checks for available updates without applying them.
func CheckForUpdates(currentDnstmVersion string, opts UpdateOptions) (*UpdateReport, error) {
	report := &UpdateReport{}

	// Check dnstm updates
	if !opts.BinariesOnly {
		ofMajor, newest, err := getReleases("net2share/dnstm", version.Major)
		if err == nil && newest == nil {
			err = errors.New("no releases found")
		}
		if newest != nil && binman.CompareVersions(newest.TagName, fmt.Sprintf("v%d", version.Major+1)) >= 0 {
			report.NewMajor = newest.TagName
		}
		if err != nil {
			report.Warnings = append(report.Warnings,
				fmt.Sprintf("Failed to check dnstm version: %v", err))
		} else if ofMajor != nil && IsNewer(currentDnstmVersion, ofMajor.TagName) {
			report.DnstmUpdate = &VersionInfo{
				Current: currentDnstmVersion,
				Latest:  ofMajor.TagName,
			}
		}
	}

	// Check binary updates
	if !opts.SelfOnly {
		manifest, err := LoadManifest()
		if err != nil {
			manifest = NewManifest()
		}

		report.BinaryUpdates = checkBinaryUpdates(manifest)
	}

	return report, nil
}

// checkBinaryUpdates compares installed versions against pinned versions in the codebase.
func checkBinaryUpdates(manifest *VersionManifest) []BinaryUpdate {
	var updates []BinaryUpdate
	mgr := binary.NewDefaultManager()

	for _, def := range binary.ManagedBinaries() {
		binType := def.Type
		if def.PinnedVersion == "" {
			continue
		}
		if binType == binary.BinaryVayDNSClient && !needsVayDNSClient(manifest) {
			continue
		}

		// A binary that is not on disk is unknown, whatever the manifest
		// says, so update installs it.
		currentVersion := manifest.GetVersion(string(binType))
		if _, err := mgr.GetPath(binType); err != nil {
			currentVersion = ""
		}

		if IsNewer(currentVersion, def.PinnedVersion) {
			affectedServices := GetActiveServicesForBinary(binType)
			updates = append(updates, BinaryUpdate{
				Binary:           binType,
				CurrentVersion:   currentVersion,
				LatestVersion:    def.PinnedVersion,
				AffectedServices: affectedServices,
			})
		}
	}

	return updates
}

// needsVayDNSClient reports whether vaydns-client is dnstm's to update: it
// installed it, or a reverse tunnel needs it.
func needsVayDNSClient(manifest *VersionManifest) bool {
	if manifest.GetVersion(string(binary.BinaryVayDNSClient)) != "" {
		return true
	}
	cfg, err := loadConfig()
	return err == nil && len(cfg.Exits) > 0
}

// PerformSelfUpdate installs dnstm latestVersion at binary.DnstmPath after
// checking it against the release's checksum. The services that run the
// dnstm binary (DnstmServices) keep the old one until restarted.
func PerformSelfUpdate(latestVersion string, statusFn StatusFunc) error {
	if !binary.CPUSupported() {
		return fmt.Errorf("no dnstm release runs on this CPU: the 32-bit ARM builds need ARMv7 with VFPv3")
	}
	asset := fmt.Sprintf("https://github.com/net2share/dnstm/releases/download/{version}/dnstm-%s-%s", runtime.GOOS, binary.ReleaseArch())
	return binman.SelfUpdate(binman.SelfUpdateConfig{
		Repo:               "net2share/dnstm",
		URLPattern:         asset,
		ChecksumURLPattern: asset + ".sha256",
		TargetPath:         binary.DnstmPath,
		StatusFn:           binman.StatusFunc(statusFn),
	}, latestVersion)
}

// DnstmServices are the services that run the dnstm binary itself.
func DnstmServices() []string {
	reverse, _ := reversesvc.Installed() // it fails only for a bad pattern
	if cfg, err := loadConfig(); err == nil {
		// One that is not in the config cannot run.
		for _, tag := range reversesvc.Strays(cfg) {
			reverse = slices.DeleteFunc(reverse, func(name string) bool { return name == reversesvc.ServiceName(tag) })
		}
	}
	return append([]string{dnsrouter.ServiceName, proxy.ServiceName}, reverse...)
}

// InstallBinaryUpdates installs every update, recording each in the
// manifest as soon as it is in place, and returns the services that use an
// updated binary, each once; they keep the old binary until restarted.
// Services keep running meanwhile: a binary is replaced (atomically) only
// once it has downloaded and verified, so a failure leaves it as it was.
// Every update is attempted; the error lists all that failed.
func InstallBinaryUpdates(updates []BinaryUpdate, statusFn StatusFunc) (affected []string, err error) {
	manifest, _ := LoadManifest()
	if manifest == nil {
		manifest = NewManifest()
	}
	mgr := binary.NewDefaultManager()

	var errs []error
	var saveErr error
	for _, update := range updates {
		status(statusFn, "Updating %s to %s...", update.Binary, update.LatestVersion)
		if err := mgr.DownloadVersion(update.Binary, update.LatestVersion); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", update.Binary, err))
			continue
		}
		manifest.SetVersion(string(update.Binary), update.LatestVersion)
		if err := manifest.Save(); err != nil && saveErr == nil {
			saveErr = fmt.Errorf("failed to save the version manifest: %w", err)
		}
		if update.Binary == binary.BinarySSHTunUser {
			if err := RefreshSSHTunUser(statusFn); err != nil {
				errs = append(errs, err)
			}
		}
		for _, name := range update.AffectedServices {
			if !slices.Contains(affected, name) {
				affected = append(affected, name)
			}
		}
	}
	return affected, errors.Join(append(errs, saveErr)...)
}

// RefreshSSHTunUser has the sshtun-user dnstm just installed bring the sshd
// configuration, users and fail2ban jail it set up to its own version, as its installer
// does after an update. On a server where sshtun-user never configured sshd
// it changes nothing.
func RefreshSSHTunUser(statusFn StatusFunc) error {
	path := binary.NewDefaultManager().InstalledPath(binary.BinarySSHTunUser)
	// Its output goes to a file, not a pipe, and it runs in its own process
	// group: if dnstm is interrupted, it still reloads sshd and repairs the
	// users. Writing to a pipe dnstm no longer reads would kill it.
	out, err := os.CreateTemp("", "dnstm-sshtun-user-*.log")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	defer out.Close()
	cmd := syscmd.Command(path, "configure", "--refresh")
	cmd.Stdout, cmd.Stderr = out, out
	done := make(chan error, 1)
	go func() { done <- cmd.Run() }()
	var runErr error
	select {
	case runErr = <-done:
	case <-time.After(5 * time.Second):
		// Its output comes only at the end.
		status(statusFn, "Waiting for sshtun-user to update sshd, users and fail2ban; with many banned addresses this takes minutes...")
		runErr = <-done
	}
	output, _ := os.ReadFile(out.Name())
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if line != "" {
			status(statusFn, "sshtun-user: %s", line)
		}
	}
	if runErr != nil {
		return fmt.Errorf("sshtun-user was updated, but could not bring what it set up (sshd, users, fail2ban) up to date (%v); fix the cause its output gives, then run 'sshtun-user configure --refresh'", runErr)
	}
	return nil
}

func status(statusFn StatusFunc, format string, args ...any) {
	if statusFn != nil {
		statusFn(fmt.Sprintf(format, args...))
	}
}

// RestartRunning restarts those of the services that are running (a
// stopped or missing one is left alone) and returns them.
func RestartRunning(names []string, statusFn StatusFunc) (restarted []string, err error) {
	var errs []error
	for _, name := range names {
		if !service.IsServiceRunning(name) {
			continue
		}
		status(statusFn, "Restarting %s...", name)
		if err := service.RestartService(name); err != nil {
			errs = append(errs, fmt.Errorf("restarting %s failed: %w", name, err))
			continue
		}
		restarted = append(restarted, name)
	}
	return restarted, errors.Join(errs...)
}
