package transport

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/config"
)

func TestBlockPrivate(t *testing.T) {
	old := checkOutboundProxy
	defer func() { checkOutboundProxy = old }()
	checkOutboundProxy = func(string) error { return nil }

	tun := &config.TunnelConfig{Tag: "a", Transport: config.TransportSlipstream, Domain: "a.example.com", Port: 5310,
		Slipstream: &config.SlipstreamConfig{Cert: "/c.pem", Key: "/k.pem"}}
	ss := &config.BackendConfig{Tag: "ss", Type: config.BackendShadowsocks, Shadowsocks: &config.ShadowsocksConfig{Password: "x", BlockPrivate: true}}
	socks := &config.BackendConfig{Tag: config.BuiltinSocksTag, Type: config.BackendSOCKS, Address: "127.0.0.1:20962"}
	opts := &BuildOptions{BindHost: "127.0.0.1", BindPort: 5310, Proxy: socks}
	proxyOf := func() any {
		t.Helper()
		r, err := planTunnel(tun, ss, opts, fakeBin)
		if err != nil {
			t.Fatal(err)
		}
		if on := ss.Shadowsocks.BlockPrivate; (r.proxyAddr == socks.Address) != on {
			t.Errorf("proxy address %q with block_private %v", r.proxyAddr, on)
		}
		var m map[string]any
		if err := json.Unmarshal(r.configFile, &m); err != nil {
			t.Fatal(err)
		}
		return m[outboundProxyKey]
	}

	if got := proxyOf(); got != "socks5://127.0.0.1:20962" {
		t.Errorf("no login: %v", got)
	}
	// Neither the password itself nor anything a URL would need to escape.
	socks.Socks = &config.SocksConfig{User: "u", Password: "p@ss/ word%"}
	_, login := socks.Socks.ProxyLogin()
	if got := proxyOf(); got != "socks5://shadowsocks:"+login+"@127.0.0.1:20962" || len(login) != 64 {
		t.Errorf("login: %v", got)
	}
	ss.Shadowsocks.BlockPrivate = false
	if got := proxyOf(); got != nil {
		t.Errorf("off, but it uses %v", got)
	}

	ss.Shadowsocks.BlockPrivate = true
	opts.Proxy = nil
	if _, err := planTunnel(tun, ss, opts, fakeBin); err == nil {
		t.Error("built without the proxy")
	}
	opts.Proxy = socks
	checkOutboundProxy = func(string) error { return errors.New("too old") }
	if _, err := planTunnel(tun, ss, opts, fakeBin); err == nil {
		t.Error("built with an ssserver that ignores the proxy")
	}
}

func TestWithOutboundProxy(t *testing.T) {
	socks := &config.BackendConfig{Tag: config.BuiltinSocksTag, Type: config.BackendSOCKS, Address: "127.0.0.1:20962"}
	got, err := withOutboundProxy([]byte(`{"password": "x", "server_port": 5310, "outbound_proxy": "socks5://old@127.0.0.1:1"}`), socks)
	if err != nil {
		t.Fatal(err)
	}
	want := `{
    "outbound_proxy": "socks5://127.0.0.1:20962",
    "password": "x",
    "server_port": 5310
}`
	if string(got) != want {
		t.Errorf("got %s", got)
	}
}

func TestCheckSSServerVersion(t *testing.T) {
	for out, ok := range map[string]bool{"shadowsocks 1.25.0\n": true, "shadowsocks 1.26.1": true, "shadowsocks 1.24.0\n": false, "": false} {
		if err := checkSSServerVersion("/x", out); (err == nil) != ok {
			t.Errorf("%q: %v", strings.TrimSpace(out), err)
		}
	}
}

func TestParseBind(t *testing.T) {
	b, err := parseBind([]byte(`{"server": "192.0.2.1", "server_port": 53, "password": "x"}`))
	if err != nil || b.BindHost != "192.0.2.1" || b.BindPort != 53 {
		t.Errorf("got %+v, %v", b, err)
	}
	for _, bad := range []string{`{}`, `{"server": "192.0.2.1"}`, `not json`} {
		if _, err := parseBind([]byte(bad)); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}
