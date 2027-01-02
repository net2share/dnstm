package updater

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/syscmd"
)

// BinDir is where the programs are. It is a variable so tests can point it at a
// temporary directory.
var BinDir = binary.DefaultInstallDir

// Seams for tests.
var (
	download = func(dir string, u BinaryUpdate) error {
		return binary.NewManager(dir).DownloadVersion(u.Binary, u.LatestVersion)
	}
	// execStart returns the command line of a service, or nil if it is not
	// known for sure: systemd shows variables as they are written, and no
	// quotes. Only an admin's own changes have these.
	execStart = func(name string) []string {
		changes, err := service.Property(name, "DropInPaths")
		if err != nil {
			return nil
		}
		for _, path := range strings.Fields(changes) {
			if text, err := os.ReadFile(path); err != nil || strings.Contains(string(text), "ExecStart") {
				return nil
			}
		}
		show, _ := service.Property(name, "ExecStart")
		_, argv, _ := strings.Cut(show, "argv[]=")
		argv, _, _ = strings.Cut(argv, " ; ")
		if strings.Contains(argv, "$") {
			return nil
		}
		return strings.Fields(argv)
	}
)

// workDir is where an update keeps the programs it has downloaded ("new") and
// those it has replaced ("old"). It is beside the programs, so that each
// changes its place with one rename. While one is in "old", nobody knows yet
// whether the new one runs.
func workDir(sub string) string { return filepath.Join(BinDir, ".dnstm-update", sub) }

// RemoveWorkDir deletes what an update that was cut off has left.
func RemoveWorkDir() error { return os.RemoveAll(workDir("")) }

func (u BinaryUpdate) path() string    { return filepath.Join(BinDir, string(u.Binary)) }
func (u BinaryUpdate) newPath() string { return filepath.Join(workDir("new"), string(u.Binary)) }
func (u BinaryUpdate) oldPath() string { return filepath.Join(workDir("old"), string(u.Binary)) }

// DownloadBinaryUpdates downloads the programs, and returns the updates that
// are ready for Install, with the services that run them now. It changes
// nothing that a tunnel runs, so it may be interrupted. Every update is
// attempted; the error lists all that failed.
func DownloadBinaryUpdates(updates []BinaryUpdate, statusFn StatusFunc) (ready []BinaryUpdate, err error) {
	// It names the tunnels to restart, and to look at afterwards.
	if _, err := loadConfig(); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no program is replaced while the config cannot be read; correct %s, then update again: %w", config.GetConfigPath(), err)
	}
	var errs []error
	for _, u := range updates {
		status(statusFn, "Updating %s to %s...", u.Binary, u.LatestVersion)
		if u.Binary == binary.BinarySSHTunUser { // no service runs it
			errs = append(errs, updateSSHTunUser(u, statusFn))
			continue
		}
		if err := download(workDir("new"), u); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", u.Binary, err))
			continue
		}
		ready = append(ready, u)
	}
	// A download can take long, and so can the question before it.
	for i := range ready {
		ready[i].AffectedServices = GetActiveServicesForBinary(ready[i].Binary)
	}
	return ready, errors.Join(errs...)
}

// updateSSHTunUser installs sshtun-user, and has it update what it set up.
func updateSSHTunUser(u BinaryUpdate, statusFn StatusFunc) error {
	if err := download(BinDir, u); err != nil {
		return fmt.Errorf("%s: %w", u.Binary, err)
	}
	return errors.Join(record(func(m *VersionManifest) { m.SetVersion(string(u.Binary), u.LatestVersion) }), RefreshSSHTunUser(statusFn))
}

// checkTimeout is how long a program has to check its settings. It is a
// variable for tests.
var checkTimeout = 10 * time.Second

// CheckSettings asks the downloaded program whether it starts with the options
// of a service. Only vaydns-server can tell (since v0.4.1); it opens no port
// and writes nothing. Without an answer, the look after the restart decides.
func (u BinaryUpdate) CheckSettings(name string) error {
	argv := execStart(name)
	// Another path comes from DNSTM_VAYDNS_SERVER_PATH: that program stays.
	if u.Binary != binary.BinaryVayDNSServer || len(argv) == 0 || argv[0] != u.path() {
		return nil
	}
	if _, err := os.Stat(u.path()); err != nil {
		return nil // nothing that could stay
	}
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	var stderr strings.Builder
	cmd := syscmd.CommandContext(ctx, u.newPath(), append([]string{"-check"}, argv[1:]...)...)
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil || ctx.Err() != nil {
		return nil
	}
	said, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n")
	if _, msg, ok := strings.Cut(said, " level=fatal msg="); ok {
		if text, err := strconv.Unquote(msg); err == nil {
			said = text
		}
	}
	if said == "" {
		return err
	}
	return errors.New(said)
}

// Install puts the downloaded program in the place of the old one, which it
// keeps. At every moment, one of the two is there.
func (u BinaryUpdate) Install() error {
	if err := os.MkdirAll(workDir("old"), 0750); err != nil {
		return err
	}
	// A second name for the file needs no space on the disk.
	if err := os.Link(u.path(), u.oldPath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(u.newPath(), u.path()); err != nil {
		os.Remove(u.oldPath())
		return err
	}
	return nil
}

// Replaced reports whether there is an old program to put back.
func (u BinaryUpdate) Replaced() bool {
	_, err := os.Lstat(u.oldPath())
	return err == nil
}

// PutBack puts the old program in its place again.
func (u BinaryUpdate) PutBack() error { return os.Rename(u.oldPath(), u.path()) }

// undoneKey is the entry in the manifest for the version of a program that an
// update has tried in vain.
func undoneKey(b binary.BinaryType) string { return string(b) + " (did not work)" }

// FinishBinaryUpdates deletes the programs that installed has replaced, and
// records what is in place now, and what was tried in vain.
func FinishBinaryUpdates(installed, undone []BinaryUpdate) error {
	// These first: if this is cut off, the next update installs the same
	// again. The other way round, it would take the old program for the new.
	for _, u := range installed {
		os.Remove(u.oldPath())
	}
	os.RemoveAll(workDir("new"))
	os.Remove(workDir("old")) // stays if a program could not be put back
	os.Remove(workDir(""))
	if len(installed)+len(undone) == 0 {
		return nil
	}
	return record(func(m *VersionManifest) {
		for _, u := range installed {
			m.SetVersion(string(u.Binary), u.LatestVersion)
			m.Remove(undoneKey(u.Binary))
		}
		for _, u := range undone {
			m.SetVersion(undoneKey(u.Binary), u.LatestVersion)
		}
	})
}

// MakeRunOnly gives the mode binary.RunOnly to the tunnel programs that dnstm has
// installed.
func MakeRunOnly() error {
	manifest, err := LoadManifest()
	if err != nil {
		return err
	}
	var errs []error
	for _, def := range binary.ManagedBinaries() {
		if def.Type != binary.BinarySSHTunUser && manifest.GetVersion(string(def.Type)) != "" {
			errs = append(errs, binary.MakeRunOnly(filepath.Join(BinDir, string(def.Type))))
		}
	}
	return errors.Join(errs...)
}

func record(change func(*VersionManifest)) error {
	manifest, _ := LoadManifest()
	if manifest == nil {
		manifest = NewManifest()
	}
	change(manifest)
	if err := manifest.Save(); err != nil {
		return fmt.Errorf("failed to save the version manifest: %w", err)
	}
	return nil
}

// UndoCutOffUpdate puts back the programs that an update had replaced when it
// was cut off, as by a power cut, and returns them: nobody has seen whether the
// new ones run. Call it with the lock, or an update may be at work.
func UndoCutOffUpdate() (back []binary.BinaryType, err error) {
	old, err := os.ReadDir(workDir("old"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, e := range old {
		u := BinaryUpdate{Binary: binary.BinaryType(e.Name())}
		if err := u.PutBack(); err != nil {
			return back, err
		}
		back = append(back, u.Binary)
	}
	if len(back) == 0 {
		return nil, RemoveWorkDir()
	}
	err = record(func(m *VersionManifest) {
		for _, b := range back {
			// An older dnstm may have updated in between. Then the next update
			// would take this one for the new one.
			if !IsNewer(m.GetVersion(string(b)), binary.DefaultBinaries[b].PinnedVersion) {
				m.SetVersion(string(b), "unknown")
			}
		}
	})
	return back, errors.Join(err, RemoveWorkDir())
}

// CutOff reports whether an update is at work or was cut off.
func CutOff() bool {
	_, err := os.Lstat(workDir(""))
	return err == nil
}
