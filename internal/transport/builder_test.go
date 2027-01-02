package transport

import (
	"errors"
	"os"
	"path/filepath"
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

// fakeBin resolves every server binary to /usr/local/bin. Not for VayDNS
// tunnels with a record type: their plan runs vaydns-server.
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
			{Tag: "tun2", Transport: config.TransportSlipstream, Backend: "ssh", Domain: "t2.e2e.test", Port: 5311, Slipstream: slip("tun2")},
			{Tag: "tun5", Transport: config.TransportSlipstream, Backend: "cu1", Domain: "t5.e2e.test", Port: 5314, Slipstream: slip("tun5")},
			{Tag: "tun3", Transport: config.TransportSlipstream, Backend: "ss1", Domain: "t3.e2e.test", Port: 5312, Slipstream: slip("tun3")},
			{Tag: "tun6", Transport: config.TransportDNSTT, Backend: "socks", Domain: "t6.e2e.test", Port: 5315, DNSTT: &config.DNSTTConfig{PrivateKey: d("tun6", "server.key")}},
			{Tag: "mtu1", Transport: config.TransportDNSTT, Backend: "socks", Domain: "m1.e2e.test", Port: 5321, DNSTT: &config.DNSTTConfig{MTU: 1100, PrivateKey: d("mtu1", "server.key")}},
			{Tag: "tun15", Transport: config.TransportVayDNS, Backend: "cu1", Domain: "t15.e2e.test", Port: 5320, VayDNS: &config.VayDNSConfig{PrivateKey: d("tun15", "server.key")}},
			{Tag: "vcompat", Transport: config.TransportVayDNS, Backend: "socks", Domain: "v9.e2e.test", Port: 5322, VayDNS: &config.VayDNSConfig{PrivateKey: d("vcompat", "server.key"), DnsttCompat: true}},
			{Tag: "vall", Transport: config.TransportVayDNS, Backend: "socks", Domain: "va.e2e.test", Port: 5323, VayDNS: &config.VayDNSConfig{
				PrivateKey: d("vall", "server.key"), Fallback: "127.0.0.1:5353", ClientIDSize: 4, QueueSize: 1024,
				KCPWindowSize: 256, QueueOverflow: "block", LogLevel: "debug"}},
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
		{"tun2", nil,
			`/usr/local/bin/slipstream-server --dns-listen-host 127.0.0.1 --domain t2.e2e.test --dns-listen-port 5311 --target-address 127.0.0.1:22 --cert /etc/dnstm/tunnels/tun2/cert.pem --key /etc/dnstm/tunnels/tun2/key.pem`,
			[]string{d("tun2", "cert.pem"), d("tun2", "key.pem")}},
		{"tun5", nil,
			`/usr/local/bin/slipstream-server --dns-listen-host 127.0.0.1 --domain t5.e2e.test --dns-listen-port 5314 --target-address 127.0.0.1:8080 --cert /etc/dnstm/tunnels/tun5/cert.pem --key /etc/dnstm/tunnels/tun5/key.pem`,
			[]string{d("tun5", "cert.pem"), d("tun5", "key.pem")}},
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
			`/usr/local/bin/vaydns-server -udp 127.0.0.1:5320 -privkey-file /etc/dnstm/tunnels/tun15/server.key -mtu 1232 -domain t15.e2e.test -upstream 127.0.0.1:8080 -idle-timeout 10s -keepalive 2s`,
			[]string{d("tun15", "server.key")}},
		{"vcompat", nil,
			`/usr/local/bin/vaydns-server -udp 127.0.0.1:5322 -privkey-file /etc/dnstm/tunnels/vcompat/server.key -mtu 1232 -domain v9.e2e.test -upstream 127.0.0.1:20962 -idle-timeout 2m -keepalive 10s -dnstt-compat`,
			[]string{d("vcompat", "server.key")}},
		{"vall", nil,
			`/usr/local/bin/vaydns-server -udp 127.0.0.1:5323 -privkey-file /etc/dnstm/tunnels/vall/server.key -mtu 1232 -domain va.e2e.test -upstream 127.0.0.1:20962 -idle-timeout 10s -keepalive 2s -fallback 127.0.0.1:5353 -clientid-size 4 -queue-size 1024 -kcp-window-size 256 -queue-overflow block -log-level debug`,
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
	r, err := planTunnel(tun, cfg.GetBackendByTag("ss1"), nil, fakeBin)
	if err != nil {
		t.Fatal(err)
	}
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

// Configs are saved without defaults (tunnel add stores only what was given),
// so the builder's own fallbacks must give what the defaults would.
func TestPlanTunnel_Raw(t *testing.T) {
	key := "/etc/dnstm/tunnels/raw/server.key"
	socks := &config.BackendConfig{Tag: "socks", Type: config.BackendSOCKS} // no address
	for _, c := range []struct {
		name   string
		tunnel config.TunnelConfig
		cmd    string
	}{
		{"dnstt, no MTU", config.TunnelConfig{Tag: "raw", Transport: config.TransportDNSTT, Domain: "r.e2e.test", Port: 5330, DNSTT: &config.DNSTTConfig{PrivateKey: key}},
			`/usr/local/bin/dnstt-server -udp 127.0.0.1:5330 -privkey-file /etc/dnstm/tunnels/raw/server.key -mtu 1232 r.e2e.test 127.0.0.1:1080`},
		{"vaydns, nothing set", config.TunnelConfig{Tag: "raw", Transport: config.TransportVayDNS, Domain: "r.e2e.test", Port: 5330, VayDNS: &config.VayDNSConfig{PrivateKey: key}},
			`/usr/local/bin/vaydns-server -udp 127.0.0.1:5330 -privkey-file /etc/dnstm/tunnels/raw/server.key -mtu 1232 -domain r.e2e.test -upstream 127.0.0.1:1080 -idle-timeout 10s -keepalive 2s`},
		{"vaydns, defaults written out", config.TunnelConfig{Tag: "raw", Transport: config.TransportVayDNS, Domain: "r.e2e.test", Port: 5330, VayDNS: &config.VayDNSConfig{
			PrivateKey: key, QueueSize: config.DefaultVayDNSQueueSize, QueueOverflow: "drop", LogLevel: "info", RecordType: "txt"}},
			`/usr/local/bin/vaydns-server -udp 127.0.0.1:5330 -privkey-file /etc/dnstm/tunnels/raw/server.key -mtu 1232 -domain r.e2e.test -upstream 127.0.0.1:1080 -idle-timeout 10s -keepalive 2s`},
	} {
		r, err := planTunnel(&c.tunnel, socks, nil, fakeBin)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := strings.Join(r.Command, " "); got != c.cmd {
			t.Errorf("%s: command\n got %s\nwant %s", c.name, got, c.cmd)
		}
	}

	// A Shadowsocks backend saved without a method gets the default cipher.
	tun := &config.TunnelConfig{Tag: "raw", Transport: config.TransportSlipstream, Domain: "r.e2e.test", Port: 5330,
		Slipstream: &config.SlipstreamConfig{Cert: "/c.pem", Key: "/k.pem"}}
	ss := &config.BackendConfig{Tag: "ss", Type: config.BackendShadowsocks, Shadowsocks: &config.ShadowsocksConfig{Password: "x"}}
	r, err := planTunnel(tun, ss, nil, fakeBin)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(r.configFile), `"method": "aes-256-gcm"`) {
		t.Errorf("shadowsocks config without a method: %s", r.configFile)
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
		{"dnstt with an empty key", config.TunnelConfig{Tag: "x", Transport: config.TransportDNSTT, DNSTT: &config.DNSTTConfig{}}, socks, fakeBin, "dnstt private key path not set for tunnel x"},
		{"vaydns without key", config.TunnelConfig{Tag: "x", Transport: config.TransportVayDNS, VayDNS: &config.VayDNSConfig{}}, socks, fakeBin, "vaydns private key path not set for tunnel x"},
		{"shadowsocks without its settings", config.TunnelConfig{Tag: "x", Transport: config.TransportSlipstream, Slipstream: &config.SlipstreamConfig{Cert: "/c", Key: "/k"}},
			&config.BackendConfig{Tag: "ss", Type: config.BackendShadowsocks}, fakeBin, "shadowsocks backend missing configuration"},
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

// The server gets every domain, the first one first. An older one would use only
// the last.
func TestPlanVayDNSDomains(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vaydns-server")
	bin := func(binary.BinaryType) (string, error) { return path, nil }
	backend := &config.BackendConfig{Tag: "socks", Type: config.BackendSOCKS, Address: "127.0.0.1:1080"}
	tunnel := &config.TunnelConfig{Tag: "v", Transport: config.TransportVayDNS, Backend: "socks", Domain: "v.example.com", Domains: []string{"v.example.net", "v.example.org"},
		VayDNS: &config.VayDNSConfig{PrivateKey: "/k"}}
	for version, ok := range map[string]bool{"0.3.0": false, "0.4.0": true} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n[ \"$1\" = -v ] && echo "+version+"\n"), 0755); err != nil {
			t.Fatal(err)
		}
		r, err := planTunnel(tunnel, backend, nil, bin)
		if !ok {
			if err == nil || !strings.Contains(err.Error(), "need vaydns-server v0.4.0") {
				t.Errorf("%s: %v", version, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(r.Command, " "); !strings.Contains(got, " -domain v.example.com -domain v.example.net -domain v.example.org -upstream ") {
			t.Errorf("%s: %s", version, got)
		}
	}
}

func TestPlanVayDNSRecordType(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vaydns-server")
	bin := func(binary.BinaryType) (string, error) { return path, nil }
	backend := &config.BackendConfig{Tag: "socks", Type: config.BackendSOCKS, Address: "127.0.0.1:1080"}
	for _, tt := range []struct {
		version, recordType string
		want                bool
	}{
		{"0.3.0", "cname", true},
		{"0.3.0", "txt", false},
		{"0.3.0", "", false},
		{"0.4.0", "cname", false},
		{"0.10.0", "srv", false},
		{"0.4.0", "a", true},
		{"0.4.0", "aaaa", false},
		{"0.4.0", "ns", false},
		{"0.3.0", "ns", true},
		{"dev", "cname", true},
	} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n[ \"$1\" = -v ] && echo "+tt.version+"\n"), 0755); err != nil {
			t.Fatal(err)
		}
		tunnel := &config.TunnelConfig{Tag: "v", Transport: config.TransportVayDNS, Backend: "socks", Domain: "v.example.com",
			VayDNS: &config.VayDNSConfig{PrivateKey: "/k", RecordType: tt.recordType}}
		r, err := planTunnel(tunnel, backend, nil, bin)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.HasSuffix(strings.Join(r.Command, " "), " -record-type "+tt.recordType); got != tt.want {
			t.Errorf("%s, %q: %v", tt.version, tt.recordType, r.Command)
		}
	}
}
