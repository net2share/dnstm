package transport

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/log"
)

// StatusFunc is a callback for reporting installation status messages.
type StatusFunc func(message string)

// serverBinaries are the server binaries install puts in place.
var serverBinaries = []binary.BinaryType{
	binary.BinaryDNSTTServer,
	binary.BinarySlipstreamServer,
	binary.BinarySSServer,
	binary.BinaryVayDNSServer,
}

// transports lists each transport with its server binary and display name.
var transports = []struct {
	t      config.TransportType
	binary binary.BinaryType
	name   string
}{
	{config.TransportVayDNS, binary.BinaryVayDNSServer, "VayDNS"},
	{config.TransportSlipstream, binary.BinarySlipstreamServer, "Slipstream"},
	{config.TransportDNSTT, binary.BinaryDNSTTServer, "DNSTT"},
}

// RequiredBinaries returns the server binaries this platform has builds for.
func RequiredBinaries() []binary.BinaryType {
	var bins []binary.BinaryType
	for _, b := range serverBinaries {
		if binary.IsSupported(b) {
			bins = append(bins, b)
		}
	}
	return bins
}

// Available reports, as an error, that a transport has no build for this
// platform.
func Available(t config.TransportType) error {
	for _, tr := range transports {
		if tr.t == t && !binary.IsSupported(tr.binary) {
			return fmt.Errorf("%s is not available on %s/%s: its server has no build for this platform", tr.name, runtime.GOOS, runtime.GOARCH)
		}
	}
	return nil
}

// UnavailableNote says which transports this platform has no builds for,
// or returns "" when it has them all.
func UnavailableNote() string {
	var names []string
	for _, tr := range transports {
		if !binary.IsSupported(tr.binary) {
			names = append(names, tr.name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return fmt.Sprintf("%s: no builds for %s/%s, so not offered on this server", strings.Join(names, " and "), runtime.GOOS, runtime.GOARCH)
}

// EnsureTransportBinariesInstalled installs the server binary of a transport.
func EnsureTransportBinariesInstalled(t config.TransportType) error {
	if err := Available(t); err != nil {
		return err
	}
	for _, tr := range transports {
		if tr.t == t {
			return EnsureInstalled(tr.binary, nil)
		}
	}
	return nil
}

// EnsureBackendBinariesInstalled installs the binary a backend type needs.
func EnsureBackendBinariesInstalled(backend config.BackendType) error {
	if backend == config.BackendShadowsocks {
		return EnsureInstalled(binary.BinarySSServer, nil)
	}
	return nil
}

// IsSSHTunUserInstalled checks if sshtun-user binary is installed.
func IsSSHTunUserInstalled() bool {
	_, err := binary.NewDefaultManager().GetPath(binary.BinarySSHTunUser)
	return err == nil
}

// EnsureInstalled downloads binType if it is missing, reporting through
// statusFn, which may be nil.
func EnsureInstalled(binType binary.BinaryType, statusFn StatusFunc) error {
	path, err := binary.NewDefaultManager().EnsureInstalled(binType)
	if err != nil {
		return fmt.Errorf("failed to install %s: %w", binType, err)
	}
	log.Debug("%s installed at %s", binType, path)
	if statusFn != nil {
		statusFn(fmt.Sprintf("%s installed", binType))
	}
	return nil
}
