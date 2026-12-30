package transport

import (
	"testing"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/golden"
	"github.com/net2share/dnstm/internal/service"
)

// The whole unit of each kind of tunnel, and the config file of the ones that
// have one. TestPlanTunnel covers more command lines.
func TestUnitText(t *testing.T) {
	old := checkOutboundProxy
	defer func() { checkOutboundProxy = old }()
	checkOutboundProxy = func(string) error { return nil }

	const dir = "/etc/dnstm/tunnels/tag/"
	slipstream := config.TunnelConfig{Transport: config.TransportSlipstream, Slipstream: &config.SlipstreamConfig{Cert: dir + "cert.pem", Key: dir + "key.pem"}}
	dnstt := config.TunnelConfig{Transport: config.TransportDNSTT, DNSTT: &config.DNSTTConfig{PrivateKey: dir + "server.key"}}
	vaydns := config.TunnelConfig{Transport: config.TransportVayDNS, VayDNS: &config.VayDNSConfig{PrivateKey: dir + "server.key"}}

	socks := &config.BackendConfig{Tag: config.BuiltinSocksTag, Type: config.BackendSOCKS, Address: "127.0.0.1:20962"}
	socksAuth := &config.BackendConfig{Tag: config.BuiltinSocksTag, Type: config.BackendSOCKS, Address: "127.0.0.1:20962",
		Socks: &config.SocksConfig{User: "user", Password: "secret"}}
	shadowsocks := func(blockPrivate bool) *config.BackendConfig {
		return &config.BackendConfig{Tag: "ss", Type: config.BackendShadowsocks,
			Shadowsocks: &config.ShadowsocksConfig{Method: "aes-256-gcm", Password: "secret", BlockPrivate: blockPrivate}}
	}
	reverse := &config.BackendConfig{Tag: "tag", Type: config.BackendReverse, Address: "127.0.0.1:20963",
		Reverse: &config.ReverseConfig{Secret: "secret", Proxy: "127.0.0.1:1080"}}
	multi := &BuildOptions{BindHost: "127.0.0.1", BindPort: 5310}
	single := &BuildOptions{BindHost: "198.51.100.7", BindPort: 53}

	for name, c := range map[string]struct {
		tunnel  config.TunnelConfig
		backend *config.BackendConfig
		opts    *BuildOptions
	}{
		"slipstream-multi":          {slipstream, socks, multi},
		"slipstream-single":         {slipstream, socks, single},
		"dnstt-multi":               {dnstt, socks, multi},
		"dnstt-single":              {dnstt, socks, single},
		"vaydns-multi":              {vaydns, socks, multi},
		"vaydns-single":             {vaydns, socks, single},
		"vaydns-reverse":            {vaydns, reverse, multi},
		"shadowsocks-multi":         {slipstream, shadowsocks(false), multi},
		"shadowsocks-single":        {slipstream, shadowsocks(false), single},
		"shadowsocks-block-private": {slipstream, shadowsocks(true), &BuildOptions{BindHost: "127.0.0.1", BindPort: 5310, Proxy: socks}},
		"shadowsocks-block-private-socks-auth": {slipstream, shadowsocks(true),
			&BuildOptions{BindHost: "127.0.0.1", BindPort: 5310, Proxy: socksAuth}},
	} {
		t.Run(name, func(t *testing.T) {
			c.tunnel.Tag, c.tunnel.Domain = "tag", "t.example.com"
			r, err := planTunnel(&c.tunnel, c.backend, c.opts, fakeBin)
			if err != nil {
				t.Fatal(err)
			}
			text, err := service.RenderUnit(r.unit("dnstm-tag"))
			if err != nil {
				t.Fatal(err)
			}
			golden.Check(t, name+".service", text)
			if r.configFile != nil {
				golden.Check(t, name+".config.json", string(r.configFile))
			}
		})
	}
}
