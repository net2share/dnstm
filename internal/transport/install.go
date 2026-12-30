package transport

import (
	"fmt"
	"os"
	"strings"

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

// isAtLeast tells whether the VayDNS program at path says that it has this
// version or a newer one.
func isAtLeast(path, version string) bool {
	out, err := syscmd.Command(path, "-v").Output()
	return err == nil && binman.CompareVersions(strings.TrimSpace(string(out)), version) >= 0
}
