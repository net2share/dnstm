package handlers

import (
	"fmt"
	"io"
	"os"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/network"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/system"
	"github.com/net2share/dnstm/internal/transport"
	"github.com/net2share/dnstm/internal/updater"
)

const installPath = binary.DnstmPath

func init() {
	actions.SetSystemHandler(actions.ActionInstall, HandleInstall)
}

// HandleInstall performs system installation.
func HandleInstall(ctx *actions.Context) error {
	force := ctx.GetBool("force")
	// A reinstall keeps the upgrade state: steps that failed must still run.
	newInstall := !router.IsInitialized()

	// Check if already installed
	if router.IsInitialized() && !force {
		// If binaries are missing, install just the missing ones
		missing := transport.GetMissingBinaries()
		if len(missing) > 0 {
			return installMissingBinaries(ctx, missing)
		}
		return fmt.Errorf("dnstm is already installed. Use --force to reinstall")
	}

	modeStr := ctx.GetString("mode")

	// Default to single mode if not specified
	if modeStr == "" {
		modeStr = "single"
	}
	if modeStr != "single" && modeStr != "multi" {
		return fmt.Errorf("invalid mode: %s (must be 'single' or 'multi')", modeStr)
	}

	if ctx.IsInteractive {
		ctx.Output.BeginProgress("Install dnstm")
	} else {
		ctx.Output.Println()
	}

	ctx.Output.Info("Installing dnstm components...")

	// Step 0: Ensure dnstm binary is installed at the standard path
	if err := ensureDnstmInstalled(ctx); err != nil {
		return fmt.Errorf("failed to install dnstm binary: %w", err)
	}

	// Step 1: Create dnstm user
	ctx.Output.Info("Creating dnstm user...")
	if err := system.CreateDnstmUser(); err != nil {
		return fmt.Errorf("failed to create dnstm user: %w", err)
	}
	ctx.Output.Status("dnstm user ready")

	// Step 2: Initialize router
	ctx.Output.Info("Initializing router...")
	if err := router.Initialize(); err != nil {
		return fmt.Errorf("failed to initialize router: %w", err)
	}
	ctx.Output.Status("Router initialized")

	// Step 3: Set operating mode and ensure built-in backends
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	cfg.Route.Mode = modeStr
	cfg.EnsureBuiltinBackends()
	if err := cfg.Save(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}
	ctx.Output.Status(fmt.Sprintf("Mode set to %s", GetModeDisplayName(cfg.Route.Mode)))

	// Step 4: Create DNS router service
	svc := dnsrouter.NewService()
	if err := svc.CreateService(); err != nil {
		ctx.Output.Warning("DNS router service: " + err.Error())
	} else {
		ctx.Output.Status("DNS router service created")
	}

	// Step 5: Install binaries
	ctx.Output.Println()
	ctx.Output.Info("Installing transport binaries...")

	// Status callback routes output through the context
	statusFn := func(msg string) { ctx.Output.Status(msg) }

	if err := transport.EnsureDnsttInstalledWithStatus(statusFn); err != nil {
		return fmt.Errorf("failed to install dnstt-server: %w", err)
	}

	if err := transport.EnsureSlipstreamInstalledWithStatus(statusFn); err != nil {
		return fmt.Errorf("failed to install slipstream-server: %w", err)
	}

	if err := transport.EnsureShadowsocksInstalledWithStatus(statusFn); err != nil {
		return fmt.Errorf("failed to install ssserver: %w", err)
	}

	if err := transport.EnsureVayDNSInstalledWithStatus(statusFn); err != nil {
		return fmt.Errorf("failed to install vaydns-server: %w", err)
	}

	if err := transport.EnsureSSHTunUserInstalledWithStatus(statusFn); err != nil {
		ctx.Output.Warning("sshtun-user: " + err.Error())
	}

	// The built-in SOCKS proxy is dnstm itself, serving the socks backend.
	if err := ensureSocksProxy(ctx, cfg); err != nil {
		ctx.Output.Warning("SOCKS proxy: " + err.Error())
	}

	// Step 6: Configure firewall
	ctx.Output.Println()
	ctx.Output.Info("Configuring firewall...")
	switch err := network.AllowPort53(); {
	case network.DetectFirewall() == network.FirewallNone:
		ctx.Output.Status("No firewall found; nothing to open")
	case err != nil:
		ctx.Output.Warning("Firewall configuration: " + err.Error())
	default:
		ctx.Output.Status("Firewall configured (port 53 UDP/TCP)")
	}

	// Step 7: Create version manifest
	if err := createVersionManifest(ctx); err != nil {
		ctx.Output.Warning("Failed to create version manifest: " + err.Error())
	}
	// A new install is current: no upgrade step applies to it.
	if newInstall {
		if err := MarkUpgradesApplied(); err != nil {
			ctx.Output.Warning("Failed to record the upgrade state: " + err.Error())
		}
	}

	ctx.Output.Success("Installation complete!")

	// Show next steps (different for CLI vs interactive)
	if ctx.IsInteractive {
		ctx.Output.Println()
		ctx.Output.Info("Next: Select 'Backends' > 'Add' for custom backends (optional)")
		ctx.Output.Info("Next: Select 'Tunnels' > 'Add' to create a tunnel")
		ctx.Output.EndProgress()
	} else {
		ctx.Output.Println()
		ctx.Output.Info("Next steps:")
		ctx.Output.Println("  1. Add backend (optional): dnstm backend add")
		ctx.Output.Println("  2. Add tunnel: dnstm tunnel add")
		ctx.Output.Println()
	}

	return nil
}

// ensureDnstmInstalled copies the current binary to /usr/local/bin/dnstm if needed.
// This ensures services always use the correct binary path.
func ensureDnstmInstalled(ctx *actions.Context) error {
	currentExe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("failed to get current executable: %w", err)
	}

	// If already running from install path, nothing to do
	if currentExe == installPath {
		ctx.Output.Status("dnstm binary already at " + installPath)
		return nil
	}

	// Check if install path exists and is the same file
	destInfo, err := os.Stat(installPath)
	if err == nil {
		srcInfo, err := os.Stat(currentExe)
		if err == nil && os.SameFile(srcInfo, destInfo) {
			ctx.Output.Status("dnstm binary already at " + installPath)
			return nil
		}
	}

	// Copy current binary to install path
	ctx.Output.Info("Installing dnstm binary to " + installPath + "...")

	src, err := os.Open(currentExe)
	if err != nil {
		return fmt.Errorf("failed to open source binary: %w", err)
	}
	defer src.Close()

	// Create temp file first, then rename (atomic)
	tmpPath := installPath + ".tmp"
	dst, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0755)
	if err != nil {
		return fmt.Errorf("failed to create destination: %w", err)
	}

	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		os.Remove(tmpPath)
		return fmt.Errorf("failed to copy binary: %w", err)
	}
	dst.Close()

	// Rename temp to final (atomic on same filesystem)
	if err := os.Rename(tmpPath, installPath); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("failed to install binary: %w", err)
	}

	ctx.Output.Status("dnstm binary installed to " + installPath)
	return nil
}

// installMissingBinaries installs only the binaries that are missing.
// This handles the upgrade case where a new dnstm version adds a new transport binary.
func installMissingBinaries(ctx *actions.Context, missing []string) error {
	if ctx.IsInteractive {
		ctx.Output.BeginProgress("Install Missing Binaries")
	}

	ctx.Output.Info("Installing missing transport binaries...")
	statusFn := func(msg string) { ctx.Output.Status(msg) }

	for _, name := range missing {
		binType := binary.BinaryType(name)
		switch binType {
		case binary.BinaryDNSTTServer:
			if err := transport.EnsureDnsttInstalledWithStatus(statusFn); err != nil {
				return fmt.Errorf("failed to install %s: %w", name, err)
			}
		case binary.BinarySlipstreamServer:
			if err := transport.EnsureSlipstreamInstalledWithStatus(statusFn); err != nil {
				return fmt.Errorf("failed to install %s: %w", name, err)
			}
		case binary.BinarySSServer:
			if err := transport.EnsureShadowsocksInstalledWithStatus(statusFn); err != nil {
				return fmt.Errorf("failed to install %s: %w", name, err)
			}
		case binary.BinaryVayDNSServer:
			if err := transport.EnsureVayDNSInstalledWithStatus(statusFn); err != nil {
				return fmt.Errorf("failed to install %s: %w", name, err)
			}
		case binary.BinarySSHTunUser:
			if err := transport.EnsureSSHTunUserInstalledWithStatus(statusFn); err != nil {
				ctx.Output.Warning("sshtun-user: " + err.Error())
			}
		default:
			ctx.Output.Warning(fmt.Sprintf("Unknown binary: %s", name))
		}
	}

	// Update version manifest with installed versions
	manifest, err := updater.LoadManifest()
	if err != nil {
		manifest = updater.NewManifest()
	}
	for _, name := range missing {
		def, ok := binary.GetDef(binary.BinaryType(name))
		if ok && def.PinnedVersion != "" {
			manifest.SetVersion(name, def.PinnedVersion)
		}
	}
	if err := manifest.Save(); err != nil {
		ctx.Output.Warning("Failed to update version manifest: " + err.Error())
	}

	ctx.Output.Success("Missing binaries installed!")

	if ctx.IsInteractive {
		ctx.Output.EndProgress()
	}

	return nil
}

// createVersionManifest creates the initial version manifest after installation.
// Uses pinned versions from binary definitions as the source of truth.
func createVersionManifest(ctx *actions.Context) error {
	manifest := updater.NewManifest()

	for _, def := range binary.ServerBinaries() {
		if def.SkipUpdate || def.PinnedVersion == "" {
			continue
		}
		manifest.SetVersion(string(def.Type), def.PinnedVersion)
	}

	return manifest.Save()
}

// ensureSocksProxy writes the SOCKS proxy's unit and (re)starts it, on the
// configured port or, the first time, on a free one.
func ensureSocksProxy(ctx *actions.Context, cfg *config.Config) error {
	if cfg.Proxy.Port == 0 {
		port, err := proxy.FindAvailablePort()
		if err != nil {
			return err
		}
		cfg.Proxy.Port = port
		cfg.UpdateSocksBackendPort(port)
		if err := cfg.Save(); err != nil {
			return fmt.Errorf("failed to save the proxy port: %w", err)
		}
	}
	running := proxy.IsRunning()
	if err := proxy.CreateService(); err != nil {
		return err
	}
	start := proxy.Start
	if running {
		start = proxy.Restart // to apply the rewritten unit
	}
	if err := start(); err != nil {
		return err
	}
	auth := "no authentication"
	if b := cfg.GetBackendByTag(config.BuiltinSocksTag); b != nil && b.HasSocksAuth() {
		auth = "user " + b.Socks.User
	}
	ctx.Output.Status(fmt.Sprintf("SOCKS proxy running on port %d (%s)", cfg.Proxy.Port, auth))
	return nil
}
