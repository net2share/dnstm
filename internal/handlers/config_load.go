package handlers

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/certs"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/keys"
	"github.com/net2share/dnstm/internal/proxy"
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
	// managed is true when the tunnel's key material lives in dir, where it is
	// reused if present and generated otherwise. When false, the config points
	// at user-provided files outside dir, which are used as-is.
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
//  3. Apply: stop the old services, write the new config and units. If this
//     fails, the previous config and units are restored.
//  4. Start the router. Key directories of tunnels that are no longer
//     configured are removed only after it starts.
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

	ctx.Output.Println()
	ctx.Output.Info(fmt.Sprintf("Loading configuration from %s...", filePath))
	ctx.Output.Println()

	newCfg, err := config.LoadFromPath(filePath)
	if err != nil {
		return fmt.Errorf("failed to parse config file: %w", err)
	}

	// The current system config, if any. Used for the proxy port and to roll back.
	prevCfg, err := config.Load()
	if err != nil {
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

	// Phase 2: provision key material. Additive only.
	createdDirs, err := provisionTunnelKeys(ctx, newCfg, plans)
	if err != nil {
		removeDirs(createdDirs)
		return fmt.Errorf("%w (existing setup left unchanged)", err)
	}

	// Phase 3: apply.
	ctx.Output.Println()
	ctx.Output.Info("Applying configuration...")
	if err := applyLoadedConfig(ctx, prevCfg, newCfg, plans); err != nil {
		ctx.Output.Warning(fmt.Sprintf("Applying the new configuration failed: %v", err))
		restorePreviousConfig(ctx, prevCfg, newCfg)
		removeDirs(createdDirs)
		return fmt.Errorf("failed to apply configuration: %w", err)
	}

	// Phase 4: start. Old key material is still on disk, so a failure here can
	// still be rolled back.
	ctx.Output.Println()
	ctx.Output.Info("Starting router...")
	r, err := router.New(newCfg)
	if err == nil {
		err = r.Start()
	}
	if err != nil {
		ctx.Output.Warning(fmt.Sprintf("The router failed to start with the new configuration: %v", err))
		restorePreviousConfig(ctx, prevCfg, newCfg)
		removeDirs(createdDirs)
		return fmt.Errorf("failed to start router: %w", err)
	}
	ctx.Output.Status("Router started")

	removeOrphanTunnelDirs(ctx, newCfg)
	pruneStaleKeyFiles(newCfg, plans)

	ctx.Output.Println()
	ctx.Output.Success("Configuration loaded successfully!")
	ctx.Output.Println()

	ctx.Output.Info("Summary:")
	ctx.Output.Printf("  Config:   %s\n", config.GetConfigPath())
	ctx.Output.Printf("  Mode:     %s\n", GetModeDisplayName(newCfg.Route.Mode))
	ctx.Output.Printf("  Backends: %d\n", len(newCfg.Backends))
	ctx.Output.Printf("  Tunnels:  %d\n", len(newCfg.Tunnels))
	ctx.Output.Println()

	printConnectionInfo(ctx, newCfg)
	return nil
}

// prepareLoadedConfig fills in derived values and validates a config read from
// a file. It is shared by config load and config validate so the two agree.
func prepareLoadedConfig(cfg, prevCfg *config.Config) error {
	resolveProxyPort(cfg, prevCfg)

	// Add built-in backends so tunnels may reference them.
	cfg.EnsureBuiltinBackends()

	// Apply defaults before validating, so validation sees the effective values.
	cfg.ApplyDefaults()

	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	for i := range cfg.Tunnels {
		t := &cfg.Tunnels[i]
		if err := checkKeyPathShape(t); err != nil {
			return fmt.Errorf("invalid configuration: %w", err)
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
	if b := cfg.GetBackendByTag("socks"); b != nil && b.Type == config.BackendSOCKS {
		if host, portStr, err := net.SplitHostPort(b.Address); err == nil && host == "127.0.0.1" {
			if port, err := strconv.Atoi(portStr); err == nil && port > 0 {
				cfg.Proxy.Port = port
				return
			}
		}
	}
	if prevCfg != nil && prevCfg.Proxy.Port != 0 {
		cfg.Proxy.Port = prevCfg.Proxy.Port
	}
}

// isManagedPath reports whether path is a file directly inside dir.
func isManagedPath(dir, path string) bool {
	return filepath.Dir(filepath.Clean(path)) == filepath.Clean(dir)
}

// checkKeyPathShape validates the form of a tunnel's key paths without
// touching the filesystem.
func checkKeyPathShape(t *config.TunnelConfig) error {
	dir := t.Dir()
	switch t.Transport {
	case config.TransportSlipstream:
		var cert, key string
		if t.Slipstream != nil {
			cert, key = t.Slipstream.Cert, t.Slipstream.Key
		}
		if (cert == "") != (key == "") {
			return fmt.Errorf("tunnel '%s': set both slipstream.cert and slipstream.key, or neither", t.Tag)
		}
		for _, p := range []string{cert, key} {
			if p != "" && !isManagedPath(dir, p) && !filepath.IsAbs(p) {
				return fmt.Errorf("tunnel '%s': key path %q must be absolute", t.Tag, p)
			}
		}
	case config.TransportDNSTT, config.TransportVayDNS:
		p := configuredPrivateKeyPath(t)
		if p != "" && !isManagedPath(dir, p) && !filepath.IsAbs(p) {
			return fmt.Errorf("tunnel '%s': private key path %q must be absolute", t.Tag, p)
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

// planTunnels runs the pre-flight checks that need the system: user-provided
// key files must exist and be readable, and listen addresses must resolve.
func planTunnels(cfg *config.Config) (map[string]*tunnelPlan, error) {
	sg := router.NewServiceGenerator()
	plans := make(map[string]*tunnelPlan, len(cfg.Tunnels))

	for i := range cfg.Tunnels {
		t := &cfg.Tunnels[i]
		plan := &tunnelPlan{dir: t.Dir()}

		external := externalKeyPaths(t, plan.dir)
		plan.managed = len(external) == 0
		for _, p := range external {
			if err := checkReadableByDnstm(t.Tag, p); err != nil {
				return nil, err
			}
		}

		bind, err := sg.GetBindOptions(t, tunnelServiceMode(cfg, t))
		if err != nil {
			return nil, fmt.Errorf("tunnel '%s': %w", t.Tag, err)
		}
		plan.bind = bind

		plans[t.Tag] = plan
	}
	return plans, nil
}

// externalKeyPaths returns the tunnel's key paths that point outside its
// managed directory. An empty result means the keys are managed by dnstm.
func externalKeyPaths(t *config.TunnelConfig, dir string) []string {
	var paths []string
	switch t.Transport {
	case config.TransportSlipstream:
		if t.Slipstream != nil && t.Slipstream.Cert != "" {
			if !isManagedPath(dir, t.Slipstream.Cert) || !isManagedPath(dir, t.Slipstream.Key) {
				paths = append(paths, t.Slipstream.Cert, t.Slipstream.Key)
			}
		}
	case config.TransportDNSTT, config.TransportVayDNS:
		if p := configuredPrivateKeyPath(t); p != "" && !isManagedPath(dir, p) {
			paths = append(paths, p)
		}
	}
	return paths
}

func checkReadableByDnstm(tag, path string) error {
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("tunnel '%s': key file not found: %s", tag, path)
	}
	canRead, err := system.CanDnstmUserReadFile(path)
	if err != nil {
		return fmt.Errorf("tunnel '%s': failed to check permissions of %s: %w", tag, path, err)
	}
	if !canRead {
		return fmt.Errorf("tunnel '%s': the dnstm user cannot read %s", tag, path)
	}
	return nil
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

// applyLoadedConfig switches the system over to newCfg. Every step is
// reversible by restorePreviousConfig because no key material is deleted here.
func applyLoadedConfig(ctx *actions.Context, prevCfg, newCfg *config.Config, plans map[string]*tunnelPlan) error {
	// Stop the DNS router and old tunnels so their ports are free.
	routerSvc := dnsrouter.NewService()
	if routerSvc.IsActive() {
		if err := routerSvc.Stop(); err != nil {
			return fmt.Errorf("failed to stop DNS router: %w", err)
		}
	}
	if prevCfg != nil {
		for i := range prevCfg.Tunnels {
			t := router.NewTunnel(&prevCfg.Tunnels[i])
			if newCfg.GetTunnelByTag(t.Tag) == nil {
				// No longer configured: remove its unit. Its keys stay until the
				// new config is running.
				if err := t.RemoveService(); err != nil {
					return fmt.Errorf("failed to remove service for %s: %w", t.Tag, err)
				}
				ctx.Output.Status(fmt.Sprintf("Removed tunnel %s", t.Tag))
				continue
			}
			// Still configured: stop it; its unit is rewritten below.
			_ = service.StopService(t.ServiceName)
		}
	}

	if err := newCfg.Save(); err != nil {
		return fmt.Errorf("failed to save configuration: %w", err)
	}
	ctx.Output.Status("Configuration saved to " + config.GetConfigPath())

	for i := range newCfg.Tunnels {
		t := &newCfg.Tunnels[i]
		backend := newCfg.GetBackendByTag(t.Backend)
		if backend == nil {
			return fmt.Errorf("backend '%s' not found for tunnel '%s'", t.Backend, t.Tag)
		}
		if err := writeTunnelUnit(t, backend, plans[t.Tag].bind); err != nil {
			return fmt.Errorf("failed to create service for %s: %w", t.Tag, err)
		}
		ctx.Output.Status(fmt.Sprintf("Service ready for %s", t.Tag))
	}

	reconfigureMicrosocks(ctx, newCfg)
	return nil
}

// restorePreviousConfig undoes applyLoadedConfig after a failure.
func restorePreviousConfig(ctx *actions.Context, prevCfg, newCfg *config.Config) {
	// Remove units created for tunnels that only exist in the new config.
	for i := range newCfg.Tunnels {
		tag := newCfg.Tunnels[i].Tag
		if prevCfg == nil || prevCfg.GetTunnelByTag(tag) == nil {
			_ = router.NewTunnel(&newCfg.Tunnels[i]).RemoveService()
		}
	}

	if prevCfg == nil {
		ctx.Output.Warning("No previous configuration to restore.")
		return
	}

	if err := prevCfg.Save(); err != nil {
		ctx.Output.Warning(fmt.Sprintf("Failed to restore previous configuration: %v", err))
		return
	}

	sg := router.NewServiceGenerator()
	for i := range prevCfg.Tunnels {
		t := &prevCfg.Tunnels[i]
		backend := prevCfg.GetBackendByTag(t.Backend)
		if backend == nil {
			ctx.Output.Warning(fmt.Sprintf("Cannot restore %s: backend '%s' not found", t.Tag, t.Backend))
			continue
		}
		bind, err := sg.GetBindOptions(t, tunnelServiceMode(prevCfg, t))
		if err == nil {
			err = writeTunnelUnit(t, backend, bind)
		}
		if err != nil {
			ctx.Output.Warning(fmt.Sprintf("Cannot restore %s: %v", t.Tag, err))
		}
	}

	r, err := router.New(prevCfg)
	if err == nil {
		err = r.Start()
	}
	if err != nil {
		ctx.Output.Warning(fmt.Sprintf("Previous configuration restored, but the router did not start: %v", err))
		return
	}
	ctx.Output.Status("Previous configuration restored")
}

// reconfigureMicrosocks applies the SOCKS port and credentials from cfg.
func reconfigureMicrosocks(ctx *actions.Context, cfg *config.Config) {
	if !proxy.IsMicrosocksInstalled() {
		return
	}
	port := cfg.Proxy.Port
	if port == 0 {
		port = 1080
	}
	var user, pass string
	if b := cfg.GetBackendByTag("socks"); b != nil && b.HasSocksAuth() {
		user, pass = b.Socks.User, b.Socks.Password
	}
	if err := proxy.ConfigureMicrosocksWithAuth(port, user, pass); err != nil {
		ctx.Output.Warning(fmt.Sprintf("Failed to reconfigure microsocks: %v", err))
		return
	}
	if err := proxy.RestartMicrosocks(); err != nil {
		ctx.Output.Warning(fmt.Sprintf("Failed to restart microsocks: %v", err))
		return
	}
	ctx.Output.Status(fmt.Sprintf("Microsocks reconfigured on port %d", port))
}

// removeOrphanTunnelDirs deletes key directories of tunnels that are no longer
// configured, except directories that a configured tunnel still reads from.
func removeOrphanTunnelDirs(ctx *actions.Context, cfg *config.Config) {
	keep := make(map[string]bool)
	for i := range cfg.Tunnels {
		t := &cfg.Tunnels[i]
		keep[filepath.Clean(t.Dir())] = true
		for _, p := range externalKeyPaths(t, t.Dir()) {
			keep[filepath.Dir(filepath.Clean(p))] = true
		}
	}

	entries, err := os.ReadDir(config.TunnelsDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		// Only real directories; never follow a symlink out of TunnelsDir.
		if !e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		dir := filepath.Join(config.TunnelsDir, e.Name())
		if keep[dir] {
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			ctx.Output.Warning(fmt.Sprintf("Failed to remove key directory of %s: %v", e.Name(), err))
			continue
		}
		ctx.Output.Status(fmt.Sprintf("Removed key directory of %s", e.Name()))
	}
}

// pruneStaleKeyFiles removes key files of another transport from managed
// tunnel directories, left behind when a tag changed transport.
func pruneStaleKeyFiles(cfg *config.Config, plans map[string]*tunnelPlan) {
	for i := range cfg.Tunnels {
		t := &cfg.Tunnels[i]
		plan := plans[t.Tag]
		if plan == nil || !plan.managed {
			continue
		}
		var stale []string
		switch t.Transport {
		case config.TransportSlipstream:
			stale = []string{keys.PrivateKeyFile, keys.PublicKeyFile}
		case config.TransportDNSTT, config.TransportVayDNS:
			stale = []string{certs.CertFile, certs.KeyFile}
		}
		for _, name := range stale {
			_ = os.Remove(filepath.Join(plan.dir, name))
		}
	}
}

func removeDirs(dirs []string) {
	for _, d := range dirs {
		_ = os.RemoveAll(d)
	}
}

// printConnectionInfo shows what clients need for each tunnel.
func printConnectionInfo(ctx *actions.Context, cfg *config.Config) {
	ctx.Output.Info("Connection Info:")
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
		}
	}
	ctx.Output.Println()
}
