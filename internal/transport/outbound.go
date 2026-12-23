package transport

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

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
		return fmt.Errorf("%s is version %s, and a Shadowsocks backend with block_private needs %s or newer; 'dnstm update' installs it", ssserver, f[1], first)
	}
	return nil
}

// UpdateOutboundProxy puts the built-in SOCKS proxy's current address and
// login in the config file of a Shadowsocks tunnel, and reports whether that
// changed it. A tunnel that uses no proxy is left as it is.
func UpdateOutboundProxy(tunnel *config.TunnelConfig, socks *config.BackendConfig) (bool, error) {
	path := filepath.Join(tunnel.Dir(), GeneratedConfigFile)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) { // no unit was generated yet
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var ss map[string]any
	if err := json.Unmarshal(data, &ss); err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	url, err := proxyURL(socks)
	if err != nil {
		return false, err
	}
	if old, ok := ss[outboundProxyKey]; !ok || old == url {
		return false, nil
	}
	ss[outboundProxyKey] = url
	if data, err = json.MarshalIndent(ss, "", "    "); err != nil {
		return false, err
	}
	uid, gid, err := system.DnstmIDs()
	if err != nil {
		return false, err
	}
	return true, fsutil.WriteFileAtomicOwned(path, data, 0600, uid, gid)
}
