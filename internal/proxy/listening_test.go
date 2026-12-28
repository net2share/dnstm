package proxy

import (
	"net"
	"net/netip"
	"os"
	"runtime"
	"strconv"
	"testing"
	"time"
)

func TestFindListener(t *testing.T) {
	if runtime.GOARCH == "s390x" {
		t.Skip("the table is from a little-endian machine")
	}
	const table = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:8BED 00000000:0000 0A 00000000:00000000 00:00000000 00000000   998        0 1 1
   1: 00000000:0050 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 2 1
   2: 0100007F:1F90 0100007F:9C40 01 00000000:00000000 00:00000000 00000000   998        0 3 1
   0: 00000000000000000000000001000000:8BEE 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000   997        0 4 1
`
	for addr, want := range map[string]int{
		"127.0.0.1:35821": 998,
		"[::1]:35822":     997,
		"127.0.0.1:80":    -1, // a listener on every address is not the proxy's
		"127.0.0.1:8080":  -1, // a connection, not a listener
		"127.0.0.1:35822": -1,
	} {
		uid, found := findListener(table, netip.MustParseAddrPort(addr))
		if !found {
			uid = -1
		}
		if uid != want {
			t.Errorf("%s: uid %d, want %d", addr, uid, want)
		}
	}
}

func TestWaitListening(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs /proc/net/tcp")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := netip.MustParseAddrPort(ln.Addr().String())
	if err := WaitListening(addr, os.Getuid(), 0); err != nil {
		t.Errorf("own listener: %v", err)
	}
	mapped := netip.AddrPortFrom(netip.AddrFrom16(addr.Addr().As16()), addr.Port())
	if err := WaitListening(mapped, os.Getuid(), 0); err != nil {
		t.Errorf("own listener as an IPv4-mapped address: %v", err)
	}
	start := time.Now()
	if err := WaitListening(addr, os.Getuid()+1, 5*time.Second); err == nil || time.Since(start) > time.Second {
		t.Errorf("another user's listener: %v after %v", err, time.Since(start))
	}
	ln.Close()
	if err := WaitListening(addr, os.Getuid(), 0); err == nil {
		t.Error("closed listener accepted")
	}

	// One that comes up while waiting.
	go func() {
		time.Sleep(150 * time.Millisecond)
		if l, err := net.Listen("tcp", addr.String()); err == nil {
			time.Sleep(3 * time.Second)
			l.Close()
		}
	}()
	if err := WaitListening(addr, os.Getuid(), 3*time.Second); err != nil {
		t.Errorf("late listener: %v", err)
	}
}

func TestPortInUse(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs /proc/net/tcp")
	}
	for listen, network := range map[string]string{"127.0.0.1:0": "tcp4", "0.0.0.0:0": "tcp4", "[::]:0": "tcp"} {
		l, err := net.Listen(network, listen)
		if err != nil {
			t.Logf("%s: %v", listen, err) // no IPv6
			continue
		}
		address := net.JoinHostPort("127.0.0.1", strconv.Itoa(l.Addr().(*net.TCPAddr).Port))
		if !PortInUse(address) {
			t.Errorf("a program on %s is not found", listen)
		}
		_ = l.Close()
		if PortInUse(address) {
			t.Errorf("%s is found after its end", listen)
		}
	}
	if PortInUse("nonsense") {
		t.Error("nonsense is in use")
	}
}
