package transport

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/syscmd"
	"github.com/net2share/go-corelib/binman"
)

// StatusFunc is a callback for reporting installation status messages.
type StatusFunc func(message string)

// transportServers maps each transport to its server binary.
var transportServers = []struct {
	t      config.TransportType
	binary binary.BinaryType
}{
	{config.TransportVayDNS, binary.BinaryVayDNSServer},
	{config.TransportSlipstream, binary.BinarySlipstreamServer},
	{config.TransportDNSTT, binary.BinaryDNSTTServer},
}

// RequiredBinaries returns the server binaries install puts in place that
// this platform has builds for. sshtun-user is installed apart: a failure
// there is only a warning.
func RequiredBinaries() []binary.BinaryType {
	var bins []binary.BinaryType
	for _, def := range binary.ServerBinaries() {
		if def.Type != binary.BinarySSHTunUser {
			bins = append(bins, def.Type)
		}
	}
	return bins
}

// Available reports, as an error, that a transport has no build for this
// platform.
func Available(t config.TransportType) error {
	for _, tr := range transportServers {
		if tr.t == t && !binary.IsSupported(tr.binary) {
			return fmt.Errorf("%s is not available on %s: its server has no build for this platform", config.GetTransportTypeDisplayName(t), binary.Platform())
		}
	}
	return nil
}

// BackendAvailable reports, as an error, that a backend type cannot be used
// on this platform: Shadowsocks needs Slipstream, the only transport that
// carries it.
func BackendAvailable(b config.BackendType) error {
	if b != config.BackendShadowsocks {
		return nil
	}
	if err := Available(config.TransportSlipstream); err != nil {
		return fmt.Errorf("a Shadowsocks backend needs Slipstream, which is not available on %s", binary.Platform())
	}
	if !binary.IsSupported(binary.BinarySSServer) {
		return fmt.Errorf("the Shadowsocks server (ssserver) is not available on %s: it has no build for this platform", binary.Platform())
	}
	return nil
}

// UnavailableNote says which transports this platform has no builds for,
// or returns "" when it has them all.
func UnavailableNote() string {
	var names []string
	for _, tr := range transportServers {
		if !binary.IsSupported(tr.binary) {
			names = append(names, config.GetTransportTypeDisplayName(tr.t))
		}
	}
	if len(names) == 0 {
		return ""
	}
	return fmt.Sprintf("%s: no builds for %s, so not offered on this server", strings.Join(names, " and "), binary.Platform())
}

// EnsureTransportBinariesInstalled installs the server binary of a
// transport. It returns the binary if it downloaded it, or "".
func EnsureTransportBinariesInstalled(t config.TransportType) (binary.BinaryType, error) {
	if err := Available(t); err != nil {
		return "", err
	}
	for _, tr := range transportServers {
		if tr.t == t {
			downloaded, err := EnsureInstalled(tr.binary, nil)
			if err != nil || !downloaded {
				return "", err
			}
			return tr.binary, nil
		}
	}
	return "", nil
}

// EnsureInstalled downloads binType at its pinned version unless a copy of
// it is found, reporting through statusFn, which may be nil. It reports
// whether it downloaded one: a copy found is kept as it is, whatever its
// version.
func EnsureInstalled(binType binary.BinaryType, statusFn StatusFunc) (downloaded bool, err error) {
	mgr := binary.NewDefaultManager()
	if _, err := mgr.GetPath(binType); err == nil {
		if statusFn != nil {
			statusFn(fmt.Sprintf("%s already installed", binType))
		}
		return false, nil
	}
	if statusFn != nil {
		statusFn(downloading(binType))
	}
	if _, err := mgr.EnsureInstalled(binType); err != nil {
		return false, err
	}
	if statusFn != nil {
		statusFn(fmt.Sprintf("%s installed", binType))
	}
	return true, nil
}

// downloading is what is reported before a download, which can take minutes.
func downloading(binType binary.BinaryType) string {
	return fmt.Sprintf("Downloading %s %s...", binType, binary.DefaultBinaries[binType].PinnedVersion)
}

// Redownload downloads binType at its pinned version whatever is installed,
// reporting through statusFn. A failure leaves the installed copy as it was.
func Redownload(binType binary.BinaryType, statusFn StatusFunc) (downloaded bool, err error) {
	mgr := binary.NewDefaultManager()
	statusFn(downloading(binType))
	if err := mgr.DownloadVersion(binType, binary.DefaultBinaries[binType].PinnedVersion); err != nil {
		return false, fmt.Errorf("failed to download %s: %w", binType, err)
	}
	// The download keeps the mode of the file it replaces, which may be what
	// is broken.
	if err := os.Chmod(mgr.InstalledPath(binType), 0755); err != nil {
		return false, err
	}
	statusFn(fmt.Sprintf("%s downloaded again", binType))
	return true, nil
}

// EnsureVayDNSClient installs vaydns-client, which the outside server of a
// reverse tunnel runs, unless a copy of the pinned version or a newer one is
// there that the dnstm user can run: older ones lack options that dnstm uses.
// It reports whether it downloaded it, and says so through statusFn before.
func EnsureVayDNSClient(statusFn StatusFunc) (downloaded bool, err error) {
	if path, err := getBinManager().GetPath(binary.BinaryVayDNSClient); err == nil && isVayDNSClientUsable(path) {
		return false, nil
	}
	statusFn(downloading(binary.BinaryVayDNSClient))
	return Redownload(binary.BinaryVayDNSClient, func(string) {})
}

func isVayDNSClientUsable(path string) bool {
	if info, err := os.Stat(path); err != nil || info.Mode()&0001 == 0 {
		return false
	}
	return isAtLeast(path, binary.DefaultBinaries[binary.BinaryVayDNSClient].PinnedVersion)
}

var (
	cgroups        = "/sys/fs/cgroup" // replaced in tests
	versionTimeout = 5 * time.Second  // for a running program to say its version; replaced in tests
)

// TellsResolversApart returns a function that reports whether the VayDNS that a
// tunnel's unit runs at the moment gains from being asked from an address of its
// own for each network of resolvers: v0.4.0 and older do not, and a few resolvers
// get slower. It asks the running program for its version, as its file may be a
// newer one already. That is not known while none runs, and one that does not say
// its version counts as old.
func TellsResolversApart(unit string) func() (yes, known bool) {
	var asked string
	var yes bool
	return func() (bool, bool) {
		procs := filepath.Join("system.slice", unit+".service", "cgroup.procs")
		pids, err := os.ReadFile(filepath.Join(cgroups, procs))
		if err != nil {
			pids, _ = os.ReadFile(filepath.Join(cgroups, "systemd", procs)) // cgroup v1
		}
		pid, _, _ := strings.Cut(string(pids), "\n")
		program := filepath.Join("/proc", pid, "exe")
		file, err := os.Readlink(program)
		if err != nil {
			return false, false
		}
		if file += " " + pid; file != asked {
			ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
			defer cancel()
			cmd := exec.CommandContext(ctx, program, "-v")
			cmd.WaitDelay = time.Second // for a child that keeps the output open
			out, err := cmd.Output()
			yes = err == nil && binman.CompareVersions(strings.TrimSpace(string(out)), "v0.4.1") >= 0
			if cmd.ProcessState != nil && ctx.Err() == nil { // else ask again at the next check
				asked = file
			}
		}
		return yes, true
	}
}

// isAtLeast tells whether the VayDNS program at path says that it has this
// version or a newer one.
func isAtLeast(path, version string) bool {
	out, err := syscmd.Command(path, "-v").Output()
	return err == nil && binman.CompareVersions(strings.TrimSpace(string(out)), version) >= 0
}
