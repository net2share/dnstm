package clientcfg

import (
	"encoding/pem"
	"fmt"
	"strings"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/fsutil"
	"github.com/net2share/dnstm/internal/keys"
)

// GenerateOptions carries runtime inputs not stored in server config.
type GenerateOptions struct {
	// SSH backend fields
	User       string
	Password   string
	PrivateKey string // path to SSH private key

	// Slipstream options
	NoCert bool // skip embedding certificate
}

// Generate builds a ClientConfig from server-side tunnel and backend config.
func Generate(tunnel *config.TunnelConfig, backend *config.BackendConfig, opts GenerateOptions) (*ClientConfig, error) {
	cfg := &ClientConfig{Tag: tunnel.Tag}

	// Build transport config
	cfg.Transport.Type = string(tunnel.Transport)
	cfg.Transport.Domain, cfg.Transport.Domains = tunnel.Domain, tunnel.Domains

	switch tunnel.Transport {
	case config.TransportSlipstream:
		if !opts.NoCert {
			cert, err := readPEMBlock(tunnel.CertPath(), func(t string) bool { return t == "CERTIFICATE" })
			if err != nil {
				return nil, fmt.Errorf("failed to read certificate: %w", err)
			}
			cfg.Transport.Cert = cert
		}

	case config.TransportDNSTT, config.TransportVayDNS:
		pubKey, err := keys.PublicKeyForFile(tunnel.PrivateKeyPath())
		if err != nil {
			return nil, fmt.Errorf("failed to read public key: %w", err)
		}
		cfg.Transport.PubKey = pubKey

		if tunnel.Transport == config.TransportVayDNS && tunnel.VayDNS != nil {
			cfg.Transport.DnsttCompat = tunnel.VayDNS.DnsttCompat
			cfg.Transport.ClientIDSize = tunnel.VayDNS.VayDNSClientIDSizeForFlag()
			cfg.Transport.IdleTimeout = tunnel.VayDNS.ResolvedVayDNSIdleTimeout()
			cfg.Transport.KeepAlive = tunnel.VayDNS.ResolvedVayDNSKeepAlive()
			cfg.Transport.RecordType = tunnel.VayDNS.RecordType
			if cfg.Transport.RecordType == "" {
				cfg.Transport.RecordType = "txt" // vaydns-server's default
			}
		}
	}

	// Build backend config
	cfg.Backend.Type = string(backend.Type)

	switch backend.Type {
	case config.BackendSOCKS:
		if backend.HasSocksAuth() {
			cfg.Backend.User = backend.Socks.User
			cfg.Backend.Password = backend.Socks.Password
		}

	case config.BackendSSH:
		cfg.Backend.User = opts.User
		cfg.Backend.Password = opts.Password
		if opts.PrivateKey != "" {
			key, err := readPEMBlock(opts.PrivateKey, func(t string) bool { return strings.HasSuffix(t, "PRIVATE KEY") })
			if err != nil {
				return nil, fmt.Errorf("failed to read private key: %w", err)
			}
			cfg.Backend.PK = key
		}

	case config.BackendShadowsocks:
		if backend.Shadowsocks == nil {
			return nil, fmt.Errorf("shadowsocks config is missing")
		}
		cfg.Backend.Method = backend.Shadowsocks.Method
		cfg.Backend.Password = backend.Shadowsocks.Password

	case config.BackendReverse:
		if backend.Reverse == nil {
			return nil, fmt.Errorf("reverse config is missing")
		}
		cfg.Backend.Secret = backend.Reverse.Secret
	}

	return cfg, nil
}

// readPEMBlock returns, as PEM, the first block in the file whose type is
// wanted, so nothing else in the file (such as a key next to a
// certificate) is shared.
func readPEMBlock(path string, wanted func(blockType string) bool) (string, error) {
	data, err := fsutil.ReadRegularFile(path)
	if err != nil {
		return "", err
	}
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			return "", fmt.Errorf("%s: no suitable PEM block", path)
		}
		if wanted(block.Type) {
			return string(pem.EncodeToMemory(block)), nil
		}
	}
}
