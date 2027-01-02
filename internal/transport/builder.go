package transport

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/fsutil"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/system"
)

// The binary manager resolves binary paths for the current environment (test
// or production).
var (
	binManager *binary.Manager
)

func getBinManager() *binary.Manager {
	if binManager == nil {
		binManager = binary.NewDefaultManager()
	}
	return binManager
}

// SSHTunUserBinaryPath returns the path to sshtun-user.
func SSHTunUserBinaryPath() (string, error) {
	return getBinManager().GetPath(binary.BinarySSHTunUser)
}

// binaryPath resolves the path of a server binary.
type binaryPath func(binary.BinaryType) (string, error)

// GeneratedConfigFile is the file the builder writes in a tunnel directory for
// transports configured by file (ssserver for Slipstream+Shadowsocks).
const GeneratedConfigFile = "config.json"

// BuildOptions configures how the transport should bind.
type BuildOptions struct {
	BindHost string // "127.0.0.1" for multi mode, or external IP for single mode
	BindPort int    // 53 for single mode, cfg.Port for multi mode
	// Proxy is the built-in SOCKS backend, for a Shadowsocks backend with
	// BlockPrivate.
	Proxy *config.BackendConfig
}

// Builder builds command lines for transport instances.
type Builder struct{}

// NewBuilder creates a new transport builder.
func NewBuilder() *Builder {
	return &Builder{}
}

// TunnelBuildResult contains the result of building a tunnel service.
type TunnelBuildResult struct {
	Command      []string
	ConfigDir    string
	ReadPaths    []string
	BindToPort53 bool
	env          []string
	proxyAddr    string // the built-in SOCKS proxy, if it connects out through it
	reverseUnit  string // the service of its reverse backend, if it has one,
	streamsAddr  string // and where that takes the streams
	// configFile, if set, is written to GeneratedConfigFile in ConfigDir.
	configFile []byte
}

// CreateService creates a systemd service for the tunnel.
func (r *TunnelBuildResult) CreateService(serviceName string) error {
	return service.CreateGenericService(r.unit(serviceName))
}

func (r *TunnelBuildResult) unit(serviceName string) *service.ServiceConfig {
	cfg := &service.ServiceConfig{
		Name:             serviceName,
		Description:      fmt.Sprintf("dnstm tunnel: %s", serviceName),
		User:             system.DnstmUser,
		Group:            system.DnstmUser,
		Command:          r.Command,
		Environment:      r.env,
		ReadOnlyPaths:    r.ReadPaths,
		HiddenDir:        config.ConfigDir,
		VisiblePaths:     []string{r.ConfigDir},
		BindToPrivileged: r.BindToPort53,
	}
	if r.proxyAddr != "" {
		// Another program on the proxy's port may let clients reach what
		// the proxy refuses, so the tunnel runs only once the proxy does.
		cfg.PartOf = []string{proxy.ServiceName}
		cfg.StartCheck = []string{binary.DnstmPath, "socks", "check", r.proxyAddr}
	}
	if r.reverseUnit != "" {
		// Another program on that port would get the secret, which is the
		// first thing in each stream. After a crash of the service, the port
		// is free for the seconds until systemd restarts both.
		cfg.PartOf = []string{r.reverseUnit}
		cfg.StartCheck = []string{binary.DnstmPath, "socks", "check", r.streamsAddr}
	}
	return cfg
}

// BuildTunnelService builds a tunnel's service: it works out the unit, then
// creates the tunnel directory and writes the config file the unit needs.
func (b *Builder) BuildTunnelService(tunnel *config.TunnelConfig, backend *config.BackendConfig, opts *BuildOptions) (*TunnelBuildResult, error) {
	result, err := planTunnel(tunnel, backend, opts, getBinManager().GetPath)
	if err != nil {
		return nil, err
	}
	if err := result.apply(); err != nil {
		return nil, err
	}
	return result, nil
}

// planTunnel works out a tunnel's command line, the paths it reads and the
// config file it needs, without touching the system.
func planTunnel(tunnel *config.TunnelConfig, backend *config.BackendConfig, opts *BuildOptions, bin binaryPath) (*TunnelBuildResult, error) {
	if opts == nil {
		opts = &BuildOptions{
			BindHost: "127.0.0.1",
			BindPort: tunnel.Port,
		}
	}

	result := &TunnelBuildResult{
		BindToPort53: opts.BindPort == 53,
		ConfigDir:    tunnel.Dir(),
	}
	if backend.Type == config.BackendReverse {
		result.reverseUnit, result.streamsAddr = reversesvc.ServiceName(tunnel.Tag), backend.Address
	}

	// Get target address from backend
	targetAddr := backend.Address
	if targetAddr == "" {
		// Default addresses based on backend type
		switch backend.Type {
		case config.BackendSOCKS:
			targetAddr = "127.0.0.1:1080"
		case config.BackendSSH:
			targetAddr = "127.0.0.1:22"
		}
	}

	switch tunnel.Transport {
	case config.TransportSlipstream:
		return planSlipstream(tunnel, backend, targetAddr, opts, bin, result)
	case config.TransportDNSTT:
		return planDNSTT(tunnel, backend, targetAddr, opts, bin, result)
	case config.TransportVayDNS:
		return planVayDNS(tunnel, backend, targetAddr, opts, bin, result)
	default:
		return nil, fmt.Errorf("unknown transport type: %s", tunnel.Transport)
	}
}

// apply creates the tunnel directory and hands it, with the keys and
// certificate already in it, to the dnstm user, then writes the config file.
// Key and certificate generation leave ownership to this step (and to config
// load, which may fail before it).
func (r *TunnelBuildResult) apply() error {
	if err := os.MkdirAll(r.ConfigDir, 0755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}
	if err := system.ChownDirToDnstm(r.ConfigDir); err != nil {
		return fmt.Errorf("failed to set config directory ownership: %w", err)
	}
	if r.configFile == nil {
		return nil
	}
	configPath := filepath.Join(r.ConfigDir, GeneratedConfigFile)
	uid, gid, err := system.DnstmIDs()
	if err != nil {
		return err
	}
	// Owner-only: it holds the Shadowsocks password.
	if err := fsutil.WriteFileAtomicOwned(configPath, r.configFile, 0600, uid, gid); err != nil {
		return fmt.Errorf("failed to write config: %w", err)
	}
	return nil
}

// planSlipstream plans a Slipstream tunnel.
func planSlipstream(tunnel *config.TunnelConfig, backend *config.BackendConfig, targetAddr string, opts *BuildOptions, bin binaryPath, result *TunnelBuildResult) (*TunnelBuildResult, error) {
	// Read cert/key paths from tunnel config (already set before builder is called)
	if tunnel.Slipstream == nil || tunnel.Slipstream.Cert == "" || tunnel.Slipstream.Key == "" {
		return nil, fmt.Errorf("slipstream cert/key paths not set for tunnel %s", tunnel.Tag)
	}

	certPath := tunnel.Slipstream.Cert
	keyPath := tunnel.Slipstream.Key

	result.ReadPaths = append(result.ReadPaths, certPath, keyPath)

	// Slipstream + Shadowsocks uses ssserver with slipstream as plugin (SIP003)
	if backend.Type == config.BackendShadowsocks {
		return planSlipstreamShadowsocks(tunnel, backend, certPath, keyPath, opts, bin, result)
	}

	// Slipstream standalone mode (SOCKS, SSH, or custom target)
	args := []string{
		"--dns-listen-host", opts.BindHost,
		"--domain", tunnel.Domain,
		"--dns-listen-port", fmt.Sprintf("%d", opts.BindPort),
		"--target-address", targetAddr,
		"--cert", certPath,
		"--key", keyPath,
	}

	slipstream, err := bin(binary.BinarySlipstreamServer)
	if err != nil {
		return nil, err
	}
	result.Command = append([]string{slipstream}, args...)
	return result, nil
}

// planSlipstreamShadowsocks plans a Slipstream+Shadowsocks tunnel: ssserver
// with slipstream as its SIP003 plugin.
func planSlipstreamShadowsocks(tunnel *config.TunnelConfig, backend *config.BackendConfig, certPath, keyPath string, opts *BuildOptions, bin binaryPath, result *TunnelBuildResult) (*TunnelBuildResult, error) {
	if backend.Shadowsocks == nil {
		return nil, fmt.Errorf("shadowsocks backend missing configuration")
	}

	ssserver, err := bin(binary.BinarySSServer)
	if err != nil {
		return nil, err
	}
	plugin, err := bin(binary.BinarySlipstreamServer)
	if err != nil {
		return nil, err
	}

	method := backend.Shadowsocks.Method
	if method == "" {
		method = config.DefaultShadowsocksMethod
	}

	// Build plugin options
	pluginOpts := SIP003Options([][2]string{
		{"domain", tunnel.Domain},
		{"dns-listen-host", opts.BindHost},
		{"dns-listen-port", strconv.Itoa(opts.BindPort)},
		{"cert", certPath},
		{"key", keyPath},
	})

	// Shadowsocks config file
	ssConfig := map[string]interface{}{
		"server":      opts.BindHost,
		"server_port": opts.BindPort,
		"password":    backend.Shadowsocks.Password,
		"method":      method,
		"mode":        "tcp_only",
		"plugin":      plugin,
		"plugin_opts": pluginOpts,
		"plugin_mode": "tcp_only",
	}
	if backend.BlocksPrivate() {
		if ssConfig[outboundProxyKey], err = blockPrivate(opts.Proxy, ssserver); err != nil {
			return nil, err
		}
		result.proxyAddr = opts.Proxy.Address
	}
	data, err := json.MarshalIndent(ssConfig, "", "    ")
	if err != nil {
		return nil, fmt.Errorf("failed to marshal config: %w", err)
	}
	result.configFile = data

	configPath := filepath.Join(result.ConfigDir, GeneratedConfigFile)
	result.Command = []string{ssserver, "-c", configPath}
	result.env = []string{"RUST_LOG=" + shadowsocksLog}
	result.ReadPaths = append(result.ReadPaths, configPath)

	return result, nil
}

// shadowsocksLog is what ssserver logs. tcprelay names the site for every
// connection that fails; there is no finer filter, so its other messages, such
// as failed logins, go too. hickory_net, the DNS client, names one in a warning.
const shadowsocksLog = "info,shadowsocks_service::server::tcprelay=off,hickory_net=error"

// planDNSTT plans a DNSTT tunnel.
func planDNSTT(tunnel *config.TunnelConfig, backend *config.BackendConfig, targetAddr string, opts *BuildOptions, bin binaryPath, result *TunnelBuildResult) (*TunnelBuildResult, error) {
	// DNSTT doesn't support Shadowsocks
	if backend.Type == config.BackendShadowsocks {
		return nil, fmt.Errorf("DNSTT transport does not support Shadowsocks backend")
	}

	// Read key path from tunnel config (already set before builder is called)
	if tunnel.DNSTT == nil || tunnel.DNSTT.PrivateKey == "" {
		return nil, fmt.Errorf("dnstt private key path not set for tunnel %s", tunnel.Tag)
	}

	privKeyPath := tunnel.DNSTT.PrivateKey
	result.ReadPaths = append(result.ReadPaths, privKeyPath)

	mtu := strconv.Itoa(config.DefaultMTU)
	if tunnel.DNSTT.MTU > 0 {
		mtu = fmt.Sprintf("%d", tunnel.DNSTT.MTU)
	}

	// Build dnstt-server command
	args := []string{
		"-udp", fmt.Sprintf("%s:%d", opts.BindHost, opts.BindPort),
		"-privkey-file", privKeyPath,
		"-mtu", mtu,
		tunnel.Domain,
		targetAddr,
	}

	dnstt, err := bin(binary.BinaryDNSTTServer)
	if err != nil {
		return nil, err
	}
	result.Command = append([]string{dnstt}, args...)
	return result, nil
}

// planVayDNS plans a VayDNS tunnel.
func planVayDNS(tunnel *config.TunnelConfig, backend *config.BackendConfig, targetAddr string, opts *BuildOptions, bin binaryPath, result *TunnelBuildResult) (*TunnelBuildResult, error) {
	if backend.Type == config.BackendShadowsocks {
		return nil, fmt.Errorf("VayDNS transport does not support Shadowsocks backend")
	}

	if tunnel.VayDNS == nil || tunnel.VayDNS.PrivateKey == "" {
		return nil, fmt.Errorf("vaydns private key path not set for tunnel %s", tunnel.Tag)
	}

	privKeyPath := tunnel.VayDNS.PrivateKey
	result.ReadPaths = append(result.ReadPaths, privKeyPath)

	mtu := strconv.Itoa(config.DefaultMTU)
	if tunnel.VayDNS.MTU > 0 {
		mtu = fmt.Sprintf("%d", tunnel.VayDNS.MTU)
	}

	args := []string{
		"-udp", fmt.Sprintf("%s:%d", opts.BindHost, opts.BindPort),
		"-privkey-file", privKeyPath,
		"-mtu", mtu,
	}
	for _, d := range tunnel.AllDomains() {
		args = append(args, "-domain", d)
	}
	args = append(args,
		"-upstream", targetAddr,
		"-idle-timeout", tunnel.VayDNS.ResolvedVayDNSIdleTimeout(),
		"-keepalive", tunnel.VayDNS.ResolvedVayDNSKeepAlive(),
	)

	if tunnel.VayDNS.Fallback != "" {
		args = append(args, "-fallback", tunnel.VayDNS.Fallback)
	}
	if tunnel.VayDNS.DnsttCompat {
		args = append(args, "-dnstt-compat")
	}
	if n := tunnel.VayDNS.VayDNSClientIDSizeForFlag(); n > 0 {
		args = append(args, "-clientid-size", strconv.Itoa(n))
	}
	if tunnel.VayDNS.QueueSize > 0 && tunnel.VayDNS.QueueSize != config.DefaultVayDNSQueueSize {
		args = append(args, "-queue-size", strconv.Itoa(tunnel.VayDNS.QueueSize))
	}
	if tunnel.VayDNS.KCPWindowSize > 0 {
		args = append(args, "-kcp-window-size", strconv.Itoa(tunnel.VayDNS.KCPWindowSize))
	}
	if tunnel.VayDNS.QueueOverflow != "" && tunnel.VayDNS.QueueOverflow != "drop" {
		args = append(args, "-queue-overflow", tunnel.VayDNS.QueueOverflow)
	}
	if tunnel.VayDNS.LogLevel != "" && tunnel.VayDNS.LogLevel != "info" {
		args = append(args, "-log-level", tunnel.VayDNS.LogLevel)
	}

	vaydns, err := bin(binary.BinaryVayDNSServer)
	if err != nil {
		return nil, err
	}
	// An older one, left by an update of dnstm alone, takes only the last one.
	if len(tunnel.Domains) > 0 && !binary.IsAtLeast(vaydns, "v0.4.0") {
		return nil, fmt.Errorf("tunnel '%s' has several domains, which need vaydns-server v0.4.0 or later: run 'dnstm update'", tunnel.Tag)
	}
	switch rt := tunnel.VayDNS.RecordType; rt {
	case "", "txt":
	case "a":
		// The flag is deprecated and goes away with VayDNS 0.5, but without
		// it, clients take a second longer to connect, and those behind a
		// strict Unbound need another option. ns is slower without it too, but
		// works behind BIND only then.
		args = append(args, "-record-type", rt)
	default:
		// Since v0.4.0, the server answers every type without the flag. An
		// older one, left by an update of dnstm alone, answers only txt.
		if !binary.IsAtLeast(vaydns, "v0.4.0") {
			args = append(args, "-record-type", rt)
		}
	}
	result.Command = append([]string{vaydns}, args...)
	return result, nil
}

// PlanTunnelService works out a tunnel's service without touching the
// system: it fails, as BuildTunnelService would, on a missing binary or key
// path, or a backend the transport does not support.
func (b *Builder) PlanTunnelService(tunnel *config.TunnelConfig, backend *config.BackendConfig, opts *BuildOptions) (*TunnelBuildResult, error) {
	return planTunnel(tunnel, backend, opts, getBinManager().GetPath)
}

// ReplaceService puts a planned service in place of serviceName: it creates
// the tunnel's directory (and a Shadowsocks tunnel's config file), stops the
// service if it is running or about to (a crash loop, which would restart it
// on the old unit), removes the old unit and writes the new one.
func (r *TunnelBuildResult) ReplaceService(serviceName string) error {
	if err := r.applyStopped(serviceName); err != nil {
		return err
	}
	if service.IsServiceInstalled(serviceName) {
		if err := service.RemoveService(serviceName); err != nil {
			return fmt.Errorf("failed to remove old service: %w", err)
		}
	}
	if err := r.CreateService(serviceName); err != nil {
		return fmt.Errorf("failed to create service: %w", err)
	}
	return nil
}

// UpdateService is ReplaceService without removing the old unit first. If the
// new one cannot be written, the old one stays, and stays enabled and running.
func (r *TunnelBuildResult) UpdateService(serviceName string) error {
	if err := r.WriteService(serviceName); err != nil {
		return err
	}
	return stopIfRunning(serviceName)
}

// WriteService is UpdateService for a service that may go on running as it is.
func (r *TunnelBuildResult) WriteService(serviceName string) error {
	if err := r.apply(); err != nil {
		return fmt.Errorf("failed to build service: %w", err)
	}
	if err := r.CreateService(serviceName); err != nil {
		return fmt.Errorf("failed to create service: %w", err)
	}
	return nil
}

func (r *TunnelBuildResult) applyStopped(serviceName string) error {
	if err := r.apply(); err != nil {
		return fmt.Errorf("failed to build service: %w", err)
	}
	return stopIfRunning(serviceName)
}

func stopIfRunning(serviceName string) error {
	if service.IsServiceRunning(serviceName) {
		if err := service.StopService(serviceName); err != nil {
			return fmt.Errorf("failed to stop service: %w", err)
		}
	}
	return nil
}

// SIP003Options encodes key=value pairs as SIP003 plugin options, escaping
// backslashes, "=" and ";" in keys and values with a backslash.
func SIP003Options(pairs [][2]string) string {
	esc := strings.NewReplacer(`\`, `\\`, "=", `\=`, ";", `\;`)
	parts := make([]string, len(pairs))
	for i, kv := range pairs {
		parts[i] = esc.Replace(kv[0]) + "=" + esc.Replace(kv[1])
	}
	return strings.Join(parts, ";")
}
