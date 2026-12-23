package router

import (
	"net/netip"
	"testing"
)

func TestUnitAddress(t *testing.T) {
	for unit, want := range map[string]string{
		"[Service]\nExecStart=/usr/local/bin/dnstt-server -udp 203.0.113.7:53 -privkey-file /k -mtu 1232 t.example.com 127.0.0.1:1080\n": "203.0.113.7",
		"ExecStart=\"/usr/local/bin/vaydns-server\" \"-udp\" \"203.0.113.7:53\" \"-upstream\" \"10.0.0.9:80\"\n":                         "203.0.113.7",
		"ExecStart=/usr/local/bin/slipstream-server --dns-listen-host 203.0.113.7 --domain t.example.com":                                "203.0.113.7",
		"ExecStart=/usr/local/bin/ssserver -c /etc/dnstm/tunnels/a/config.json\n":                                                        "",
		"# ExecStart=x -udp 203.0.113.7:53\nExecStart=/opt/own\n":                                                                        "",
	} {
		got, ok := unitAddress(unit)
		if ok != (want != "") || ok && got.String() != want {
			t.Errorf("%q: got %v, %v", unit, got, ok)
		}
	}
}

func TestAddressGone(t *testing.T) {
	for addr, want := range map[string]bool{"127.0.0.1": false, "0.0.0.0": false, "203.0.113.7": true} {
		if got := addressGone(netip.MustParseAddr(addr)); got != want {
			t.Errorf("%s: gone = %v", addr, got)
		}
	}
}
