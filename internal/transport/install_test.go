package transport

import (
	"runtime"
	"slices"
	"testing"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
)

// wantAvailable is what each platform offers, from the upstream releases.
var wantAvailable = map[string]struct {
	transports []config.TransportType
	binaries   []binary.BinaryType
}{
	"linux/amd64": {
		[]config.TransportType{config.TransportVayDNS, config.TransportSlipstream, config.TransportDNSTT},
		[]binary.BinaryType{binary.BinaryDNSTTServer, binary.BinarySlipstreamServer, binary.BinarySSServer, binary.BinaryVayDNSServer},
	},
	"linux/arm64": {
		[]config.TransportType{config.TransportVayDNS, config.TransportSlipstream, config.TransportDNSTT},
		[]binary.BinaryType{binary.BinaryDNSTTServer, binary.BinarySlipstreamServer, binary.BinarySSServer, binary.BinaryVayDNSServer},
	},
	"linux/386": {
		[]config.TransportType{config.TransportVayDNS},
		[]binary.BinaryType{binary.BinaryVayDNSServer},
	},
	"linux/arm": {
		[]config.TransportType{config.TransportVayDNS},
		[]binary.BinaryType{binary.BinaryVayDNSServer},
	},
}

func TestAvailabilityFollowsPlatforms(t *testing.T) {
	want, ok := wantAvailable[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok || !binary.CPUSupported() {
		t.Skipf("no expectations for %s", binary.Platform())
	}
	for _, tr := range transportServers {
		if err := Available(tr.t); (err == nil) != slices.Contains(want.transports, tr.t) {
			t.Errorf("%s: Available() = %v", tr.t, err)
		}
	}
	if got := RequiredBinaries(); !slices.Equal(got, want.binaries) {
		t.Errorf("RequiredBinaries() = %v, want %v", got, want.binaries)
	}
	note := UnavailableNote()
	if (note == "") != (len(want.transports) == len(transportServers)) {
		t.Errorf("UnavailableNote() = %q", note)
	}
	ssOK := slices.Contains(want.transports, config.TransportSlipstream)
	if err := BackendAvailable(config.BackendShadowsocks); (err == nil) != ssOK {
		t.Errorf("BackendAvailable(shadowsocks) = %v", err)
	}
	for _, b := range []config.BackendType{config.BackendSOCKS, config.BackendSSH, config.BackendCustom} {
		if err := BackendAvailable(b); err != nil {
			t.Errorf("BackendAvailable(%s) = %v", b, err)
		}
	}
}
