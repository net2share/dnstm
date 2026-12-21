package transport

import (
	"runtime"
	"slices"
	"testing"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
)

func TestAvailabilityFollowsPlatforms(t *testing.T) {
	for _, tr := range transports {
		supported := binary.IsSupported(tr.binary)
		if err := Available(tr.t); (err == nil) != supported {
			t.Errorf("%s: Available() = %v, but its binary supported = %v", tr.name, err, supported)
		}
	}
	required := RequiredBinaries()
	for _, b := range serverBinaries {
		if slices.Contains(required, b) != binary.IsSupported(b) {
			t.Errorf("RequiredBinaries() and IsSupported disagree on %s", b)
		}
	}
	if runtime.GOOS == "linux" && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64") {
		if note := UnavailableNote(); note != "" {
			t.Errorf("every transport has a %s build, but the note says %q", runtime.GOARCH, note)
		}
		if err := Available(config.TransportSlipstream); err != nil {
			t.Error(err)
		}
	}
}
