package transport

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
)

func TestSIP003Options(t *testing.T) {
	got := SIP003Options([][2]string{
		{"domain", "t.example.com"},
		{"cert", `/opt/a;b=c\d.pem`},
	})
	want := `domain=t.example.com;cert=/opt/a\;b\=c\\d.pem`
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// fakeBin resolves every server binary to /usr/local/bin.
func fakeBin(bt binary.BinaryType) (string, error) { return "/usr/local/bin/" + string(bt), nil }

// The expected command lines are those of units dnstm generated in the e2e
// container, with the SOCKS address and bind host filled in.
func TestPlanTunnel(t *testing.T) {
	d := func(tag, f string) string { return "/etc/dnstm/tunnels/" + tag + "/" + f }
	slip := func(tag string) *config.SlipstreamConfig {
		return &config.SlipstreamConfig{Cert: d(tag, "cert.pem"), Key: d(tag, "key.pem")}
	}
	cfg := &config.Config{
		Backends: []config.BackendConfig{
			{Tag: "socks", Type: config.BackendSOCKS, Address: "127.0.0.1:20962"},
			{Tag: "ssh", Type: config.BackendSSH, Address: "127.0.0.1:22"},
			{Tag: "ss1", Type: config.BackendShadowsocks, Shadowsocks: &config.ShadowsocksConfig{Password: "pw-fixed-1"}},
			{Tag: "cu1", Type: config.BackendCustom, Address: "127.0.0.1:8080"},
			{Tag: "bare", Type: config.BackendSSH},
		},
		Tunnels: []config.TunnelConfig{
			{Tag: "tun1", Transport: config.TransportSlipstream, Backend: "socks", Domain: "t1.e2e.test", Port: 5310, Slipstream: slip("tun1")},
			{Tag: "tun3", Transport: config.TransportSlipstream, Backend: "ss1", Domain: "t3.e2e.test", Port: 5312, Slipstream: slip("tun3")},
			{Tag: "tun6", Transport: config.TransportDNSTT, Backend: "socks", Domain: "t6.e2e.test", Port: 5315, DNSTT: &config.DNSTTConfig{PrivateKey: d("tun6", "server.key")}},
			{Tag: "mtu1", Transport: config.TransportDNSTT, Backend: "socks", Domain: "m1.e2e.test", Port: 5321, DNSTT: &config.DNSTTConfig{MTU: 1100, PrivateKey: d("mtu1", "server.key")}},
			{Tag: "tun15", Transport: config.TransportVayDNS, Backend: "cu1", Domain: "t15.e2e.test", Port: 5320, VayDNS: &config.VayDNSConfig{PrivateKey: d("tun15", "server.key")}},
			{Tag: "vcompat", Transport: config.TransportVayDNS, Backend: "socks", Domain: "v9.e2e.test", Port: 5322, VayDNS: &config.VayDNSConfig{PrivateKey: d("vcompat", "server.key"), DnsttCompat: true}},
			{Tag: "vall", Transport: config.TransportVayDNS, Backend: "socks", Domain: "va.e2e.test", Port: 5323, VayDNS: &config.VayDNSConfig{
				PrivateKey: d("vall", "server.key"), Fallback: "127.0.0.1:5353", ClientIDSize: 4, QueueSize: 1024,
				KCPWindowSize: 256, QueueOverflow: "block", LogLevel: "debug", RecordType: "cname"}},
			{Tag: "bare1", Transport: config.TransportDNSTT, Backend: "bare", Domain: "b1.e2e.test", Port: 5324, DNSTT: &config.DNSTTConfig{PrivateKey: d("bare1", "server.key")}},
		},
	}
	cfg.ApplyDefaults()
	single := &BuildOptions{BindHost: "198.51.100.7", BindPort: 53}

	for _, c := range []struct {
		tag   string
		opts  *BuildOptions
		cmd   string
		reads []string
	}{
		{"tun1", nil,
			`/usr/local/bin/slipstream-server --dns-listen-host 127.0.0.1 --domain t1.e2e.test --dns-listen-port 5310 --target-address 127.0.0.1:20962 --cert /etc/dnstm/tunnels/tun1/cert.pem --key /etc/dnstm/tunnels/tun1/key.pem`,
			[]string{d("tun1", "cert.pem"), d("tun1", "key.pem")}},
		{"tun1", single,
			`/usr/local/bin/slipstream-server --dns-listen-host 198.51.100.7 --domain t1.e2e.test --dns-listen-port 53 --target-address 127.0.0.1:20962 --cert /etc/dnstm/tunnels/tun1/cert.pem --key /etc/dnstm/tunnels/tun1/key.pem`,
			[]string{d("tun1", "cert.pem"), d("tun1", "key.pem")}},
		{"tun3", nil,
			`/usr/local/bin/ssserver -c /etc/dnstm/tunnels/tun3/config.json`,
			[]string{d("tun3", "cert.pem"), d("tun3", "key.pem"), d("tun3", "config.json")}},
		{"tun6", nil,
			`/usr/local/bin/dnstt-server -udp 127.0.0.1:5315 -privkey-file /etc/dnstm/tunnels/tun6/server.key -mtu 1232 t6.e2e.test 127.0.0.1:20962`,
			[]string{d("tun6", "server.key")}},
		{"mtu1", nil,
			`/usr/local/bin/dnstt-server -udp 127.0.0.1:5321 -privkey-file /etc/dnstm/tunnels/mtu1/server.key -mtu 1100 m1.e2e.test 127.0.0.1:20962`,
			[]string{d("mtu1", "server.key")}},
		{"tun15", nil,
			`/usr/local/bin/vaydns-server -udp 127.0.0.1:5320 -privkey-file /etc/dnstm/tunnels/tun15/server.key -mtu 1232 -domain t15.e2e.test -upstream 127.0.0.1:8080 -idle-timeout 10s -keepalive 2s -clientid-size 2`,
			[]string{d("tun15", "server.key")}},
		{"vcompat", nil,
			`/usr/local/bin/vaydns-server -udp 127.0.0.1:5322 -privkey-file /etc/dnstm/tunnels/vcompat/server.key -mtu 1232 -domain v9.e2e.test -upstream 127.0.0.1:20962 -idle-timeout 2m -keepalive 10s -dnstt-compat`,
			[]string{d("vcompat", "server.key")}},
		{"vall", nil,
			`/usr/local/bin/vaydns-server -udp 127.0.0.1:5323 -privkey-file /etc/dnstm/tunnels/vall/server.key -mtu 1232 -domain va.e2e.test -upstream 127.0.0.1:20962 -idle-timeout 10s -keepalive 2s -fallback 127.0.0.1:5353 -clientid-size 4 -queue-size 1024 -kcp-window-size 256 -queue-overflow block -log-level debug -record-type cname`,
			[]string{d("vall", "server.key")}},
		{"bare1", nil, // a backend with no address gets its type's default
			`/usr/local/bin/dnstt-server -udp 127.0.0.1:5324 -privkey-file /etc/dnstm/tunnels/bare1/server.key -mtu 1232 b1.e2e.test 127.0.0.1:22`,
			[]string{d("bare1", "server.key")}},
	} {
		tun := cfg.GetTunnelByTag(c.tag)
		r, err := planTunnel(tun, cfg.GetBackendByTag(tun.Backend), c.opts, fakeBin)
		if err != nil {
			t.Errorf("%s: %v", c.tag, err)
			continue
		}
		if got := strings.Join(r.Command, " "); got != c.cmd {
			t.Errorf("%s: command\n got %s\nwant %s", c.tag, got, c.cmd)
		}
		if !slices.Equal(r.ReadPaths, c.reads) {
			t.Errorf("%s: read paths %v, want %v", c.tag, r.ReadPaths, c.reads)
		}
		if r.ConfigDir != "/etc/dnstm/tunnels/"+c.tag {
			t.Errorf("%s: config dir %s", c.tag, r.ConfigDir)
		}
		if r.BindToPort53 != (c.opts == single) {
			t.Errorf("%s: BindToPort53 = %v", c.tag, r.BindToPort53)
		}
		if (r.configFile != nil) != (c.tag == "tun3") {
			t.Errorf("%s: config file %q", c.tag, r.configFile)
		}
	}

	// The Shadowsocks config, as written in the e2e container.
	tun := cfg.GetTunnelByTag("tun3")
	r, _ := planTunnel(tun, cfg.GetBackendByTag("ss1"), nil, fakeBin)
	want := `{
    "method": "aes-256-gcm",
    "mode": "tcp_only",
    "password": "pw-fixed-1",
    "plugin": "/usr/local/bin/slipstream-server",
    "plugin_mode": "tcp_only",
    "plugin_opts": "domain=t3.e2e.test;dns-listen-host=127.0.0.1;dns-listen-port=5312;cert=/etc/dnstm/tunnels/tun3/cert.pem;key=/etc/dnstm/tunnels/tun3/key.pem",
    "server": "127.0.0.1",
    "server_port": 5312
}`
	if string(r.configFile) != want {
		t.Errorf("shadowsocks config\n got %s\nwant %s", r.configFile, want)
	}
}

func TestPlanTunnel_Errors(t *testing.T) {
	socks := &config.BackendConfig{Tag: "socks", Type: config.BackendSOCKS, Address: "127.0.0.1:1080"}
	ss := &config.BackendConfig{Tag: "ss", Type: config.BackendShadowsocks, Shadowsocks: &config.ShadowsocksConfig{Password: "x"}}
	key := "/etc/dnstm/tunnels/x/server.key"
	missing := func(binary.BinaryType) (string, error) { return "", errors.New("binary vaydns-server not found") }
	for _, c := range []struct {
		name    string
		tunnel  config.TunnelConfig
		backend *config.BackendConfig
		bin     binaryPath
		want    string
	}{
		{"unknown transport", config.TunnelConfig{Tag: "x", Transport: "bogus"}, socks, fakeBin, "unknown transport type: bogus"},
		{"slipstream without cert", config.TunnelConfig{Tag: "x", Transport: config.TransportSlipstream}, socks, fakeBin, "slipstream cert/key paths not set for tunnel x"},
		{"dnstt without key", config.TunnelConfig{Tag: "x", Transport: config.TransportDNSTT}, socks, fakeBin, "dnstt private key path not set for tunnel x"},
		{"dnstt with shadowsocks", config.TunnelConfig{Tag: "x", Transport: config.TransportDNSTT, DNSTT: &config.DNSTTConfig{PrivateKey: key}}, ss, fakeBin, "DNSTT transport does not support Shadowsocks backend"},
		{"vaydns with shadowsocks", config.TunnelConfig{Tag: "x", Transport: config.TransportVayDNS, VayDNS: &config.VayDNSConfig{PrivateKey: key}}, ss, fakeBin, "VayDNS transport does not support Shadowsocks backend"},
		{"binary missing", config.TunnelConfig{Tag: "x", Transport: config.TransportVayDNS, VayDNS: &config.VayDNSConfig{PrivateKey: key}}, socks, missing, "binary vaydns-server not found"},
	} {
		_, err := planTunnel(&c.tunnel, c.backend, nil, c.bin)
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: error %v, want %q", c.name, err, c.want)
		}
	}
}
