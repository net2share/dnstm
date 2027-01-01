package dnsrouter

import (
	"context"
	"net"
	"net/netip"
	"syscall"

	"golang.org/x/sys/unix"
)

// listenOn returns a socket that can ask from any address of an interface. It is
// bound to none, but to the interface: otherwise packets and ICMP errors from
// other hosts would reach it. Before Linux 5.7, the router may not do that.
func listenOn(device string) (*net.UDPConn, error) {
	config := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) (err error) {
		if e := raw.Control(func(fd uintptr) { err = unix.BindToDevice(int(fd), device) }); e != nil {
			return e
		}
		return err
	}}
	conn, err := config.ListenPacket(context.Background(), "udp4", ":0")
	if err != nil {
		return nil, err
	}
	return conn.(*net.UDPConn), nil
}

// sendFrom returns the control message that sends a packet from an address.
func sendFrom(from netip.Addr) []byte {
	return unix.PktInfo4(&unix.Inet4Pktinfo{Spec_dst: from.As4()})
}

// choosePortLate makes the kernel choose the local port of a connection only
// when it knows the other end. Otherwise the ports of ended connections stay
// taken for a minute, and a resolver that connects very often runs out.
func choosePortLate(_, _ string, raw syscall.RawConn) error {
	return raw.Control(func(fd uintptr) {
		unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BIND_ADDRESS_NO_PORT, 1) // if that is refused, it works as well
	})
}
