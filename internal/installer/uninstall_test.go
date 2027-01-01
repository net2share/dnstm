package installer

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/net2share/dnstm/internal/network"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/testutil"
	"github.com/net2share/dnstm/internal/updater"
)

func TestRemoveConfig(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dnstm")
	if err := os.MkdirAll(filepath.Join(dir, "tunnels", "a"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"config.json", updater.VersionManifestFile, network.FirewalldMarksFile} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := removeConfig(dir, true); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 2 {
		t.Errorf("left %v, want the two records", left)
	}
	for _, keep := range []bool{false, true, false} { // also when it is gone
		if err := removeConfig(dir, keep); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Error("the directory is still there")
		}
	}
}

func TestSSHTunnelsSetUp(t *testing.T) {
	defer func(old string) { sshTunnelFiles = old }(sshTunnelFiles)
	dir := t.TempDir()
	sshTunnelFiles = filepath.Join(dir, filepath.Base(sshTunnelFiles))
	for i, name := range []string{"50-cloud-init.conf", "99-tunnel-base.conf"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if got := sshTunnelsSetUp(); got != (i == 1) {
			t.Errorf("with %s: %v", name, got)
		}
	}
}

// A vaydns-client that dnstm did not install is not named either.
func TestBinariesOf(t *testing.T) {
	const client = "/usr/local/bin/vaydns-client"
	m := updater.NewManifest()
	if slices.Contains(binariesOf(nil), client) || slices.Contains(binariesOf(m), client) {
		t.Error("vaydns-client without a record of it")
	}
	m.SetVersion("vaydns-client", "v0.3.0")
	if got := binariesOf(m); !slices.Contains(got, client) || len(got) != len(transportBinaries)+1 {
		t.Errorf("binaries %v", got)
	}
}

// Uninstall leaves no unit of a tunnel, also of those that are not in the
// config any more, and stops those that run although it was deleted. The router
// and the proxy have their own steps.
func TestRemoveTunnelUnits(t *testing.T) {
	calls := testutil.FakeServer(t, []string{"dnstm-reverse@a", "dnstm-a", "dnstm-lost", "dnstm-reverse@lost"}, nil)
	for _, name := range []string{"dnstm-a", "dnstm-reverse@a", "dnstm-reverse@old", "dnstm-dnsrouter", "dnstm-socks"} {
		if err := os.WriteFile(service.GetServicePath(name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := removeTunnelUnits(); err != nil {
		t.Fatal(err)
	}
	left, err := service.InstalledServices("dnstm-")
	if err != nil || !slices.Equal(left, []string{"dnstm-dnsrouter", "dnstm-socks"}) {
		t.Errorf("left: %v, %v", left, err)
	}
	if got := calls(); slices.Index(got, "stop dnstm-reverse@a") < 0 || slices.Index(got, "stop dnstm-reverse@a") > slices.Index(got, "stop dnstm-a") {
		t.Errorf("%q", got)
	} else if !slices.Contains(got, "stop dnstm-lost") || !slices.Contains(got, "stop dnstm-reverse@lost") {
		t.Errorf("without a unit, still running: %q", got)
	}
}
