package updater

import (
	"errors"
	"fmt"
	"runtime"
	"slices"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/go-corelib/binman"
)

// UpdateOptions configures the update behavior.
type UpdateOptions struct {
	Force        bool // Skip confirmation prompts
	SelfOnly     bool // Only update dnstm
	BinariesOnly bool // Only update transport binaries
	DryRun       bool // Check only, don't update
}

// UpdateReport contains information about available updates.
type UpdateReport struct {
	DnstmUpdate   *VersionInfo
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

// UpdateCount returns the total number of available updates.
func (r *UpdateReport) UpdateCount() int {
	count := len(r.BinaryUpdates)
	if r.DnstmUpdate != nil {
		count++
	}
	return count
}

// StatusFunc is a callback for reporting status messages.
type StatusFunc func(message string)

// GetDnstmLatestVersion fetches the latest dnstm release version from GitHub.
func GetDnstmLatestVersion() (string, error) {
	release, err := binman.GetLatestRelease("net2share/dnstm")
	if err != nil {
		return "", err
	}
	return release.TagName, nil
}

// CheckForUpdates checks for available updates without applying them.
func CheckForUpdates(currentDnstmVersion string, opts UpdateOptions) (*UpdateReport, error) {
	report := &UpdateReport{}

	// Check dnstm updates
	if !opts.BinariesOnly {
		latestDnstm, err := GetDnstmLatestVersion()
		if err != nil {
			report.Warnings = append(report.Warnings,
				fmt.Sprintf("Failed to check dnstm version: %v", err))
		} else if IsNewer(currentDnstmVersion, latestDnstm) {
			report.DnstmUpdate = &VersionInfo{
				Current: currentDnstmVersion,
				Latest:  latestDnstm,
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

	binariesToCheck := []binary.BinaryType{
		binary.BinarySlipstreamServer,
		binary.BinarySSServer,
		binary.BinaryMicrosocks,
		binary.BinarySSHTunUser,
		binary.BinaryVayDNSServer,
	}

	for _, binType := range binariesToCheck {
		def, ok := binary.GetDef(binType)
		if !ok || def.SkipUpdate || def.PinnedVersion == "" || !binary.IsSupported(binType) {
			continue
		}

		currentVersion := manifest.GetVersion(string(binType))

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

// PerformSelfUpdate installs dnstm latestVersion at binary.DnstmPath after
// checking it against the release's checksum, then restarts the services
// that run the dnstm binary, if they are running, and returns those.
func PerformSelfUpdate(latestVersion string, statusFn StatusFunc) (restarted []string, err error) {
	asset := fmt.Sprintf("https://github.com/net2share/dnstm/releases/download/{version}/dnstm-%s-%s", runtime.GOOS, releaseArch())
	err = binman.SelfUpdate(binman.SelfUpdateConfig{
		Repo:               "net2share/dnstm",
		URLPattern:         asset,
		ChecksumURLPattern: asset + ".sha256",
		TargetPath:         binary.DnstmPath,
		StatusFn:           binman.StatusFunc(statusFn),
	}, latestVersion)
	if err != nil {
		return nil, err
	}
	restarted, err = restartRunning([]string{dnsrouter.ServiceName}, func(format string, args ...any) {
		if statusFn != nil {
			statusFn(fmt.Sprintf(format, args...))
		}
	})
	if err != nil {
		return restarted, fmt.Errorf("dnstm updated, but %w", err)
	}
	return restarted, nil
}

// releaseArch is the architecture in dnstm's release asset names.
func releaseArch() string {
	if runtime.GOARCH == "arm" {
		return "armv7"
	}
	return runtime.GOARCH
}

// PerformBinaryUpdates installs every update, recording each in the
// manifest as soon as it is in place, then restarts once each running
// service that uses an updated binary, and returns those it restarted.
// Services keep running during the downloads: a binary is replaced
// (atomically) only once it has downloaded and verified, so a failure
// leaves it and its services as they were. Every update is attempted; the
// error lists all that failed.
func PerformBinaryUpdates(updates []BinaryUpdate, statusFn StatusFunc) (restarted []string, err error) {
	status := func(format string, args ...any) {
		if statusFn != nil {
			statusFn(fmt.Sprintf(format, args...))
		}
	}

	manifest, _ := LoadManifest()
	if manifest == nil {
		manifest = NewManifest()
	}
	mgr := binary.NewDefaultManager()

	var errs []error
	var toRestart []string
	for _, update := range updates {
		status("Updating %s to %s...", update.Binary, update.LatestVersion)
		if err := mgr.DownloadVersion(update.Binary, update.LatestVersion); err != nil {
			status("Failed to update %s: %v", update.Binary, err)
			errs = append(errs, fmt.Errorf("%s: %w", update.Binary, err))
			continue
		}
		manifest.SetVersion(string(update.Binary), update.LatestVersion)
		if err := manifest.Save(); err != nil {
			errs = append(errs, fmt.Errorf("failed to save the version manifest: %w", err))
		}
		for _, name := range update.AffectedServices {
			if !slices.Contains(toRestart, name) {
				toRestart = append(toRestart, name)
			}
		}
	}

	restarted, rerr := restartRunning(toRestart, status)
	return restarted, errors.Join(append(errs, rerr)...)
}

// restartRunning restarts those of the services that are running (a
// stopped or missing one is left alone) and returns them.
func restartRunning(names []string, status func(string, ...any)) (restarted []string, err error) {
	var errs []error
	for _, name := range names {
		if !service.IsServiceRunning(name) {
			continue
		}
		status("Restarting %s...", name)
		if err := service.RestartService(name); err != nil {
			errs = append(errs, fmt.Errorf("restarting %s failed: %w", name, err))
			continue
		}
		restarted = append(restarted, name)
	}
	return restarted, errors.Join(errs...)
}
