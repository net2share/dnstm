package transport

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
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

// A download can take minutes, so what is downloaded is said before it.
func TestInstallNamesDownloads(t *testing.T) {
	const bin = binary.BinaryVayDNSClient
	var said []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		said = append(said, "download")
		fmt.Fprint(w, "program")
	}))
	defer server.Close()
	old := binary.DefaultBinaries[bin]
	defer func() { binary.DefaultBinaries[bin] = old }()
	def := old
	def.EnvVar, def.URLPattern, def.ChecksumURL, def.PinnedVersion = "", server.URL, "", "v1.2.3"
	binary.DefaultBinaries[bin] = def

	// Test programs install below the folder with the next go.mod.
	t.Chdir(t.TempDir())
	if err := os.WriteFile("go.mod", nil, 0644); err != nil {
		t.Fatal(err)
	}
	status := func(msg string) { said = append(said, msg) }
	for _, install := range []func(binary.BinaryType, StatusFunc) (bool, error){EnsureInstalled, EnsureInstalled, Redownload} {
		if _, err := install(bin, status); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		"Downloading vaydns-client v1.2.3...", "download", "vaydns-client installed",
		"vaydns-client already installed",
		"Downloading vaydns-client v1.2.3...", "download", "vaydns-client downloaded again",
	}
	if !slices.Equal(said, want) {
		t.Errorf("got %q\nwant %q", said, want)
	}
}

func TestIsVayDNSClientUsable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vaydns-client")
	pinned := strings.TrimPrefix(binary.DefaultBinaries[binary.BinaryVayDNSClient].PinnedVersion, "v")
	for script, want := range map[string]bool{
		"echo " + pinned: true, "echo 99.0.0": true, "echo 0.2.9": false, "echo dev": false, "exit 1": false, "echo " + pinned + "; exit 1": false,
	} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n[ \"$1\" = -v ] || exit 1\n"+script+"\n"), 0755); err != nil {
			t.Fatal(err)
		}
		if got := isVayDNSClientUsable(path); got != want {
			t.Errorf("%s: %v", script, got)
		}
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho 99.0.0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	if isVayDNSClientUsable(path) {
		t.Error("the dnstm user cannot run it")
	}
	if isVayDNSClientUsable(path + "-gone") {
		t.Error("a missing file")
	}
}
