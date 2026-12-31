package dnsrouter

import (
	"net"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Nothing from other hosts reaches the socket.
func TestBoundToLoopback(t *testing.T) {
	needSources(t)
	conn, err := listenOn(loopback)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	raw, err := conn.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var device string
	raw.Control(func(fd uintptr) { device, err = unix.GetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE) })
	if err != nil || device != "lo" {
		t.Errorf("bound to %q, %v", device, err)
	}
}

// A resolver that connects again and again must not run out of ports.
func TestDialChoosesPortLate(t *testing.T) {
	needSources(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conn, err := dialFrom(checkedSource, ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	raw, err := conn.(*net.TCPConn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var late int
	raw.Control(func(fd uintptr) {
		late, err = unix.GetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BIND_ADDRESS_NO_PORT)
	})
	if err != nil || late != 1 {
		t.Errorf("IP_BIND_ADDRESS_NO_PORT = %d, %v, want 1", late, err)
	}
}
