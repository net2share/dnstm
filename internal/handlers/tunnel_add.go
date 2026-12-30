package handlers

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/certs"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/keys"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/transport"
	"github.com/net2share/dnstm/internal/ui"
	"github.com/net2share/go-corelib/tui"
)

func init() {
	actions.SetTunnelHandler(actions.ActionTunnelAdd, HandleTunnelAdd)
}

// HandleTunnelAdd adds a new tunnel.
func HandleTunnelAdd(ctx *actions.Context) error {
	if err := CheckRequirements(ctx, true, true); err != nil {
		return err
	}

	cfg, err := LoadConfig(ctx)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	// Report an invalid existing config before any prompt.
	if err := cfg.Validate(); err != nil {
		return invalidConfigError(err)
	}

	if ctx.IsInteractive {
		return addTunnelInteractive(ctx, cfg)
	}
	return addTunnelNonInteractive(ctx, cfg)
}

func addTunnelInteractive(ctx *actions.Context, cfg *config.Config) error {
	tunnelCfg, err := askTunnel(ctx, cfg)
	if err != nil || tunnelCfg == nil {
		return err
	}
	return createTunnel(ctx, tunnelCfg, cfg)
}

// askTunnel asks for the settings of a new tunnel. It returns nil if the user
// cancelled.
func askTunnel(ctx *actions.Context, cfg *config.Config) (*config.TunnelConfig, error) {
	// Select transport type
	var transportMenu []tui.MenuOption
	for _, o := range actions.TransportOptions() {
		transportMenu = append(transportMenu, tui.MenuOption{Label: o.Label, Value: o.Value})
	}
	transportType, err := ui.RunMenu(tui.MenuConfig{
		Title:   "Transport Type",
		Options: transportMenu,
	})
	if err != nil {
		return nil, err
	}
	if transportType == "" {
		return nil, nil
	}

	// Select backend
	backendOptions := buildBackendOptions(cfg, config.TransportType(transportType))
	if len(backendOptions) == 0 {
		return nil, actions.NewActionError(
			"no compatible backends available",
			"Add a backend first with 'dnstm backend add'",
		)
	}

	backendTag, err := ui.RunMenu(tui.MenuConfig{
		Title:   "Backend",
		Options: backendOptions,
	})
	if err != nil {
		return nil, err
	}
	if backendTag == "" {
		return nil, nil
	}

	// Validate backend exists
	backend := cfg.GetBackendByTag(backendTag)
	if backend == nil {
		return nil, actions.BackendNotFoundError(backendTag)
	}

	// Get or generate tag
	tag := ctx.GetString("tag")

	checkTag := func(v string) error {
		v = router.NormalizeTag(v)
		if err := router.ValidateTag(v); err != nil {
			return err
		}
		if taken := cfg.TunnelTagTaken(v); taken != "" {
			return fmt.Errorf("tunnel '%s' already exists", taken)
		}
		return nil
	}
	if tag == "" {
		var ok bool
		tag, ok, err = promptUntilValid("Tunnel Tag", "", router.GenerateUniqueTunnelTag(cfg.Tunnels), checkTag)
		if err != nil || !ok {
			return nil, err
		}
	} else if err := checkTag(tag); err != nil {
		return nil, fmt.Errorf("invalid tag: %w", err)
	}
	tag = router.NormalizeTag(tag)

	// Get domain
	domain, ok, err := promptUntilValid("Domain", "e.g., t1.example.com", "", func(v string) error {
		if v = config.NormalizeDomain(v); v == "" {
			return errors.New("domain is required")
		}
		if err := cfg.CheckNewDomain(v); err != nil {
			return err
		}
		return usableDomain(config.TransportType(transportType), v, config.VayDNSConfig{})
	})
	if err != nil || !ok {
		return nil, err
	}
	domain = config.NormalizeDomain(domain)

	// Get MTU for DNSTT/VayDNS
	mtu := config.DefaultMTU
	if config.TransportType(transportType) == config.TransportDNSTT || config.TransportType(transportType) == config.TransportVayDNS {
		mtuStr, ok, err := promptUntilValid("MTU", "DNS packet MTU (512-1400)", strconv.Itoa(config.DefaultMTU), intBetween("MTU", 512, 1400))
		if err != nil || !ok {
			return nil, err
		}
		mtu, _ = strconv.Atoi(mtuStr)
	}

	var vaydnsDnsttCompat bool
	var vaydnsQueueSize int
	var vaydnsIdleTimeout, vaydnsKeepAlive, vaydnsRecordType string
	var vaydnsAdv vaydnsAdvanced
	if config.TransportType(transportType) == config.TransportVayDNS {
		description := "Enable only if clients use dnstt-client and don't have vaydns-client. Uses 8-byte client IDs. May not work on some highly restricted UDP resolvers."
		if usableDomain(config.TransportVayDNS, domain, config.VayDNSConfig{DnsttCompat: true}) != nil {
			description = "The domain is too long for it, so choose No."
		}
		for {
			confirm, ok, err := confirmOrCancel(tui.ConfirmConfig{Title: "DNSTT-compatible wire format?", Description: description})
			if err != nil || !ok {
				return nil, err
			}
			vaydnsDnsttCompat = confirm
			if !confirm || usableDomain(config.TransportVayDNS, domain, config.VayDNSConfig{DnsttCompat: true}) == nil {
				break
			}
		}

		// idle_timeout
		defaultIdle := "10s"
		if vaydnsDnsttCompat {
			defaultIdle = "2m"
		}
		vaydnsIdleTimeout, ok, err = promptUntilValid("Idle Timeout", "Session idle timeout (e.g. 60s, 2m)", defaultIdle, config.CheckInterval)
		if err != nil || !ok {
			return nil, err
		}

		// keepalive
		defaultKeep := "2s"
		if vaydnsDnsttCompat {
			defaultKeep = "10s"
		}
		idleDur, _ := time.ParseDuration(vaydnsIdleTimeout)
		vaydnsKeepAlive, ok, err = promptUntilValid("Keepalive Interval", "Keepalive ping interval; must be less than idle timeout", defaultKeep, func(v string) error {
			if err := config.CheckInterval(v); err != nil {
				return err
			}
			if keepDur, _ := time.ParseDuration(v); keepDur >= idleDur {
				return errors.New("keepalive must be less than idle timeout")
			}
			return nil
		})
		if err != nil || !ok {
			return nil, err
		}

		// queue-size
		qsStr, ok, err := promptUntilValid("Queue Size", "Packet queue size for transport (32-65535)", "512", intBetween("Queue size", 32, 65535))
		if err != nil || !ok {
			return nil, err
		}
		vaydnsQueueSize, _ = strconv.Atoi(qsStr)

		// record-type: only if not dnstt-compat (compat forces txt)
		if !vaydnsDnsttCompat {
			rtOptions := []tui.MenuOption{
				{Label: "TXT", Value: "txt"},
				{Label: "CNAME", Value: "cname"},
				{Label: "NS", Value: "ns"},
				{Label: "MX", Value: "mx"},
				{Label: "SRV", Value: "srv"},
				{Label: "A", Value: "a"},
				{Label: "AAAA", Value: "aaaa"},
			}
			problem := ""
			for {
				vaydnsRecordType, err = ui.RunMenu(tui.MenuConfig{
					Title:       "DNS Record Type",
					Description: problem,
					Options:     rtOptions,
				})
				if err != nil || vaydnsRecordType == "" {
					return nil, err
				}
				unusable := usableDomain(config.TransportVayDNS, domain, config.VayDNSConfig{RecordType: vaydnsRecordType})
				if unusable == nil {
					break
				}
				problem = tui.WarnStyle.Render("⚠ " + unusable.Error())
			}

			if lo := config.MinMTURecordTypeA; vaydnsRecordType == "a" && mtu < lo {
				mtuStr, ok, err := promptUntilValid("MTU", fmt.Sprintf("Type A needs an MTU of at least %d (%d-1400)", lo, lo), strconv.Itoa(config.DefaultMTU), intBetween("MTU", lo, 1400))
				if err != nil || !ok {
					return nil, err
				}
				mtu, _ = strconv.Atoi(mtuStr)
			}
		}

		vaydnsAdv, ok, err = promptVayDNSAdvanced(domain, vaydnsDnsttCompat, vaydnsQueueSize)
		if err != nil || !ok {
			return nil, err
		}
	}

	// Build tunnel config
	tunnelCfg := &config.TunnelConfig{
		Tag:       tag,
		Transport: config.TransportType(transportType),
		Backend:   backendTag,
		Domain:    domain,
	}

	// Transport-specific configuration
	if tunnelCfg.Transport == config.TransportDNSTT {
		tunnelCfg.DNSTT = &config.DNSTTConfig{MTU: mtu}
	}
	if tunnelCfg.Transport == config.TransportVayDNS {
		tunnelCfg.VayDNS = &config.VayDNSConfig{
			MTU:           mtu,
			DnsttCompat:   vaydnsDnsttCompat,
			ClientIDSize:  vaydnsAdv.clientIDSize,
			IdleTimeout:   vaydnsIdleTimeout,
			KeepAlive:     vaydnsKeepAlive,
			QueueSize:     vaydnsQueueSize,
			RecordType:    vaydnsRecordType,
			Fallback:      vaydnsAdv.fallback,
			KCPWindowSize: vaydnsAdv.kcpWindowSize,
			QueueOverflow: vaydnsAdv.queueOverflow,
			LogLevel:      vaydnsAdv.logLevel,
		}
	}

	return tunnelCfg, nil
}

func addTunnelNonInteractive(ctx *actions.Context, cfg *config.Config) error {
	tunnelCfg, err := tunnelFromFlags(ctx, cfg)
	if err != nil {
		return err
	}
	return createTunnel(ctx, tunnelCfg, cfg)
}

// tunnelFromFlags returns the new tunnel that the command line describes.
func tunnelFromFlags(ctx *actions.Context, cfg *config.Config) (*config.TunnelConfig, error) {
	transportStr := ctx.GetString("transport")
	backendTag := ctx.GetString("backend")
	domain := ctx.GetString("domain")
	mtu := ctx.GetInt("mtu")

	if transportStr == "" || backendTag == "" || domain == "" {
		return nil, fmt.Errorf("--transport, --backend, and --domain flags are required\n\nUsage: dnstm tunnel add --transport TYPE -b BACKEND -d DOMAIN [-t TAG]")
	}
	backendTag, err := cfg.ResolveBackendTag(backendTag)
	if err != nil {
		return nil, err
	}

	transportType := config.TransportType(transportStr)

	// Validate transport type
	if transportType != config.TransportSlipstream && transportType != config.TransportDNSTT && transportType != config.TransportVayDNS {
		return nil, fmt.Errorf("invalid transport type: %s (must be slipstream, dnstt, or vaydns)", transportType)
	}
	if err := checkTransportFlags(ctx, transportType); err != nil {
		return nil, err
	}
	if err := transport.Available(transportType); err != nil {
		return nil, err
	}

	// Validate backend exists and is compatible
	backend := cfg.GetBackendByTag(backendTag)
	if backend == nil {
		return nil, actions.BackendNotFoundError(backendTag)
	}

	if backend.Type == config.BackendReverse {
		return nil, actions.NewActionError(fmt.Sprintf("backend '%s' belongs to a reverse tunnel, and cannot get another one", backendTag),
			"For a new reverse tunnel: 'dnstm reverse add'")
	}

	if err := config.CheckTransportBackend(transportType, backend.Type); err != nil {
		return nil, actions.NewActionError("incompatible transport and backend", err.Error())
	}

	// Get tag from --tag/-t flag, or auto-generate
	tag := ctx.GetString("tag")
	if tag == "" {
		tag = router.GenerateUniqueTunnelTag(cfg.Tunnels)
	}

	tag = router.NormalizeTag(tag)
	if err := router.ValidateTag(tag); err != nil {
		return nil, fmt.Errorf("invalid tag: %w", err)
	}

	if taken := cfg.TunnelTagTaken(tag); taken != "" {
		return nil, actions.TunnelExistsError(taken)
	}

	// Build config
	tunnelCfg := &config.TunnelConfig{
		Tag:       tag,
		Transport: transportType,
		Backend:   backendTag,
		Domain:    domain,
		Port:      ctx.GetInt("port"),
	}

	// Transport-specific configuration
	if transportType == config.TransportDNSTT {
		if mtu == 0 {
			mtu = config.DefaultMTU
		}
		tunnelCfg.DNSTT = &config.DNSTTConfig{MTU: mtu}
	}
	if transportType == config.TransportVayDNS {
		if mtu == 0 {
			mtu = config.DefaultMTU
		}
		v, err := vaydnsFromFlags(ctx, mtu)
		if err != nil {
			return nil, err
		}
		tunnelCfg.VayDNS = v
	}

	return tunnelCfg, nil
}

// vaydnsFromFlags returns the VayDNS settings of a new tunnel.
func vaydnsFromFlags(ctx *actions.Context, mtu int) (*config.VayDNSConfig, error) {
	dnsttCompat := ctx.GetBool("dnstt-compat")
	cid := ctx.GetInt("clientid-size")

	recordType := ctx.GetString("record-type")

	// Validate record-type
	if recordType != "" {
		valid := false
		for _, rt := range config.ValidVayDNSRecordTypes {
			if recordType == rt {
				valid = true
				break
			}
		}
		if !valid {
			return nil, fmt.Errorf("invalid --record-type '%s' (must be one of: txt, cname, a, aaaa, mx, ns, srv)", recordType)
		}
	}

	// clientid-size is ignored by vaydns-server when dnstt-compat is set (forced to 8)
	if dnsttCompat && cid != 0 {
		return nil, fmt.Errorf("--clientid-size cannot be used with --dnstt-compat (compat mode forces 8-byte client IDs)")
	}
	if dnsttCompat && recordType != "" && recordType != "txt" {
		return nil, fmt.Errorf("--record-type must be txt when --dnstt-compat is enabled")
	}

	return &config.VayDNSConfig{
		MTU:           mtu,
		DnsttCompat:   dnsttCompat,
		ClientIDSize:  cid,
		IdleTimeout:   ctx.GetString("idle-timeout"),
		KeepAlive:     ctx.GetString("keepalive"),
		Fallback:      ctx.GetString("fallback"),
		QueueSize:     ctx.GetInt("queue-size"),
		KCPWindowSize: ctx.GetInt("kcp-window-size"),
		QueueOverflow: ctx.GetString("queue-overflow"),
		LogLevel:      ctx.GetString("log-level"),
		RecordType:    recordType,
	}, nil
}

// vaydnsFlags are the tunnel add flags that only VayDNS has.
var vaydnsFlags = []string{
	"dnstt-compat", "clientid-size", "idle-timeout", "keepalive", "fallback",
	"queue-size", "kcp-window-size", "queue-overflow", "log-level", "record-type",
}

// checkTransportFlags refuses flags that would have no effect on a tunnel of
// this transport.
func checkTransportFlags(ctx *actions.Context, t config.TransportType) error {
	var unused []string
	if t == config.TransportSlipstream && ctx.Given["mtu"] {
		unused = append(unused, "--mtu")
	}
	if t != config.TransportVayDNS {
		for _, name := range vaydnsFlags {
			if ctx.Given[name] {
				unused = append(unused, "--"+name)
			}
		}
	}
	if len(unused) == 0 {
		return nil
	}
	return fmt.Errorf("%s cannot be used with --transport %s", strings.Join(unused, ", "), t)
}

// confirmModeSwitch asks whether to switch from single to multi mode when
// adding a second tunnel. It returns whether the user agreed, and ok false
// if they cancelled the add.
func confirmModeSwitch(cfg *config.Config, newTunnel *config.TunnelConfig) (yes, ok bool, err error) {
	existingTunnel := cfg.Tunnels[0].Tag

	// Multi mode routes by domain, so no two tunnels can share one there.
	byDomain := map[string]string{strings.ToLower(newTunnel.Domain): newTunnel.Tag}
	for _, t := range cfg.Tunnels {
		if other, taken := byDomain[strings.ToLower(t.Domain)]; taken {
			title := "Add '%s' without starting it?"
			if cfg.Route.Active == "" { // then the new one becomes active
				title = "Add '%s' and start it?"
			}
			yes, ok, err := confirmOrCancel(tui.ConfirmConfig{
				Title: fmt.Sprintf(title, newTunnel.Tag),
				Description: fmt.Sprintf("'%s' and '%s' have the same domain. Only one of them can run at a time: running all tunnels at once, in multi mode, needs a different domain for each.",
					other, t.Tag),
			})
			return false, ok && yes, err
		}
		byDomain[strings.ToLower(t.Domain)] = t.Tag
	}

	confirm, ok, err := confirmOrCancel(tui.ConfirmConfig{
		Title: "Switch to multi mode?",
		Description: fmt.Sprintf(
			"You already have tunnel '%s'. Single mode only allows one active tunnel.\nMulti mode allows running multiple tunnels simultaneously with DNS-based routing.",
			existingTunnel,
		),
		Default: true,
	})
	if err != nil || !ok {
		return false, false, err
	}

	if !confirm {
		_ = ui.ShowMessage(tui.AppMessage{Type: "info", Message: "Staying in single mode. New tunnel will be added but only one can be active."})
		return false, true, nil
	}

	return true, true, nil
}

// switchToMultiForAdd switches to multi mode as one transaction and reloads
// cfg with the result (units were regenerated).
func switchToMultiForAdd(ctx *actions.Context, cfg *config.Config) error {
	r, err := router.New(cfg)
	if err != nil {
		return fmt.Errorf("failed to create router: %w", err)
	}
	err = changeServices(ctx,
		func() error { return r.SwitchMode("multi") },
		func() []string { return servicesToRun(cfg) },
	)
	if err != nil {
		return err
	}
	newCfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("failed to reload config after mode switch: %w", err)
	}
	*cfg = *newCfg
	return nil
}

// createTunnel adds a tunnel and starts it. own is the backend that comes with
// it, if it is a reverse tunnel.
func createTunnel(ctx *actions.Context, tunnelCfg *config.TunnelConfig, cfg *config.Config, own ...config.BackendConfig) error {
	title, name := tunnelNames(len(own) > 0)
	if tunnelCfg.Port == 0 {
		tunnelCfg.Port = cfg.AllocateNextPort()
	}
	tunnelCfg.Domain = config.NormalizeDomain(tunnelCfg.Domain)
	if tunnelCfg.VayDNS != nil {
		tunnelCfg.VayDNS.Fallback = strings.TrimSpace(tunnelCfg.VayDNS.Fallback)
	}

	// Validate the resulting configuration before changing anything on the system.
	if err := validateWithTunnel(cfg, tunnelCfg, own...); err != nil {
		return err
	}
	if err := cfg.CheckTunnelUsable(tunnelCfg); err != nil {
		return fmt.Errorf("invalid tunnel: %w", err)
	}

	// Check if we need to switch to multi mode
	// This happens when adding a second tunnel while in single mode
	switchToMulti := false
	if cfg.IsSingleMode() && len(cfg.Tunnels) > 0 {
		if ctx.IsInteractive {
			yes, ok, err := confirmModeSwitch(cfg, tunnelCfg)
			if err != nil || !ok {
				return err
			}
			switchToMulti = yes
			if yes {
				multi := *cfg
				multi.Route.Mode = "multi"
				if err := multi.CheckTunnelUsable(tunnelCfg); err != nil {
					return fmt.Errorf("invalid tunnel: %w", err)
				}
			}
		} else if cfg.Route.Active != "" {
			// Non-interactive mode: just inform the user
			existingTunnel := cfg.Route.Active
			ctx.Output.Info("Adding tunnel to single mode. Existing active tunnel: " + existingTunnel)
			ctx.Output.Info(fmt.Sprintf("New tunnel will be added but not activated. Use 'dnstm router switch -t %s' to activate it.", tunnelCfg.Tag))
			ctx.Output.Println()
		}
	}

	// Start progress view in interactive mode
	if ctx.IsInteractive {
		ctx.Output.BeginProgress(fmt.Sprintf("Add %s: %s", title, tunnelCfg.Tag))
	} else {
		ctx.Output.Println()
	}

	if switchToMulti {
		ctx.Output.Info("Switching to multi-tunnel mode...")
		if err := switchToMultiForAdd(ctx, cfg); err != nil {
			return failProgress(ctx, fmt.Errorf("failed to switch mode: %w", err))
		}
		ctx.Output.Status("Switched to multi-tunnel mode")
	}

	totalSteps := 6
	currentStep := 0

	// Step 1: Install required binaries
	currentStep++
	ctx.Output.Step(currentStep, totalSteps, "Installing transport binaries...")
	downloaded, err := transport.EnsureTransportBinariesInstalled(tunnelCfg.Transport)
	if err != nil {
		return failProgress(ctx, fmt.Errorf("failed to install required binaries: %w", err))
	}
	if downloaded != "" {
		recordInstalledBinaries(ctx, map[binary.BinaryType]bool{downloaded: true})
	}
	ctx.Output.Status("Transport binaries ready")

	// Step 2: Create tunnel config directory
	currentStep++
	ctx.Output.Step(currentStep, totalSteps, "Creating tunnel configuration...")
	tunnelDir := tunnelCfg.Dir()
	if err := os.MkdirAll(tunnelDir, 0750); err != nil {
		return failProgress(ctx, fmt.Errorf("failed to create tunnel directory: %w", err))
	}
	ctx.Output.Status("Tunnel directory created")

	// Step 3: Generate certificates/keys into tunnel directory
	currentStep++
	ctx.Output.Step(currentStep, totalSteps, "Generating cryptographic material...")
	var fingerprint string
	var publicKey string
	if tunnelCfg.Transport == config.TransportSlipstream {
		certInfo, err := certs.GetOrCreateInDir(tunnelDir, tunnelCfg.Domain)
		if err != nil {
			return failProgress(ctx, fmt.Errorf("failed to generate certificate: %w", err))
		}
		fingerprint = certInfo.Fingerprint
		tunnelCfg.Slipstream = &config.SlipstreamConfig{
			Cert: certInfo.CertPath,
			Key:  certInfo.KeyPath,
		}
		ctx.Output.Status("TLS certificate ready")
	} else if tunnelCfg.Transport == config.TransportDNSTT {
		keyInfo, err := keys.GetOrCreateInDir(tunnelDir)
		if err != nil {
			return failProgress(ctx, fmt.Errorf("failed to generate keys: %w", err))
		}
		publicKey = keyInfo.PublicKey
		tunnelCfg.DNSTT.PrivateKey = keyInfo.PrivateKeyPath
		ctx.Output.Status("Curve25519 keys ready")
	} else if tunnelCfg.Transport == config.TransportVayDNS {
		keyInfo, err := keys.GetOrCreateInDir(tunnelDir)
		if err != nil {
			return failProgress(ctx, fmt.Errorf("failed to generate keys: %w", err))
		}
		publicKey = keyInfo.PublicKey
		tunnelCfg.VayDNS.PrivateKey = keyInfo.PrivateKeyPath
		ctx.Output.Status("Curve25519 keys ready")
	}

	// Step 4: Create systemd service
	currentStep++
	ctx.Output.Step(currentStep, totalSteps, "Creating systemd service...")
	tunnel := router.NewTunnel(tunnelCfg)

	// Determine service mode based on current router mode
	serviceMode := router.ServiceModeMulti
	if cfg.IsSingleMode() {
		// Will this be the active tunnel?
		willBeActive := cfg.Route.Active == "" || cfg.Route.Active == tunnelCfg.Tag
		if willBeActive {
			serviceMode = router.ServiceModeSingle
		}
	}

	// Get backend for service creation
	backend := cfg.GetBackendByTag(tunnelCfg.Backend)
	if len(own) > 0 {
		backend = &own[0]
	}
	if backend == nil {
		return failProgress(ctx, actions.BackendNotFoundError(tunnelCfg.Backend))
	}

	// Until the config is saved, nothing knows the new unit.
	defer holdChange()()
	if err := createTunnelService(cfg, tunnelCfg, backend, serviceMode); err != nil {
		return failProgress(ctx, fmt.Errorf("failed to create service: %w", err))
	}
	ctx.Output.Status("Service created")

	// Step 5: Set permissions
	currentStep++
	ctx.Output.Step(currentStep, totalSteps, "Setting permissions...")
	if err := tunnel.SetPermissions(); err != nil {
		ctx.Output.Warning("Permission warning: " + err.Error())
	} else {
		ctx.Output.Status("Permissions set")
	}

	// Step 6: Save config
	currentStep++
	ctx.Output.Step(currentStep, totalSteps, "Saving configuration...")
	appendTunnel(cfg, *tunnelCfg, own...)

	if err := cfg.Save(); err != nil {
		return failProgress(ctx, fmt.Errorf("failed to save config: %w", err))
	}
	ctx.Output.Status("Configuration saved")

	// In single mode only the active tunnel runs; the others wait for 'router switch'.
	if cfg.IsSingleMode() && cfg.Route.Active != tunnelCfg.Tag {
		ctx.Output.Success(fmt.Sprintf("%s '%s' created (not active)", name, tunnelCfg.Tag))
	} else {
		// Start the tunnel (and the DNS router in multi mode)
		err := startTunnel(cfg, tunnel)
		if err == nil {
			err = startRestAndCheck(ctx, cfg, tunnel, true)
		}
		if err != nil {
			share := "dnstm tunnel share"
			if len(own) > 0 {
				share = "dnstm reverse share"
			}
			return failProgress(ctx, fmt.Errorf("tunnel '%[1]s' was created, but not everything is running: %[2]w\nFix the cause, then run '%[3]s'; '%[4]s -t %[1]s' shows its client settings", tunnelCfg.Tag, err, startAgain(ctx, tunnelCfg.Tag), share))
		}
		ctx.Output.Status("Tunnel started")
		ctx.Output.Success(fmt.Sprintf("%s '%s' created and started!", name, tunnelCfg.Tag))
		noteStoppedTunnels(ctx, cfg)
	}
	ctx.Output.Println()

	if len(own) > 0 {
		return showNewReverse(ctx, cfg, tunnelCfg, backend)
	}

	// Show connection info
	ctx.Output.Status(fmt.Sprintf("Transport: %s", config.GetTransportTypeDisplayName(tunnelCfg.Transport)))
	ctx.Output.Status(fmt.Sprintf("Backend: %s", tunnelCfg.Backend))
	ctx.Output.Status(fmt.Sprintf("Domain: %s", tunnelCfg.Domain))
	ctx.Output.Status("Port: " + tunnelPortRow(cfg, tunnelCfg))

	if fingerprint != "" {
		ctx.Output.Println()
		ctx.Output.Info("Certificate Fingerprint:")
		ctx.Output.Println(certs.FormatFingerprint(fingerprint))
	}
	if publicKey != "" {
		ctx.Output.Println()
		ctx.Output.Info("Public Key:")
		ctx.Output.Println(publicKey)
	}

	if tunnelCfg.Transport == config.TransportVayDNS && tunnelCfg.VayDNS != nil {
		v := tunnelCfg.VayDNS
		ctx.Output.Println()
		ctx.Output.Status(fmt.Sprintf("Idle Timeout: %s", v.ResolvedVayDNSIdleTimeout()))
		ctx.Output.Status(fmt.Sprintf("Keepalive: %s", v.ResolvedVayDNSKeepAlive()))
		if v.DnsttCompat {
			ctx.Output.Status("Mode: dnstt-compat (8-byte client IDs)")
		} else {
			ctx.Output.Status("Client ID Size: " + v.ClientIDSizeText())
		}
		rt := v.RecordType
		if rt == "" {
			rt = "txt"
		}
		ctx.Output.Status(fmt.Sprintf("Record Type: %s", rt))
	}

	if ctx.IsInteractive {
		ctx.Output.EndProgress()
	} else {
		ctx.Output.Println()
	}

	return nil
}

// buildBackendOptions builds menu options for backend selection.
func buildBackendOptions(cfg *config.Config, transportType config.TransportType) []tui.MenuOption {
	var options []tui.MenuOption

	for _, b := range cfg.Backends {
		if config.CheckTransportBackend(transportType, b.Type) != nil || b.Type == config.BackendReverse {
			continue
		}

		typeName := config.GetBackendTypeDisplayName(b.Type)
		label := fmt.Sprintf("%s (%s)", b.Tag, typeName)

		options = append(options, tui.MenuOption{
			Label: label,
			Value: b.Tag,
		})
	}

	return options
}

// createTunnelService creates the systemd service for a tunnel.
// This is a placeholder that will be fully implemented when transport builder is updated.
func createTunnelService(cfg *config.Config, tunnelCfg *config.TunnelConfig, backend *config.BackendConfig, mode router.ServiceMode) error {
	bindOpts, err := router.NewServiceGenerator().GetBindOptions(cfg, tunnelCfg, mode)
	if err != nil {
		return err
	}
	return writeTunnelUnit(tunnelCfg, backend, bindOpts)
}

// writeTunnelUnit builds a tunnel's service with the given bind options and
// writes its systemd unit, replacing any existing unit of the same name. For a
// reverse tunnel, it also writes the one of its other service.
func writeTunnelUnit(tunnelCfg *config.TunnelConfig, backend *config.BackendConfig, bindOpts *transport.BuildOptions) error {
	result, err := transport.NewBuilder().BuildTunnelService(tunnelCfg, backend, bindOpts)
	if err != nil {
		return fmt.Errorf("failed to build service: %w", err)
	}
	name := router.GetServiceName(tunnelCfg.Tag)
	if backend.Type == config.BackendReverse {
		if err := reversesvc.CreateService(tunnelCfg.Tag, name); err != nil {
			return err
		}
	}
	return result.CreateService(name)
}

// appendTunnel adds a new tunnel to cfg as it is saved: enabled, and set as
// the active (single mode) or default (multi mode) tunnel if none is set. own
// is the backend that comes with it, if any.
func appendTunnel(cfg *config.Config, t config.TunnelConfig, own ...config.BackendConfig) {
	enabled := true
	t.Enabled = &enabled
	cfg.Tunnels = append(cfg.Tunnels, t)
	cfg.Backends = append(cfg.Backends, own...)
	if cfg.IsSingleMode() {
		if cfg.Route.Active == "" {
			cfg.Route.Active = t.Tag
		}
	} else if cfg.Route.Default == "" {
		cfg.Route.Default = t.Tag
	}
}

// validateWithTunnel validates cfg as it would be after adding t and its own
// backend, if any, without modifying cfg.
func validateWithTunnel(cfg *config.Config, t *config.TunnelConfig, own ...config.BackendConfig) error {
	if err := cfg.Validate(); err != nil {
		return invalidConfigError(err)
	}
	candidate := *cfg
	candidate.Tunnels, candidate.Backends = slices.Clone(cfg.Tunnels), slices.Clone(cfg.Backends)
	appendTunnel(&candidate, *t, own...)
	if err := candidate.Validate(); err != nil {
		return fmt.Errorf("invalid tunnel: %w", err)
	}
	return nil
}

// promptUntilValid is ui.Ask with the preset answer def. Spaces around the
// answer do not count.
func promptUntilValid(title, description, def string, check func(string) error) (value string, ok bool, err error) {
	value, ok, err = ui.Ask(tui.InputConfig{Title: title, Description: description, Value: def},
		func(v string) error { return check(strings.TrimSpace(v)) })
	return strings.TrimSpace(value), ok, err
}

// usableDomain refuses a domain that is too long for a transport with these
// settings.
func usableDomain(transport config.TransportType, domain string, v config.VayDNSConfig) error {
	t := config.TunnelConfig{Transport: transport, Domain: domain, VayDNS: &v}
	return t.CheckUsable()
}

// vaydnsAdvanced holds the VayDNS settings the menu asks for only on
// request. Empty or zero means vaydns-server's default.
type vaydnsAdvanced struct {
	clientIDSize  int
	fallback      string
	kcpWindowSize int
	queueOverflow string
	logLevel      string
}

// promptVayDNSAdvanced asks whether to set VayDNS's advanced options, the
// ones most servers leave at their defaults, and if so asks for each. ok is
// false if the user cancelled.
func promptVayDNSAdvanced(domain string, dnsttCompat bool, queueSize int) (adv vaydnsAdvanced, ok bool, err error) {
	options := "Client ID size, fallback address"
	if dnsttCompat { // the size is always 8 then
		options = "Fallback address"
	}
	yes, ok, err := confirmOrCancel(tui.ConfirmConfig{
		Title:       "Advanced options?",
		Description: options + ", KCP window size, queue overflow mode and log level. The defaults suit most servers.",
	})
	if err != nil || !ok || !yes {
		return adv, ok, err
	}

	if !dnsttCompat {
		size, ok, err := promptUntilValid("Client ID Size",
			"Size in bytes (1-8) that every client must use. Empty or 2: clients can use 2 or 4", "",
			func(v string) error {
				if v == "" {
					return nil
				}
				if err := intBetween("Client ID size", 1, 8)(v); err != nil {
					return err
				}
				n, _ := strconv.Atoi(v)
				if usableDomain(config.TransportVayDNS, domain, config.VayDNSConfig{ClientIDSize: n}) != nil {
					return errors.New("too large for a domain this long: enter a smaller size or none")
				}
				return nil
			})
		if err != nil || !ok {
			return adv, false, err
		}
		if size != "" {
			adv.clientIDSize, _ = strconv.Atoi(size)
		}
	}

	adv.fallback, ok, err = promptUntilValid("Fallback Address",
		"UDP endpoint (host:port) that gets the packets that are not DNS queries; leave empty for none", "",
		func(v string) error {
			if v = strings.TrimSpace(v); v == "" {
				return nil
			}
			return config.ValidateHostPort(v)
		})
	if err != nil || !ok {
		return adv, false, err
	}
	adv.fallback = strings.TrimSpace(adv.fallback)

	window, ok, err := promptUntilValid("KCP Window Size",
		fmt.Sprintf("Send and receive window in packets (1-%d); leave empty for half the queue size", queueSize), "",
		func(v string) error {
			if v == "" {
				return nil
			}
			return intBetween("KCP window size", 1, queueSize)(v)
		})
	if err != nil || !ok {
		return adv, false, err
	}
	if window != "" {
		adv.kcpWindowSize, _ = strconv.Atoi(window)
	}

	// The first option of each is vaydns-server's default, saved as empty.
	overflow, err := ui.RunMenu(tui.MenuConfig{
		Title: "Queue Overflow",
		Options: []tui.MenuOption{
			{Label: "Drop packets when the queue is full (default)", Value: "default"},
			{Label: "Block senders until there is room", Value: "block"},
		},
	})
	if err != nil || overflow == "" {
		return adv, false, err
	}
	if overflow != "default" {
		adv.queueOverflow = overflow
	}

	level, err := ui.RunMenu(tui.MenuConfig{
		Title: "Log Level",
		Options: []tui.MenuOption{
			{Label: "Info (default)", Value: "default"},
			{Label: "Debug", Value: "debug"},
			{Label: "Warning", Value: "warning"},
			{Label: "Error", Value: "error"},
		},
	})
	if err != nil || level == "" {
		return adv, false, err
	}
	if level != "default" {
		adv.logLevel = level
	}
	return adv, true, nil
}

// intBetween accepts a whole number from lo to hi.
func intBetween(what string, lo, hi int) func(string) error {
	return func(v string) error {
		if n, err := strconv.Atoi(v); err != nil || n < lo || n > hi {
			return fmt.Errorf("%s must be a number between %d and %d", what, lo, hi)
		}
		return nil
	}
}

// startAgain names the command that starts a new tunnel and the DNS router
// after a failure. In the menu that is the router's: the page of a tunnel that
// runs has no Start.
func startAgain(ctx *actions.Context, tag string) string {
	if ctx.IsInteractive {
		return "dnstm router start"
	}
	return "dnstm tunnel start -t " + tag
}

// confirmOrCancel asks a yes/no question, like tui.RunConfirm, but tells
// cancelling (esc, q or Ctrl+C) apart from answering No: ok is false when
// cancelled.
func confirmOrCancel(cfg tui.ConfirmConfig) (yes, ok bool, err error) {
	if cfg.Affirmative == "" {
		cfg.Affirmative = "Yes"
	}
	if cfg.Negative == "" {
		cfg.Negative = "No"
	}
	selected := 0
	if !cfg.Default {
		selected = 1
	}
	v, err := ui.RunMenu(tui.MenuConfig{
		Title:       cfg.Title,
		Description: cfg.Description,
		Options: []tui.MenuOption{
			{Label: cfg.Affirmative, Value: "yes"},
			{Label: cfg.Negative, Value: "no"},
		},
		Selected: selected,
	})
	if err != nil || v == "" {
		return false, false, err
	}
	return v == "yes", true, nil
}
