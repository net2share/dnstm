package updater

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/service"
)

// vaydns-client is updated only where dnstm installed it or a reverse tunnel
// needs it, and with the services that run it.
func TestVayDNSClientUpdate(t *testing.T) {
	if !binary.CPUSupported() {
		t.Skip("no vaydns-client for this CPU")
	}
	defer func(load func() (*config.Config, error), active func(string) bool) {
		loadConfig, isServiceActive = load, active
	}(loadConfig, isServiceActive)
	cfg := &config.Config{Exits: []config.ExitConfig{{Tag: "a"}, {Tag: "b"}}}
	loadConfig = func() (*config.Config, error) { return cfg, nil }
	isServiceActive = func(name string) bool { return name == "dnstm-reverse@b" }

	const client = binary.BinaryVayDNSClient
	installed := NewManifest()
	installed.SetVersion(string(client), "v0.1.0")
	for name, tt := range map[string]struct {
		manifest *VersionManifest
		cfg      *config.Config
		want     bool
	}{
		"never joined":            {NewManifest(), &config.Config{}, false},
		"an exit, not installed":  {NewManifest(), cfg, true},
		"an exit, installed":      {installed, cfg, true},
		"installed, no exit left": {installed, &config.Config{}, true},
	} {
		loadConfig = func() (*config.Config, error) { return tt.cfg, nil }
		updates := checkBinaryUpdates(tt.manifest)
		i := slices.IndexFunc(updates, func(u BinaryUpdate) bool { return u.Binary == client })
		if (i >= 0) != tt.want {
			t.Errorf("%s: %+v", name, updates)
		}
		if i >= 0 && len(tt.cfg.Exits) > 0 && !slices.Equal(updates[i].AffectedServices, []string{"dnstm-reverse@b"}) {
			t.Errorf("%s: restarts %v", name, updates[i].AffectedServices)
		}
	}
}

// The services of reverse tunnels run dnstm too, on both sides.
func TestDnstmServices(t *testing.T) {
	defer func(old string) { service.UnitDir = old }(service.UnitDir)
	service.UnitDir = t.TempDir()
	if got := DnstmServices(); !slices.Equal(got, []string{"dnstm-dnsrouter", "dnstm-socks"}) {
		t.Errorf("without a reverse tunnel: %v", got)
	}
	if err := os.WriteFile(service.GetServicePath("dnstm-reverse@a"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	defer func(old func() (*config.Config, error)) { loadConfig = old }(loadConfig)
	key := strings.Repeat("0a", 32)
	loadConfig = func() (*config.Config, error) {
		return &config.Config{Exits: []config.ExitConfig{{Tag: "a", Domain: "r.example.com", PubKey: key, Secret: key}}}, nil
	}
	if got := DnstmServices(); !slices.Contains(got, "dnstm-reverse@a") {
		t.Errorf("with one: %v", got)
	}
	loadConfig = func() (*config.Config, error) { return &config.Config{}, nil }
	if got := DnstmServices(); slices.Contains(got, "dnstm-reverse@a") {
		t.Errorf("not in the config: %v", got)
	}
}
