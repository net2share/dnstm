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

// An OnDemand program is updated only where dnstm installed it or the config
// needs it, and with the services that run it. That does not depend on which
// program it is: here also vaydns-server, as if it were one.
func TestOnDemandUpdate(t *testing.T) {
	if !binary.CPUSupported() {
		t.Skip("no VayDNS for this CPU")
	}
	defer func(old binary.BinaryDef) { binary.DefaultBinaries[old.Type] = old }(binary.DefaultBinaries[binary.BinaryVayDNSServer])
	def := binary.DefaultBinaries[binary.BinaryVayDNSServer]
	def.OnDemand = true
	binary.DefaultBinaries[def.Type] = def
	defer func(load func() (*config.Config, error), active, up func(string) bool) {
		loadConfig, isServiceRunning, gaveUp = load, active, up
	}(loadConfig, isServiceRunning, gaveUp)
	gaveUp = func(string) bool { return false }
	for program, needs := range map[binary.BinaryType]struct {
		cfg     *config.Config
		service string
	}{
		binary.BinaryVayDNSClient: {&config.Config{Exits: []config.ExitConfig{{Tag: "a"}, {Tag: "b"}}}, "dnstm-reverse@b"},
		binary.BinaryVayDNSServer: {&config.Config{Tunnels: []config.TunnelConfig{{Tag: "a", Transport: config.TransportVayDNS}, {Tag: "b", Transport: config.TransportVayDNS}, {Tag: "c", Transport: config.TransportDNSTT}}}, "dnstm-b"},
	} {
		isServiceRunning = func(name string) bool { return name == needs.service }
		installed := NewManifest()
		installed.SetVersion(string(program), "v0.1.0")
		for name, tt := range map[string]struct {
			manifest *VersionManifest
			cfg      *config.Config
			want     bool
		}{
			"not needed":            {NewManifest(), &config.Config{}, false},
			"needed, not installed": {NewManifest(), needs.cfg, true},
			"needed, installed":     {installed, needs.cfg, true},
			"installed, not needed": {installed, &config.Config{}, true},
		} {
			loadConfig = func() (*config.Config, error) { return tt.cfg, nil }
			updates := checkBinaryUpdates(tt.manifest)
			i := slices.IndexFunc(updates, func(u BinaryUpdate) bool { return u.Binary == program })
			if (i >= 0) != tt.want {
				t.Errorf("%s, %s: %+v", program, name, updates)
			}
			if i >= 0 && tt.cfg == needs.cfg && !slices.Equal(updates[i].AffectedServices, []string{needs.service}) {
				t.Errorf("%s, %s: restarts %v", program, name, updates[i].AffectedServices)
			}
			if got := OnDemandFor(tt.cfg); len(got) > 1 || slices.Contains(got, program) != (tt.cfg == needs.cfg) {
				t.Errorf("%s, %s: installs %v", program, name, got)
			}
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
