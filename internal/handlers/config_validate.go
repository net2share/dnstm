package handlers

import (
	"fmt"
	"os"
	"strings"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/router"
)

func init() {
	actions.SetConfigHandler(actions.ActionConfigValidate, HandleConfigValidate)
}

// HandleConfigValidate validates a configuration file.
func HandleConfigValidate(ctx *actions.Context) error {
	filePath := ctx.GetArg(0)
	if filePath == "" {
		return actions.NewActionError("file path required", "Usage: dnstm config validate <file>")
	}

	// Check if file exists
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		return actions.NewActionError(
			fmt.Sprintf("file not found: %s", filePath),
			"Please provide a valid config.json file path",
		)
	}

	ctx.Output.Println()
	ctx.Output.Info(fmt.Sprintf("Validating %s...", filePath))
	ctx.Output.Println()

	// Load the configuration from the file
	cfg, err := readConfigFile(ctx, filePath)
	if err != nil {
		return fmt.Errorf("parse error: %w", err)
	}

	ctx.Output.Status("JSON syntax: OK")

	// Run the same preparation and config-level checks as config load.
	// (Load additionally checks the system: user-provided key files and
	// listen addresses.)
	prevCfg, err := config.Load()
	if err != nil {
		prevCfg = nil
	}
	if err := prepareLoadedConfig(cfg, prevCfg); err != nil {
		return err
	}

	ctx.Output.Status("Configuration: Valid")
	warnLongDomains(ctx, cfg)
	warnDeprecated(ctx, cfg)
	warnQueueSettings(ctx, cfg)
	warnSharedDomains(ctx, cfg)
	warnDoubledDomains(ctx, cfg)

	ctx.Output.Println()
	ctx.Output.Success("Configuration file is valid!")
	ctx.Output.Println()

	// Show summary
	ctx.Output.Info("Summary:")
	ctx.Output.Printf("  Mode:     %s\n", GetModeDisplayName(cfg.Route.Mode))
	ctx.Output.Printf("  Backends: %d\n", len(cfg.Backends))
	ctx.Output.Printf("  Tunnels:  %d\n", len(cfg.Tunnels))
	if len(cfg.Exits) > 0 {
		ctx.Output.Printf("  Exits:    %d\n", len(cfg.Exits))
	}

	// Show backends
	if len(cfg.Backends) > 0 {
		ctx.Output.Println()
		ctx.Output.Info("Backends:")
		for _, b := range cfg.Backends {
			typeName := config.GetBackendTypeDisplayName(b.Type)
			ctx.Output.Printf("  - %s (%s)\n", b.Tag, typeName)
		}
	}

	// Show tunnels
	if len(cfg.Tunnels) > 0 {
		ctx.Output.Println()
		ctx.Output.Info("Tunnels:")
		for _, t := range cfg.Tunnels {
			transportName := config.GetTransportTypeDisplayName(t.Transport)
			status := "stopped"
			if router.NewTunnel(&t).IsActive() {
				status = "running"
			}
			ctx.Output.Printf("  - %s (%s → %s, %s)\n", t.Tag, transportName, t.Backend, status)
		}
	}

	// Show exits
	if len(cfg.Exits) > 0 {
		ctx.Output.Println()
		ctx.Output.Info("Exits (reverse tunnels for which this server is the way out):")
		for _, e := range cfg.Exits {
			ctx.Output.Printf("  - %s (%s)\n", e.Tag, strings.Join(e.AllDomains(), ", "))
		}
	}

	ctx.Output.Println()

	return nil
}

// warnLongDomains names the tunnels that the usual client of their transport
// cannot use.
func warnLongDomains(ctx *actions.Context, cfg *config.Config) {
	for _, t := range cfg.Tunnels {
		if err := t.CheckClientDomain(); err != nil {
			ctx.Output.Warning(fmt.Sprintf("Tunnel '%s': %v", t.Tag, err))
		}
	}
}

// warnDeprecated names the settings in a config file that go away.
func warnDeprecated(ctx *actions.Context, cfg *config.Config) {
	for _, t := range cfg.Tunnels {
		for _, d := range t.VayDNS.Deprecated() {
			ctx.Output.Warning(fmt.Sprintf("Tunnel '%s': %s", t.Tag, d))
		}
	}
}

// warnQueueSettings names the tunnels with settings of the queue to remove.
func warnQueueSettings(ctx *actions.Context, cfg *config.Config) {
	for _, t := range cfg.Tunnels {
		if w := t.VayDNS.QueueAdvice(); w != "" && t.Transport == config.TransportVayDNS { // others can have the settings left
			ctx.Output.Warning(fmt.Sprintf("Tunnel '%s': %s", t.Tag, w))
		}
	}
}

// warnSharedDomains names the tunnels that share a registered domain.
func warnSharedDomains(ctx *actions.Context, cfg *config.Config) {
	for _, s := range cfg.SharedDomains() {
		ctx.Output.Warning(actions.SharedDomainNote(s))
	}
}

// warnDoubledDomains names the tunnels that themselves have several domains
// below one registered domain.
func warnDoubledDomains(ctx *actions.Context, cfg *config.Config) {
	for _, t := range cfg.Tunnels {
		for _, d := range t.DoubledDomains() {
			ctx.Output.Warning(actions.DoubledDomainNote(t.Tag, d))
		}
	}
}

// readConfigFile reads and parses a config file given to config load or
// validate, warning about keys dnstm has no setting for: parsing drops them,
// so a misspelt key would otherwise go unnoticed. The file is read once, so
// it may be a pipe.
func readConfigFile(ctx *actions.Context, path string) (*config.Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read config: %w", err)
	}
	cfg, err := config.Parse(data)
	if err != nil {
		return nil, err
	}
	if keys, err := config.UnknownKeys(data); err == nil && len(keys) > 0 {
		ctx.Output.Warning("Unknown keys, ignored: " + strings.Join(keys, ", "))
	}
	return cfg, nil
}
