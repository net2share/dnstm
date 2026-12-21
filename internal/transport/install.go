package transport

import (
	"fmt"
	"strings"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/log"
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

// EnsureTransportBinariesInstalled installs the server binary of a transport.
func EnsureTransportBinariesInstalled(t config.TransportType) error {
	if err := Available(t); err != nil {
		return err
	}
	for _, tr := range transportServers {
		if tr.t == t {
			return EnsureInstalled(tr.binary, nil)
		}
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
		return err
	}
	log.Debug("%s installed at %s", binType, path)
	if statusFn != nil {
		statusFn(fmt.Sprintf("%s installed", binType))
	}
	return nil
}
