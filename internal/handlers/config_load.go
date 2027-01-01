package handlers

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/certs"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/keys"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/system"
	"github.com/net2share/dnstm/internal/transport"
)

func init() {
	actions.SetConfigHandler(actions.ActionConfigLoad, HandleConfigLoad)
}

// tunnelPlan is the per-tunnel outcome of the pre-flight phase of config load.
type tunnelPlan struct {
	// dir is the managed key directory for the tunnel (/etc/dnstm/tunnels/<tag>).
	dir string
	// managed is true when the tunnel uses the canonical key files in dir,
	// which are reused if present and generated otherwise. When false, the
	// config points at user-provided files, which are used as-is.
	managed bool
	// bind is the resolved listen address for the tunnel's service.
	bind *transport.BuildOptions
}

// HandleConfigLoad replaces the running setup with the configuration in a file.
//
// Loading is staged so a failure never leaves the server worse off:
//
//  1. Prepare: parse, apply defaults, validate, and check every tunnel's key
//     material and listen address. Nothing on the system changes.
//  2. Provision: create key material for tunnels that need it. This only adds
//     files; existing keys are reused, so clients of tunnels that are still in
//     the config keep working.
//  3. Snapshot the config file and all dnstm units, then apply: remove units
//     of tunnels no longer configured, write the config and units.
//  4. Start the router and check the services keep running. On any failure in
//     3 or 4 the snapshot is restored.
//  5. Delete the key directories of tunnels that were removed.
func HandleConfigLoad(ctx *actions.Context) error {
	if err := CheckRequirements(ctx, true, false); err != nil {
		return err
	}

	filePath := ctx.GetArg(0)
	if filePath == "" {
		return actions.NewActionError("file path required", "Usage: dnstm config load <file>")
	}
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		return actions.NewActionError(
			fmt.Sprintf("file not found: %s", filePath),
			"Please provide a valid config.json file path",
		)
	}

	// Keep going if the terminal or SSH session goes away (for example one
	// carried by a tunnel being replaced): stopping halfway would leave
	// services down. Writes to a closed stdout then fail instead of killing
	// the process.
	defer holdSignals(syscall.SIGHUP, syscall.SIGPIPE)()

	ctx.Output.Println()
	ctx.Output.Info(fmt.Sprintf("Loading configuration from %s...", filePath))
	ctx.Output.Println()

	newCfg, err := readConfigFile(ctx, filePath)
	if err != nil {
		return fmt.Errorf("failed to parse config file: %w", err)
	}

	// The current config, if readable. Used for the proxy port and to know
	// which tunnels the load removes.
	prevCfg, err := config.Load()
	if err != nil {
		if config.ConfigExists() {
			ctx.Output.Warning(fmt.Sprintf("Current configuration is unreadable (%v); existing tunnel services will be replaced and no key directories removed.", err))
		}
		prevCfg = nil
	}

	// Phase 1: prepare. No side effects beyond reading the system.
	if err := prepareLoadedConfig(newCfg, prevCfg); err != nil {
		return err
	}
	plans, err := planTunnels(newCfg)
	if err != nil {
		return err
	}
	ctx.Output.Status("Configuration validated")
	warnDeprecated(ctx, newCfg)
	warnSmallWindows(ctx, newCfg)

	if len(newCfg.Exits) > 0 {
		if err := installVayDNSClient(ctx); err != nil {
			return fmt.Errorf("%w (existing setup left unchanged)", err)
		}
	}

	// Phase 2: provision key material. Additive only.
	createdDirs, err := provisionTunnelKeys(ctx, newCfg, plans)
	if err != nil {
		removeDirs(createdDirs)
		return fmt.Errorf("%w (existing setup left unchanged)", err)
	}

	// Phase 3: snapshot, then apply.
	snap, err := takeSnapshot()
	if err != nil {
		removeDirs(createdDirs)
		return fmt.Errorf("%w (existing setup left unchanged)", err)
	}
	rollback := func(cause error) error {
		ctx.Output.Warning(cause.Error())
		ctx.Output.Info("Restoring the previous configuration...")
		err := snap.restore()
		if err == nil {
			err = checkRunning(snap.runningUnits())
		}
		if err != nil {
			ctx.Output.Warning(fmt.Sprintf("Restore was incomplete: %v", err))
		} else {
			ctx.Output.Status("Previous configuration restored")
		}
		removeDirs(createdDirs)
		return cause
	}

	// From here until the load succeeds or is rolled back, an interrupt would
	// leave services stopped or half-applied, so it is held until then.
	defer holdSignals(heldSignals...)()

	ctx.Output.Println()
	ctx.Output.Info("Applying configuration...")
	// The SOCKS proxy is the load's to manage only if it was running: a user
	// may have stopped it to run their own proxy behind the socks backend.
	// Tunnels that connect out through it need it running.
	manageProxy := snap.units[proxy.ServiceName].active || slices.Contains(servicesToRun(newCfg), proxy.ServiceName)
	if err := applyLoadedConfig(ctx, newCfg, plans, manageProxy); err != nil {
		return rollback(fmt.Errorf("failed to apply configuration: %w", err))
	}

	// Phase 4: start and verify.
	ctx.Output.Println()
	if err := startLoadedConfig(ctx, newCfg, manageProxy); err != nil {
		return rollback(err)
	}

	// Phase 5: the new setup is running; drop keys of removed tunnels.
	removeOrphanTunnelDirs(ctx, prevCfg, newCfg)

	ctx.Output.Println()
	ctx.Output.Success("Configuration loaded successfully!")
	ctx.Output.Println()

	ctx.Output.Info("Summary:")
	ctx.Output.Printf("  Config:   %s\n", config.GetConfigPath())
	ctx.Output.Printf("  Mode:     %s\n", GetModeDisplayName(newCfg.Route.Mode))
	ctx.Output.Printf("  Backends: %d\n", len(newCfg.Backends))
	ctx.Output.Printf("  Tunnels:  %d\n", len(newCfg.Tunnels))
	if len(newCfg.Exits) > 0 {
		ctx.Output.Printf("  Exits:    %d\n", len(newCfg.Exits))
	}
	ctx.Output.Println()

	printConnectionInfo(ctx, newCfg)
	return nil
}

// prepareLoadedConfig fills in derived values and validates a config read from
// a file. It is shared by config load and config validate so the two agree.
func prepareLoadedConfig(cfg, prevCfg *config.Config) error {
	resolveProxyPort(cfg, prevCfg)
	keepBuiltinSocks(cfg, prevCfg)

	// Add built-in backends so tunnels may reference them.
	cfg.EnsureBuiltinBackends()

	// Apply defaults before validating, so validation sees the effective values.
	cfg.ApplyDefaults()

	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	if err := cfg.CheckUsable(); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	// Before anything is stopped: a config from another server may use a
	// transport with no build here.
	for _, t := range cfg.Tunnels {
		if err := transport.Available(t.Transport); err != nil {
			return fmt.Errorf("tunnel '%s': %w", t.Tag, err)
		}
	}
	return nil
}

// resolveProxyPort picks the SOCKS proxy port: an explicit proxy.port, else the
// port of a localhost socks backend, else the port the system already uses.
func resolveProxyPort(cfg, prevCfg *config.Config) {
	if cfg.Proxy.Port != 0 {
		return
	}
	if b := cfg.GetBackendByTag(config.BuiltinSocksTag); b != nil && b.IsBuiltinSocks() {
		if ap, err := netip.ParseAddrPort(b.Address); err == nil && ap.Addr().IsLoopback() && ap.Port() > 0 {
			cfg.Proxy.Port = int(ap.Port())
			return
		}
	}
	if prevCfg != nil && prevCfg.Proxy.Port != 0 {
		cfg.Proxy.Port = prevCfg.Proxy.Port
	}
}

// keepBuiltinSocks carries the server's built-in SOCKS backend, credentials
// included, into a config that does not define one, so clients keep working
// instead of facing freshly generated credentials.
func keepBuiltinSocks(cfg, prevCfg *config.Config) {
	if prevCfg == nil || cfg.GetBackendByTag(config.BuiltinSocksTag) != nil {
		return
	}
	prev := prevCfg.GetBackendByTag(config.BuiltinSocksTag)
	if prev == nil || !prev.IsBuiltinSocks() {
		return
	}
	b := *prev
	if prev.Socks != nil {
		auth := *prev.Socks
		b.Socks = &auth
	}
	if cfg.Proxy.Port != 0 {
		b.Address = fmt.Sprintf("127.0.0.1:%d", cfg.Proxy.Port)
	}
	cfg.Backends = append([]config.BackendConfig{b}, cfg.Backends...)
}

// managedKeyPaths returns the canonical key paths dnstm uses for a tunnel.
func managedKeyPaths(t *config.TunnelConfig) []string {
	dir := t.Dir()
	switch t.Transport {
	case config.TransportSlipstream:
		return []string{filepath.Join(dir, certs.CertFile), filepath.Join(dir, certs.KeyFile)}
	case config.TransportDNSTT, config.TransportVayDNS:
		return []string{filepath.Join(dir, keys.PrivateKeyFile)}
	}
	return nil
}

// configuredKeyPaths returns the key paths set in a tunnel's config, in the
// same order as managedKeyPaths, or nil when none are set.
func configuredKeyPaths(t *config.TunnelConfig) []string {
	switch t.Transport {
	case config.TransportSlipstream:
		if t.Slipstream != nil && (t.Slipstream.Cert != "" || t.Slipstream.Key != "") {
			return []string{t.Slipstream.Cert, t.Slipstream.Key}
		}
	case config.TransportDNSTT, config.TransportVayDNS:
		if p := configuredPrivateKeyPath(t); p != "" {
			return []string{p}
		}
	}
	return nil
}

// configuredPrivateKeyPath returns the private key path set in the config of a
// DNSTT or VayDNS tunnel, or "" when it is not set.
func configuredPrivateKeyPath(t *config.TunnelConfig) string {
	switch t.Transport {
	case config.TransportDNSTT:
		if t.DNSTT != nil {
			return t.DNSTT.PrivateKey
		}
	case config.TransportVayDNS:
		if t.VayDNS != nil {
			return t.VayDNS.PrivateKey
		}
	}
	return ""
}

// planTunnels runs the pre-flight checks that need the system: block_private
// must be possible, user-provided key files must exist and be readable, and
// listen addresses must resolve.
func planTunnels(cfg *config.Config) (map[string]*tunnelPlan, error) {
	sg := router.NewServiceGenerator()
	plans := make(map[string]*tunnelPlan, len(cfg.Tunnels))

	for i := range cfg.Tunnels {
		t := &cfg.Tunnels[i]
		plan := &tunnelPlan{dir: t.Dir()}

		if b := cfg.GetBackendByTag(t.Backend); b != nil {
			if err := transport.CheckBlockPrivate(b, cfg.GetBackendByTag(config.BuiltinSocksTag)); err != nil {
				return nil, fmt.Errorf("tunnel '%s': %w", t.Tag, err)
			}
		}

		external := externalKeyPaths(t)
		plan.managed = len(external) == 0
		for _, p := range external {
			if err := checkReadableByDnstm(t.Tag, p); err != nil {
				return nil, err
			}
		}

		bind, err := sg.GetBindOptions(cfg, t, tunnelServiceMode(cfg, t))
		if err != nil {
			return nil, fmt.Errorf("tunnel '%s': %w", t.Tag, err)
		}
		plan.bind = bind

		plans[t.Tag] = plan
	}
	return plans, nil
}

// externalKeyPaths returns the tunnel's configured key paths when they differ
// from the canonical managed paths; such files are provided by the user, used
// as-is and never created, replaced or deleted. A nil result means dnstm
// manages the tunnel's keys.
func externalKeyPaths(t *config.TunnelConfig) []string {
	configured := configuredKeyPaths(t)
	if configured == nil || slices.Equal(configured, managedKeyPaths(t)) {
		return nil
	}
	return configured
}

func checkReadableByDnstm(tag, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("tunnel '%s': key file not found: %s", tag, path)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("tunnel '%s': %s is not a regular file", tag, path)
	}
	if err := system.CheckDnstmUserCanRead(path, hiddenFromTunnel(tag)); err != nil {
		return fmt.Errorf("tunnel '%s': %w", tag, err)
	}
	return nil
}

// hiddenFromTunnel returns the directories a tunnel's service cannot see.
// dnstm writes its units with ProtectHome=yes and PrivateTmp=yes; for a unit
// that exists, its effective values are used, since a drop-in may relax them
// and survives the unit being rewritten.
func hiddenFromTunnel(tag string) []string {
	protectHome, privateTmp := "yes", "yes"
	if name := router.GetServiceName(tag); service.IsServiceInstalled(name) {
		if v, err := service.Property(name, "ProtectHome"); err == nil && v != "" {
			protectHome = v
		}
		if v, err := service.Property(name, "PrivateTmp"); err == nil && v != "" {
			privateTmp = v
		}
	}
	var hidden []string
	if protectHome == "yes" || protectHome == "tmpfs" {
		hidden = append(hidden, "/home", "/root", "/run/user")
	}
	if privateTmp != "no" {
		hidden = append(hidden, "/tmp", "/var/tmp")
	}
	return hidden
}

// tunnelServiceMode returns how a tunnel's service binds under cfg.
func tunnelServiceMode(cfg *config.Config, t *config.TunnelConfig) router.ServiceMode {
	if cfg.IsSingleMode() && (cfg.Route.Active == "" || cfg.Route.Active == t.Tag) {
		return router.ServiceModeSingle
	}
	return router.ServiceModeMulti
}

// provisionTunnelKeys makes sure every managed tunnel has key material,
// reusing what is already on disk. It returns the directories it created so
// they can be removed if loading fails later.
func provisionTunnelKeys(ctx *actions.Context, cfg *config.Config, plans map[string]*tunnelPlan) ([]string, error) {
	var created []string

	for i := range cfg.Tunnels {
		t := &cfg.Tunnels[i]
		plan := plans[t.Tag]

		if !plan.managed {
			ctx.Output.Status(fmt.Sprintf("%s: using provided key material", t.Tag))
			continue
		}

		if _, err := os.Stat(plan.dir); errors.Is(err, os.ErrNotExist) {
			if err := os.MkdirAll(plan.dir, 0750); err != nil {
				return created, fmt.Errorf("tunnel '%s': failed to create directory: %w", t.Tag, err)
			}
			created = append(created, plan.dir)
		}

		switch t.Transport {
		case config.TransportSlipstream:
			reused := certs.GetFromDir(plan.dir) != nil
			info, err := certs.GetOrCreateInDir(plan.dir, t.Domain)
			if err != nil {
				return created, fmt.Errorf("tunnel '%s': %w", t.Tag, err)
			}
			if t.Slipstream == nil {
				t.Slipstream = &config.SlipstreamConfig{}
			}
			t.Slipstream.Cert, t.Slipstream.Key = info.CertPath, info.KeyPath
			reportKeyProvisioning(ctx, t.Tag, "certificate", reused)

		case config.TransportDNSTT, config.TransportVayDNS:
			reused := keys.GetFromDir(plan.dir) != nil
			info, err := keys.GetOrCreateInDir(plan.dir)
			if err != nil {
				return created, fmt.Errorf("tunnel '%s': %w", t.Tag, err)
			}
			if t.Transport == config.TransportDNSTT {
				t.DNSTT.PrivateKey = info.PrivateKeyPath
			} else {
				t.VayDNS.PrivateKey = info.PrivateKeyPath
			}
			reportKeyProvisioning(ctx, t.Tag, "keys", reused)
		}
		// The builder hands the directory over too, but a load that fails
		// before then must not leave a new key the service cannot read.
		if err := system.ChownDirToDnstm(plan.dir); err != nil {
			return created, fmt.Errorf("tunnel '%s': failed to set key ownership: %w", t.Tag, err)
		}
	}
	return created, nil
}

func reportKeyProvisioning(ctx *actions.Context, tag, what string, reused bool) {
	if reused {
		ctx.Output.Status(fmt.Sprintf("%s: reusing existing %s", tag, what))
	} else {
		ctx.Output.Status(fmt.Sprintf("%s: generated new %s", tag, what))
	}
}

// applyLoadedConfig switches the system over to newCfg. Units of tunnels that
// are no longer configured are found by listing installed units, so stray
// units are removed even when the previous config could not be read.
func applyLoadedConfig(ctx *actions.Context, newCfg *config.Config, plans map[string]*tunnelPlan, restartProxy bool) error {
	// Stop the DNS router so port 53 is free and it cannot restart on the old
	// routes, also when it is not active (a crash loop). Stop also disables
	// it, which single mode needs; startLoadedConfig enables it again in
	// multi mode.
	routerSvc := dnsrouter.NewService()
	if routerSvc.IsPresent() {
		if err := routerSvc.Stop(); err != nil {
			return fmt.Errorf("failed to stop DNS router: %w", err)
		}
	}

	units, err := router.InstalledTunnelUnits()
	if err != nil {
		return fmt.Errorf("failed to list tunnel services: %w", err)
	}
	for _, name := range units {
		tag := strings.TrimPrefix(name, router.ServicePrefix)
		_ = service.StopService(name)
		if newCfg.GetTunnelByTag(tag) == nil {
			if err := service.RemoveService(name); err != nil {
				return fmt.Errorf("failed to remove service for %s: %w", tag, err)
			}
			ctx.Output.Status(fmt.Sprintf("Removed tunnel %s", tag))
		}
	}

	// Those that the config has are written again below. They are disabled, as
	// one may be on the other side now, where its tunnel starts it.
	reverse, err := reversesvc.Installed()
	if err != nil {
		return fmt.Errorf("failed to list the services of reverse tunnels: %w", err)
	}
	reverse = append(reverse, service.RunningWithoutUnit(reversesvc.ServicePrefix)...)
	for _, name := range reverse {
		tag := strings.TrimPrefix(name, reversesvc.ServicePrefix)
		if slices.Contains(newCfg.ReverseTags(), tag) {
			_ = service.StopService(name)
			_ = service.DisableService(name)
			continue
		}
		if err := reversesvc.Remove(tag); err != nil {
			return fmt.Errorf("failed to remove the reverse tunnel %s: %w", tag, err)
		}
		if !slices.Contains(units, router.GetServiceName(tag)) {
			ctx.Output.Status(fmt.Sprintf("Removed reverse tunnel %s", tag))
		}
	}

	if err := newCfg.Save(); err != nil {
		return fmt.Errorf("failed to save configuration: %w", err)
	}
	ctx.Output.Status("Configuration saved to " + config.GetConfigPath())

	run := make(map[string]bool)
	for _, name := range servicesToRun(newCfg) {
		run[name] = true
	}
	for i := range newCfg.Tunnels {
		t := &newCfg.Tunnels[i]
		backend := newCfg.GetBackendByTag(t.Backend)
		if backend == nil {
			return fmt.Errorf("backend '%s' not found for tunnel '%s'", t.Backend, t.Tag)
		}
		if err := writeTunnelUnit(t, backend, plans[t.Tag].bind); err != nil {
			return fmt.Errorf("failed to create service for %s: %w", t.Tag, err)
		}
		// Tunnels that will not run must not come back at boot.
		if name := router.GetServiceName(t.Tag); !run[name] {
			_ = service.DisableService(name)
		}
		ctx.Output.Status(fmt.Sprintf("Service ready for %s", t.Tag))
	}
	for _, e := range newCfg.Exits {
		if err := reversesvc.CreateService(e.Tag, ""); err != nil {
			return fmt.Errorf("failed to create service for %s: %w", e.Tag, err)
		}
		ctx.Output.Status(fmt.Sprintf("Service ready for %s", e.Tag))
	}

	reconfigureProxy(ctx, restartProxy)
	return nil
}

// servicesToRun lists the units that run under cfg: the active tunnel in
// single mode; enabled tunnels and the DNS router in multi mode. Exits do not
// depend on the mode, see startExits.
func servicesToRun(cfg *config.Config) []string {
	var names []string
	if cfg.IsSingleMode() {
		if cfg.Route.Active != "" {
			names = append(names, router.GetServiceName(cfg.Route.Active))
		}
		return withReverse(cfg, withProxy(cfg, names))
	}
	for i := range cfg.Tunnels {
		if cfg.Tunnels[i].IsEnabled() {
			names = append(names, router.GetServiceName(cfg.Tunnels[i].Tag))
		}
	}
	return withReverse(cfg, withProxy(cfg, append(names, dnsrouter.ServiceName)))
}

// startExits starts the enabled exits and returns their units.
func startExits(cfg *config.Config) (names []string, err error) {
	for _, e := range cfg.Exits {
		if !e.IsEnabled() {
			continue
		}
		if err := reversesvc.Start(e.Tag); err != nil {
			return nil, fmt.Errorf("failed to start the reverse tunnel %s: %w", e.Tag, err)
		}
		names = append(names, reversesvc.ServiceName(e.Tag))
	}
	return names, nil
}

// withProxy adds the SOCKS proxy if one of the tunnels needs it.
func withProxy(cfg *config.Config, names []string) []string {
	if len(proxiedTunnels(cfg, names)) > 0 {
		names = append(names, proxy.ServiceName)
	}
	return names
}

// startLoadedConfig starts the router for cfg and checks that its services
// are still running after healthCheckDelay. systemctl start returns as soon as
// a Type=simple service forks, so this is what catches a service that crashes
// on start (bad key, port in use) before anything is deleted.
func startLoadedConfig(ctx *actions.Context, cfg *config.Config, checkProxy bool) error {
	exits, err := startExits(cfg)
	if err != nil {
		return err
	}
	if cfg.IsSingleMode() && cfg.Route.Active == "" {
		if len(exits) == 0 {
			ctx.Output.Info("No active tunnel; nothing to start.")
		}
		return checkRunning(exits)
	}

	ctx.Output.Info("Starting router...")
	r, err := router.New(cfg)
	if err != nil {
		return fmt.Errorf("failed to create router: %w", err)
	}
	if err := r.Start(); err != nil {
		return fmt.Errorf("failed to start router: %w", err)
	}

	check := append(servicesToRun(cfg), exits...)
	if checkProxy && !slices.Contains(check, proxy.ServiceName) {
		check = append(check, proxy.ServiceName)
	}
	if err := downDNSError(cfg, notRunning(check)); err != nil {
		return err
	}
	ctx.Output.Status("Router started")
	return nil
}

// reconfigureProxy rewrites the SOCKS proxy's unit and, if restart is set,
// restarts it so it serves the new config's port and credentials.
func reconfigureProxy(ctx *actions.Context, restart bool) {
	if !proxy.IsInstalled() {
		return
	}
	if err := proxy.CreateService(); err != nil {
		ctx.Output.Warning(fmt.Sprintf("Failed to write the SOCKS proxy service: %v", err))
		return
	}
	if !restart {
		ctx.Output.Status("SOCKS proxy left stopped (it was not running)")
		return
	}
	if err := proxy.Restart(); err != nil {
		ctx.Output.Warning(fmt.Sprintf("Failed to restart the SOCKS proxy: %v", err))
		return
	}
	ctx.Output.Status("SOCKS proxy restarted")
}

// removeOrphanTunnelDirs deletes the key directories of tunnels that were in
// the previous config and are not in the new one. A directory is kept when any
// configured tunnel still reads a file inside it, and symlinks are never
// followed. Without a readable previous config nothing is deleted.
func removeOrphanTunnelDirs(ctx *actions.Context, prevCfg, newCfg *config.Config) {
	for _, dir := range orphanTunnelDirs(prevCfg, newCfg) {
		if err := os.RemoveAll(dir); err != nil {
			ctx.Output.Warning(fmt.Sprintf("Failed to remove %s: %v", dir, err))
			continue
		}
		ctx.Output.Status(fmt.Sprintf("Removed key directory %s", dir))
	}
}

// orphanTunnelDirs returns the key directories removeOrphanTunnelDirs deletes.
func orphanTunnelDirs(prevCfg, newCfg *config.Config) []string {
	if prevCfg == nil {
		return nil
	}

	var dirs []string
	for i := range prevCfg.Tunnels {
		t := &prevCfg.Tunnels[i]
		if newCfg.GetTunnelByTag(t.Tag) != nil {
			continue
		}
		dir := t.Dir()
		fi, err := os.Lstat(dir)
		if err != nil || !fi.IsDir() {
			continue // missing, or a symlink or file: leave it alone
		}
		if !keysInDir(newCfg, dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// keysInDir reports whether a tunnel in cfg has a configured key file
// inside dir.
func keysInDir(cfg *config.Config, dir string) bool {
	resolved := resolvePath(dir)
	for i := range cfg.Tunnels {
		for _, p := range configuredKeyPaths(&cfg.Tunnels[i]) {
			for _, q := range []string{filepath.Clean(p), resolvePath(p)} {
				if pathWithin(q, dir) || pathWithin(q, resolved) {
					return true
				}
			}
		}
	}
	return false
}

func removeDirs(dirs []string) {
	for _, d := range dirs {
		_ = os.RemoveAll(d)
	}
}

// printConnectionInfo shows what clients need for each tunnel.
func printConnectionInfo(ctx *actions.Context, cfg *config.Config) {
	ctx.Output.Info("Connection Info:")
	if b := cfg.GetBackendByTag(config.BuiltinSocksTag); b != nil && b.IsBuiltinSocks() {
		if b.HasSocksAuth() {
			ctx.Output.Printf("\n  SOCKS proxy: user %s (password: dnstm backend status -t socks)\n", b.Socks.User)
		} else {
			ctx.Output.Printf("\n  SOCKS proxy: no authentication (to turn it on: dnstm backend auth -t socks --user USER --password-stdin)\n")
		}
	}
	for i := range cfg.Tunnels {
		t := &cfg.Tunnels[i]
		ctx.Output.Printf("\n  %s (%s):\n", t.Tag, t.Domain)
		switch t.Transport {
		case config.TransportSlipstream:
			if fp, err := certs.ReadCertificateFingerprint(t.CertPath()); err == nil {
				ctx.Output.Printf("    Fingerprint: %s\n", certs.FormatFingerprint(fp))
				ctx.Output.Printf("    Cert:        %s\n", t.CertPath())
				ctx.Output.Printf("    Key:         %s\n", t.Slipstream.Key)
			}
		case config.TransportDNSTT, config.TransportVayDNS:
			priv := t.PrivateKeyPath()
			if pub, err := keys.PublicKeyForFile(priv); err == nil {
				ctx.Output.Printf("    Public Key:   %s\n", pub)
				ctx.Output.Printf("    Private Key:  %s\n", priv)
			}
			if cfg.IsReverse(t) {
				ctx.Output.Printf("    Reverse:      proxy and its login: dnstm reverse status -t %[1]s; link for the other server: dnstm reverse share -t %[1]s\n", t.Tag)
			}
		}
	}
	ctx.Output.Println()
}
