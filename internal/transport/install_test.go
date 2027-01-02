package transport

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/testutil"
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

// Without its entry, a transport counts as available everywhere, and nothing
// installs its server.
func TestTransportServers(t *testing.T) {
	servers := map[config.TransportType]binary.BinaryType{}
	for _, tr := range transportServers {
		servers[tr.t] = tr.binary
	}
	for _, tr := range testutil.Transports(t) {
		if string(servers[tr]) != string(tr)+"-server" {
			t.Errorf("transportServers does not know %s: its server is %q", tr, servers[tr])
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
	path := binary.NewDefaultManager().InstalledPath(bin)
	for i, install := range []func(binary.BinaryType, StatusFunc) (bool, error){EnsureInstalled, EnsureInstalled, Redownload} {
		if i == 2 { // what a download repairs
			if err := os.Chmod(path, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := install(bin, status); err != nil {
			t.Fatal(err)
		}
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != binary.RunOnly {
			t.Errorf("mode %v, %v", fi.Mode(), err)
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

func TestIsUsable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vaydns-client")
	const pinned = "0.4.1"
	for script, want := range map[string]bool{
		"echo " + pinned: true, "echo 99.0.0": true, "echo 0.2.9": false, "echo dev": false, "exit 1": false, "echo " + pinned + "; exit 1": false,
	} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n[ \"$1\" = -v ] || exit 1\n"+script+"\n"), 0755); err != nil {
			t.Fatal(err)
		}
		if got := isUsable(path, "v"+pinned); got != want {
			t.Errorf("%s: %v", script, got)
		}
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho 99.0.0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	if isUsable(path, "v"+pinned) {
		t.Error("the dnstm user cannot run it")
	}
	if isUsable(path+"-gone", "v"+pinned) {
		t.Error("a missing file")
	}
}

// versionVar is set where this test program is asked for its version.
const versionVar = "DNSTM_TEST_VERSION"

func init() {
	if v, ok := os.LookupEnv(versionVar); ok && len(os.Args) == 2 && os.Args[1] == "-v" {
		if v == "hang" {
			time.Sleep(time.Minute)
		}
		fmt.Println(v)
		os.Exit(0)
	}
}

// setUpUnit has the unit dnstm-t run this test program. It returns a function
// that sets its processes, and one that compares what check says.
func setUpUnit(t *testing.T, cgroup string) (run func(pids ...int), want func(check func() (yes, known bool), what string, yes, known bool)) {
	t.Helper()
	before, units := cgroups, service.UnitDir
	t.Cleanup(func() { cgroups, service.UnitDir = before, units })
	cgroups, service.UnitDir = t.TempDir(), t.TempDir()
	unitRuns(t, os.Args[0])
	t.Setenv("GORACE", "atexit_sleep_ms=0") // with -race, each program would wait a second at its end
	dir := filepath.Join(cgroups, cgroup, "system.slice", "dnstm-t.service")
	run = func(pids ...int) {
		t.Helper()
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		var lines []byte
		for _, pid := range pids {
			lines = fmt.Appendln(lines, pid)
		}
		if err := os.WriteFile(filepath.Join(dir, "cgroup.procs"), lines, 0644); err != nil {
			t.Fatal(err)
		}
	}
	want = func(check func() (yes, known bool), what string, yes, known bool) {
		t.Helper()
		if y, k := check(); y != yes || k != known {
			t.Errorf("%s: %v, known %v, want %v, %v", what, y, k, yes, known)
		}
	}
	return run, want
}

func unitRuns(t *testing.T, program string) {
	t.Helper()
	if err := os.WriteFile(service.GetServicePath("dnstm-t"), []byte("[Service]\nExecStartPre=/bin/true\nExecStart=\""+program+"\" \"-udp\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
}

// The program is asked once for each process.
func TestTellsResolversApart(t *testing.T) {
	for _, cgroup := range []string{"", "systemd"} { // v2 and v1
		run, want := setUpUnit(t, cgroup)
		check := TellsResolversApart("dnstm-t")
		want(check, "no unit", false, false)
		run()
		want(check, "no process", false, false)
		t.Setenv(versionVar, "v0.4.1")
		run(1001, 1002)
		want(check, "a new one", true, true)
		t.Setenv(versionVar, "v0.4.0")
		want(check, "still the same", true, true)
		run(1002)
		want(check, "an old one", false, true)
		if err := os.Remove(service.GetServicePath("dnstm-t")); err != nil {
			t.Fatal(err)
		}
		want(check, "no unit file", false, false)
	}
}

func TestTellsResolversApartVersions(t *testing.T) {
	run, want := setUpUnit(t, "")
	run(1001)
	for version, yes := range map[string]bool{"v0.3.0": false, "v0.4.0": false, "0.4.0": false, "v0.4.0-7-g805d870": false, "v0.4.2": true, "v0.10.0": true, "v1.0.0": true,
		"dev": false, "unknown": false, "": false, "805d870": false} {
		t.Setenv(versionVar, version)
		want(TellsResolversApart("dnstm-t"), fmt.Sprintf("version %q", version), yes, true)
	}
}

// One that could not be asked is asked again. It cannot be read, as on a server.
func TestTellsResolversApartAsksAgain(t *testing.T) {
	run, want := setUpUnit(t, "")
	this, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "vaydns-server")
	if err := os.WriteFile(path, this, 0755); err != nil {
		t.Fatal(err)
	}
	unitRuns(t, path)
	run(1001)
	t.Setenv(versionVar, "v0.4.1")

	check := TellsResolversApart("dnstm-t")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	want(check, "one that does not start", false, true)
	if err := os.Chmod(path, 0111); err != nil {
		t.Fatal(err)
	}
	want(check, "asked again", true, true)

	defer func(limit time.Duration) { versionTimeout = limit }(versionTimeout)
	limit := versionTimeout
	versionTimeout = 100 * time.Millisecond
	t.Setenv(versionVar, "hang")
	check = TellsResolversApart("dnstm-t")
	start := time.Now()
	want(check, "one that does not end", false, true)
	if wait := time.Since(start); wait > 30*time.Second {
		t.Errorf("it took %s", wait)
	}
	versionTimeout = limit
	t.Setenv(versionVar, "v0.4.1")
	want(check, "asked again", true, true)
}
