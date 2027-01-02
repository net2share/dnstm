package router

import (
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/network"
	"github.com/net2share/dnstm/internal/notice"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/testutil"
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

// After a change of its settings, a tunnel in single mode listens where it did,
// also if dnstm would choose another address now.
func TestPlanUnitStays(t *testing.T) {
	var own string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ip, ok := a.(*net.IPNet); ok && ip.IP.To4() != nil && !ip.IP.IsLoopback() {
			own = ip.IP.String()
		}
	}
	if own == "" {
		t.Skip("only a loopback address here")
	}
	testutil.FakeServer(t, nil, nil)
	server := filepath.Join(t.TempDir(), "server")
	if err := os.WriteFile(server, []byte("#!/bin/sh\necho v0.4.3\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DNSTM_VAYDNS_SERVER_PATH", server)
	cfg := &config.Config{
		Route:    config.RouteConfig{Mode: "single", Active: "v"},
		Backends: []config.BackendConfig{{Tag: "web", Type: config.BackendCustom, Address: "127.0.0.1:80"}},
		Tunnels: []config.TunnelConfig{{Tag: "v", Transport: config.TransportVayDNS, Backend: "web", Domain: "v.example.com", Domains: []string{"v.example.net"}, Port: 5310,
			VayDNS: &config.VayDNSConfig{PrivateKey: "/k"}}},
	}
	path := service.GetServicePath("dnstm-v")
	if err := os.WriteFile(path, []byte("[Service]\nExecStart=\"/x\" \"-udp\" \""+own+":53\" \"-domain\" \"v.example.com\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	write, err := PlanUnit(cfg, "v")
	if err != nil {
		t.Fatal(err)
	}
	if err := write(); err != nil {
		t.Fatal(err)
	}
	if unit, err := os.ReadFile(path); err != nil || !strings.Contains(string(unit), `"-udp" "`+own+`:53"`) || !strings.Contains(string(unit), `"-domain" "v.example.net"`) {
		t.Errorf("%s, %v", unit, err)
	}
}

// If the address is gone and the server has another one of its own, the tunnel
// moves there, as with a start, and dnstm says so.
func TestPlanUnitMoves(t *testing.T) {
	own, err := network.GetExternalIP()
	if err != nil {
		t.Skip("only a loopback address here")
	}
	testutil.FakeServer(t, nil, nil)
	t.Setenv("DNSTM_VAYDNS_SERVER_PATH", "/bin/true")
	defer func(old func() bool) { onlyOtherAddress = old }(onlyOtherAddress)
	onlyOtherAddress = func() bool { return false }
	var said []string
	defer notice.SetWarner(func(s string) { said = append(said, s) })()
	cfg := &config.Config{
		Route:    config.RouteConfig{Mode: "single", Active: "v"},
		Backends: []config.BackendConfig{{Tag: "web", Type: config.BackendCustom, Address: "127.0.0.1:80"}},
		Tunnels:  []config.TunnelConfig{{Tag: "v", Transport: config.TransportVayDNS, Backend: "web", Domain: "v.example.com", Port: 5310, VayDNS: &config.VayDNSConfig{PrivateKey: "/k"}}},
	}
	if err := os.WriteFile(service.GetServicePath("dnstm-v"), []byte("[Service]\nExecStart=\"/x\" \"-udp\" \"203.0.113.7:53\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	write, err := PlanUnit(cfg, "v")
	if err != nil {
		t.Fatal(err)
	}
	if err := write(); err != nil {
		t.Fatal(err)
	}
	if now, _ := boundAddress("v"); now.String() != own || len(said) != 1 || said[0] != "the address 203.0.113.7 is no longer on this server; tunnel 'v' now uses "+own {
		t.Errorf("%s, %q", now, said)
	}
}

// While the server's address is gone, a change of the settings does not take the
// tunnel to that of a bridge, as a start does not.
func TestPlanUnitAddressGone(t *testing.T) {
	defer func(old func() bool) { onlyOtherAddress = old }(onlyOtherAddress)
	onlyOtherAddress = func() bool { return true }
	cfg := &config.Config{
		Route:    config.RouteConfig{Mode: "single", Active: "v"},
		Backends: []config.BackendConfig{{Tag: "web", Type: config.BackendCustom, Address: "127.0.0.1:80"}},
		Tunnels:  []config.TunnelConfig{{Tag: "v", Transport: config.TransportVayDNS, Backend: "web", Domain: "v.example.com", Port: 5310, VayDNS: &config.VayDNSConfig{PrivateKey: "/k"}}},
	}
	for name, unit := range map[string]string{"gone": "[Service]\nExecStart=\"/x\" \"-udp\" \"203.0.113.7:53\"\n", "no unit": ""} {
		testutil.FakeServer(t, nil, nil)
		path := service.GetServicePath("dnstm-v")
		if unit != "" {
			if err := os.WriteFile(path, []byte(unit), 0644); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := PlanUnit(cfg, "v"); err == nil || !strings.Contains(err.Error(), "this server has no address now that is public or on the default route") {
			t.Errorf("%s: %v", name, err)
		}
		if now, _ := os.ReadFile(path); string(now) != unit {
			t.Errorf("%s: %s", name, now)
		}
	}
}

// The DNS records lead to where the queries have to arrive.
func TestQueryAddress(t *testing.T) {
	outside, _ := network.GetExternalIP()
	for name, tt := range map[string]struct{ mode, unit, listen, want string }{
		"single":                 {"single", "203.0.113.7:53", "203.0.113.9:53", "203.0.113.7"},
		"single, not active":     {"single", "127.0.0.1:5310", "203.0.113.9:53", outside},
		"multi":                  {"multi", "127.0.0.1:5310", "0.0.0.0:53", outside},
		"multi, one address":     {"multi", "127.0.0.1:5310", "203.0.113.9:53", "203.0.113.9"},
		"multi, all addresses":   {"multi", "127.0.0.1:5310", "[::]:53", outside},
		"multi, behind a switch": {"multi", "127.0.0.1:5310", "127.0.0.1:5353", outside},
		"multi, not set":         {"multi", "127.0.0.1:5310", "", outside},
	} {
		testutil.FakeServer(t, nil, nil)
		if err := os.WriteFile(service.GetServicePath("dnstm-v"), []byte("[Service]\nExecStart=\"/x\" \"-udp\" \""+tt.unit+"\"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		cfg := &config.Config{Route: config.RouteConfig{Mode: tt.mode, Active: "v"}, Listen: config.ListenConfig{Address: tt.listen}}
		if got := QueryAddress(cfg, "v"); got != tt.want {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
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
