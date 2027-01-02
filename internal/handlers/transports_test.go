package handlers

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/certs"
	"github.com/net2share/dnstm/internal/clientcfg"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/keys"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/testutil"
	"github.com/net2share/dnstm/internal/transport"
	"github.com/net2share/dnstm/internal/updater"
)

func (r *recorder) ShowInfo(info actions.InfoConfig) error {
	r.calls = append(r.calls, fmt.Sprint(info))
	return nil
}

// fakePrograms puts a script in place of every program that install brings.
func fakePrograms(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	for _, def := range binary.ServerBinaries() {
		path := filepath.Join(dir, string(def.Type))
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}
		t.Setenv(def.EnvVar, path)
	}
}

// fileConfig is a config file with one tunnel. Its settings, which can be null,
// are under the name of the transport, as those of every transport are.
func fileConfig(tr config.TransportType, settings string) []byte {
	return fmt.Appendf(nil, `{"route": {"mode": "multi"},
		"backends": [{"tag": "socks", "type": "socks", "address": "127.0.0.1:1080"}],
		"tunnels": [{"tag": "new", "transport": %[1]q, "backend": "socks", "domain": "n.example.com", "port": 5310, %[1]q: %s}]}`, tr, settings)
}

// noPanic returns a panic, as over settings that nothing has filled in, as an
// error: it would hide what the other places do not know.
func noPanic(f func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	return f()
}

// loadFile runs 'config load'.
func loadFile(t *testing.T, data []byte) (out string, err error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "new.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, rec := reverseCommand("")
	ctx.Args = []string{path}
	err = noPanic(func() error { return HandleConfigLoad(ctx) })
	return strings.Join(rec.calls, "\n"), err
}

// shownKeys are the public key and the fingerprint of the certificate in dir, as
// far as it has them, as dnstm shows them.
func shownKeys(dir string) (shown []string) {
	if k := keys.GetFromDir(dir); k != nil {
		shown = append(shown, k.PublicKey)
	}
	if c := certs.GetFromDir(dir); c != nil {
		shown = append(shown, certs.FormatFingerprint(c.Fingerprint))
	}
	return shown
}

// Most places that forget a transport do not fail: an update does not restart
// its tunnels, a link has no key. So each one is asked here about every
// transport. Those that only their own package can ask are in the tests of
// cmd, installer and transport.
func TestEveryTransport(t *testing.T) {
	for _, tr := range testutil.Transports(t) {
		t.Run(string(tr), func(t *testing.T) {
			if err := transport.Available(tr); err != nil {
				if runtime.GOOS+runtime.GOARCH == "linuxamd64" { // every server has a build for it
					t.Fatal(err)
				}
				t.Skip(err)
			}
			testTransport(t, tr)
		})
	}
}

func testTransport(t *testing.T, tr config.TransportType) {
	const tag, unit = "new", "dnstm-new"
	program := string(tr) + "-server" // as all of them are named
	fakePrograms(t)
	knows := func(place string, ok bool, got any) {
		t.Helper()
		if !ok {
			t.Errorf("%s does not know %s: %v", place, tr, got)
		}
	}
	hasAny := func(out string, wanted ...string) bool {
		return slices.ContainsFunc(wanted, func(s string) bool { return strings.Contains(out, s) })
	}
	unitText := func() string {
		data, _ := os.ReadFile(service.GetServicePath(unit))
		return string(data)
	}
	runsProgram := func() bool { return strings.Contains(unitText(), "/"+program+`"`) }
	flags := func(name string, value any) *actions.Context {
		ctx, _ := reverseCommand(tag)
		ctx.Values["transport"], ctx.Values["backend"], ctx.Values["domain"] = string(tr), "socks", "n.example.com"
		ctx.Values[name], ctx.Given = value, map[string]bool{name: true}
		return ctx
	}
	running := []string{unit, dnsrouter.ServiceName}
	empty := menuConfig()
	empty.Tunnels = nil

	// A new tunnel, from the command line and from a file.
	for place, add := range map[string]func() (string, error){
		"'tunnel add'": func() (string, error) {
			ctx := flags("tag", tag)
			err := noPanic(func() error { return HandleTunnelAdd(ctx) })
			return strings.Join(ctx.Output.(*recorder).calls, "\n"), err
		},
		"'config load'": func() (string, error) { return loadFile(t, fileConfig(tr, "null")) },
	} {
		reverseServer(t, empty, nil, running, nil)
		out, err := add()
		if err != nil {
			knows(place, false, err)
			continue
		}
		made := shownKeys(filepath.Join(config.TunnelsDir, tag))
		knows(place+", which makes a key,", len(made) > 0, "there is none")
		knows(place+", which shows the key,", hasAny(out, made...), out)
		knows(place+", which writes the unit,", runsProgram(), unitText())
		cfg, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		knows("managedKeyPaths", externalKeyPaths(&cfg.Tunnels[0]) == nil, "a key that dnstm made counts as the admin's own")
		knows("hasKeys", len(orphanTunnelDirs(cfg, empty)) == 1, "the key that a removed tunnel leaves is not named")
	}

	// From here on the tunnel is there, with a key of the admin's own.
	own := t.TempDir()
	_, keyErr := keys.GetOrCreateInDir(own)
	_, certErr := certs.GetOrCreateInDir(own, "n.example.com")
	if err := errors.Join(keyErr, certErr); err != nil {
		t.Fatal(err)
	}
	withKeys := func(dir string) *config.Config {
		cfg, err := config.Parse(fileConfig(tr, fmt.Sprintf(`{"private_key": %q, "cert": %q, "key": %q, "mtu": 1111}`,
			filepath.Join(dir, keys.PrivateKeyFile), filepath.Join(dir, certs.CertFile), filepath.Join(dir, certs.KeyFile))))
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	cfg := withKeys(own)
	tunnel, socks := &cfg.Tunnels[0], &cfg.Backends[0]
	reverseServer(t, cfg, nil, running, nil)

	err := cfg.Validate()
	knows("Validate", err == nil, err)
	err = withKeys("relative").Validate()
	knows("validateKeyPaths", err != nil && strings.Contains(err.Error(), "must be absolute"), err)
	knows("configuredKeyPaths", externalKeyPaths(tunnel) != nil, "a key of the admin's own is not used")
	tooLong := strings.Repeat(strings.Repeat("a", 49)+".", 5) + "com" // no room for data
	knows("the check of domains", usableDomain(tr, tooLong, config.VayDNSConfig{}) != nil, "one with 253 characters is accepted")
	hasMTU := checkTransportFlags(flags("mtu", 99), tr) == nil
	if hasMTU {
		added, err := tunnelFromFlags(flags("mtu", 99), empty)
		if err == nil {
			err = validateWithTunnel(empty, added)
		}
		knows("the MTU of a tunnel", err != nil && strings.Contains(err.Error(), "mtu must be"), err)
	}

	// What the user reads and chooses from.
	name := config.GetTransportTypeDisplayName(tr)
	knows("GetTransportTypeDisplayName", name != string(tr), name)
	knows("the list of the menu and of --transport", slices.Contains(actions.TransportOptions(), actions.SelectOption{Label: name, Value: string(tr)}), actions.TransportOptions())
	_, tested := menuTunnels[string(tr)]
	knows("menuTunnels, which tests the questions of the menu,", tested, "no answers")
	for _, command := range []string{actions.ActionUninstall, actions.ActionUpdate} {
		help := actions.Get(command).Long
		knows("the help of "+command, strings.Contains(help, program), help)
	}
	for _, in := range actions.Get(actions.ActionTunnelAdd).Inputs {
		knows("the help of --transport", in.Name != "transport" || strings.Contains(in.Description, string(tr)), in.Description)
	}
	_, err = tunnelFromFlags(flags("transport", "none"), empty)
	knows("the error for a wrong --transport", err != nil && strings.Contains(err.Error(), string(tr)), err)

	// Its service, and the places that find it again by its program.
	bind := &transport.BuildOptions{BindHost: "192.0.2.1", BindPort: 53}
	for _, b := range []config.BackendConfig{
		*socks, {Type: config.BackendSSH}, {Type: config.BackendCustom, Address: "127.0.0.1:1"},
		{Type: config.BackendShadowsocks, Shadowsocks: &config.ShadowsocksConfig{Password: "secret"}},
		{Type: config.BackendReverse, Address: "127.0.0.1:2", Reverse: &config.ReverseConfig{Secret: hexKey}},
	} {
		if config.CheckTransportBackend(tr, b.Type) == nil {
			_, err := transport.NewBuilder().PlanTunnelService(tunnel, &b, bind)
			knows("CheckTransportBackend, which allows "+string(b.Type)+",", err == nil, err)
		}
	}
	err = writeTunnelUnit(tunnel, socks, bind)
	knows("planTunnel", err == nil && runsProgram() && (!hasMTU || strings.Contains(unitText(), `"1111"`)), fmt.Sprint(err, unitText()))
	knows("unitAddress", router.ListensOutside(tag), "no address found in the unit: "+unitText())
	short := program[:min(len(program), 15)]
	knows("tunnelPrograms", tunnelPrograms.MatchString("port 53 is in use by "+short+" (pid 7)"), short)
	knows("ServerBinaries", slices.Contains(transport.RequiredBinaries(), binary.BinaryType(program)), transport.RequiredBinaries())
	restarts := updater.ServicesForBinary(binary.BinaryType(program))
	knows("ServicesForBinary", slices.Equal(restarts, []string{unit}), fmt.Sprintf("an update of %s restarts %q", program, restarts))

	for place, menu := range map[string]bool{"'tunnel status'": false, "'tunnel status' in the menu": true} {
		ctx, rec := reverseCommand(tag)
		ctx.IsInteractive = menu
		err := HandleTunnelStatus(ctx)
		out := strings.Join(rec.calls, "\n")
		knows(place+", which shows the key,", hasAny(out, shownKeys(own)...), fmt.Sprint(err, out))
		knows(place+", which shows the MTU,", !hasMTU || strings.Contains(out, "1111"), fmt.Sprint(err, out))
	}
	link, err := clientcfg.Generate(tunnel, socks, clientcfg.GenerateOptions{})
	knows("'tunnel share'", err == nil && link.Transport.PubKey+link.Transport.Cert != "", fmt.Sprint("no key in the link ", err))
}

// The services that are not tunnels have names like those of tunnels, and every
// place that looks for units by their names must tell them apart.
func TestEveryService(t *testing.T) {
	if !binary.CPUSupported() {
		t.Skip("no binaries for this CPU")
	}
	fakePrograms(t)
	defer func(old func(binary.BinaryType, transport.StatusFunc) (bool, error)) { ensureUsable = old }(ensureUsable)
	ensureUsable = func(binary.BinaryType, transport.StatusFunc) (bool, error) { return false, nil }
	services := []string{dnsrouter.ServiceName, proxy.ServiceName, reversesvc.ServiceName("home"), reversesvc.ServiceName("way-out")}
	tunnels := []string{"dnstm-plain", "dnstm-way-out"}
	cfg := reverseConfig("multi")
	for _, tr := range testutil.Transports(t) {
		if transport.Available(tr) == nil {
			cfg.Tunnels = append(cfg.Tunnels, config.TunnelConfig{Tag: string(tr), Transport: tr, Backend: "web", Domain: string(tr) + ".example.com"})
			tunnels = append(tunnels, router.GetServiceName(string(tr)))
		}
	}
	all := append(slices.Clone(services), tunnels...)
	same := func(got, want []string) bool {
		slices.Sort(got)
		return slices.Equal(got, slices.Sorted(slices.Values(want)))
	}
	installed := func(what string) {
		t.Helper()
		if names, err := service.InstalledServices(router.ServicePrefix); err != nil || !same(names, all) {
			t.Errorf("%s: units of %q, want %q, %v", what, names, all, err)
		}
	}
	removeUnits := func() {
		t.Helper()
		for _, name := range all {
			if err := os.Remove(service.GetServicePath(name)); err != nil {
				t.Error(err)
			}
		}
	}

	reverseServer(t, &config.Config{}, nil, all, nil)
	if err := proxy.CreateService(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "new.json")
	if err := cfg.SaveToPath(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := loadFile(t, data); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	installed("after 'config load'")

	if got, err := router.InstalledTunnelUnits(); err != nil || !same(got, tunnels) {
		t.Errorf("InstalledTunnelUnits: %q, want %q, %v", got, tunnels, err)
	}
	if got := updater.DnstmServices(); !same(got, services) {
		t.Errorf("an update of dnstm restarts %q, want %q", got, services)
	}
	for _, name := range services {
		if tag := strings.TrimPrefix(name, router.ServicePrefix); router.ValidateTag(tag) == nil {
			t.Errorf("a tunnel can have the tag %s, and so the unit of %s", tag, name)
		}
	}

	snap, err := takeSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.runningUnits(); !same(got, all) {
		t.Errorf("the snapshot has %q as running, want %q", got, all)
	}
	removeUnits()
	if err := snap.restore(); err != nil {
		t.Error(err)
	}
	installed("after going back")
	removeUnits()
	createMissingUnits()
	installed("after createMissingUnits")
}
