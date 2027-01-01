package transport

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/fsutil"
	"github.com/net2share/dnstm/internal/syscmd"
	"github.com/net2share/dnstm/internal/system"
	"github.com/net2share/go-corelib/binman"
)

// outboundProxyKey is ssserver's setting for the proxy it connects through.
const outboundProxyKey = "outbound_proxy"

// proxyURL returns the built-in SOCKS proxy b as ssserver takes it.
func proxyURL(b *config.BackendConfig) (string, error) {
	if b == nil || !b.IsBuiltinSocks() {
		return "", fmt.Errorf("a Shadowsocks backend with block_private needs the built-in %q backend", config.BuiltinSocksTag)
	}
	if err := b.CheckBuiltinSocks(); err != nil {
		return "", err
	}
	if !b.HasSocksAuth() {
		return "socks5://" + b.Address, nil
	}
	user, password := b.Socks.ProxyLogin()
	return fmt.Sprintf("socks5://%s:%s@%s", user, password, b.Address), nil
}

// checkOutboundProxy makes sure ssserver knows outboundProxyKey: a version
// before 1.25.0 would ignore it and connect directly. Replaced in tests.
var checkOutboundProxy = func(ssserver string) error {
	out, err := syscmd.Command(ssserver, "--version").Output()
	if err != nil {
		return fmt.Errorf("%s --version: %w", ssserver, err)
	}
	return checkSSServerVersion(ssserver, string(out))
}

func checkSSServerVersion(ssserver, out string) error {
	const first = "1.25.0"
	f := strings.Fields(out) // "shadowsocks 1.25.0"
	if len(f) < 2 {
		return fmt.Errorf("%s --version gave %q, not a version", ssserver, out)
	}
	if binman.CompareVersions(f[1], first) < 0 {
		return fmt.Errorf("%s is version %s, and a Shadowsocks backend with block_private needs %s or newer; 'dnstm update --force' installs it", ssserver, f[1], first)
	}
	return nil
}

// blockPrivate returns the proxy URL for a backend with block_private, once
// it knows that ssserver will use it.
func blockPrivate(socks *config.BackendConfig, ssserver string) (string, error) {
	url, err := proxyURL(socks)
	if err != nil {
		return "", err
	}
	return url, checkOutboundProxy(ssserver)
}

// CheckBlockPrivate fails as building a tunnel for backend would, if that has
// block_private and the server cannot provide it.
func CheckBlockPrivate(backend, socks *config.BackendConfig) error {
	if !backend.BlocksPrivate() {
		return nil
	}
	ssserver, err := getBinManager().GetPath(binary.BinarySSServer)
	if err == nil {
		_, err = blockPrivate(socks, ssserver)
	}
	return err
}

// UpdateOutboundProxy puts the built-in SOCKS proxy's current address and
// login in the config file of a tunnel whose backend has block_private. A
// tunnel without that file has no unit yet.
func UpdateOutboundProxy(tunnel *config.TunnelConfig, socks *config.BackendConfig) error {
	path := filepath.Join(tunnel.Dir(), GeneratedConfigFile)
	data, err := fsutil.ReadRegularFile(path) // the dnstm user may replace it
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if data, err = withOutboundProxy(data, socks); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	uid, gid, err := system.DnstmIDs()
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomicOwned(path, data, 0600, uid, gid)
}

// GeneratedBind returns the bind options in the config file generated for a
// Shadowsocks tunnel.
func GeneratedBind(tunnel *config.TunnelConfig) (*BuildOptions, error) {
	data, err := fsutil.ReadRegularFile(filepath.Join(tunnel.Dir(), GeneratedConfigFile))
	if err != nil {
		return nil, err
	}
	return parseBind(data)
}

func parseBind(data []byte) (*BuildOptions, error) {
	var ss struct {
		Server string `json:"server"`
		Port   int    `json:"server_port"`
	}
	if err := json.Unmarshal(data, &ss); err != nil {
		return nil, err
	}
	if ss.Server == "" || ss.Port == 0 {
		return nil, fmt.Errorf("%s has no server address", GeneratedConfigFile)
	}
	return &BuildOptions{BindHost: ss.Server, BindPort: ss.Port}, nil
}

func withOutboundProxy(data []byte, socks *config.BackendConfig) ([]byte, error) {
	var ss map[string]any
	if err := json.Unmarshal(data, &ss); err != nil {
		return nil, err
	}
	url, err := proxyURL(socks)
	if err != nil {
		return nil, err
	}
	ss[outboundProxyKey] = url
	return json.MarshalIndent(ss, "", "    ")
}
