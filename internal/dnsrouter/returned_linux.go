package dnsrouter

import (
	"encoding/binary"
	"net"
	"net/netip"
	"syscall"
)

// While no program listens on a tunnel's port, the kernel gives each query
// back, with ICMP "port unreachable". That tells a tunnel that is down from
// one that ignores a query it cannot decode, however many of those a stranger
// sends.

// keepReturned makes the kernel keep the queries that come back to conn.
func keepReturned(conn *net.UDPConn) {
	if raw, err := conn.SyscallConn(); err == nil {
		raw.Control(func(fd uintptr) {
			syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_RECVERR, 1)
		})
	}
}

// forReturned calls f with each query that came back to conn since the last
// call. buf holds them.
func forReturned(conn *net.UDPConn, buf []byte, f func(query []byte)) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return
	}
	oob, query := buf[:128], buf[128:]
	raw.Control(func(fd uintptr) {
		for {
			n, oobn, _, _, err := syscall.Recvmsg(int(fd), query, oob, syscall.MSG_ERRQUEUE|syscall.MSG_DONTWAIT)
			if err != nil {
				return
			}
			if isPortClosed(oob[:oobn]) {
				f(query[:n])
			}
		}
	})
}

// isPortClosed reports whether the kernel's message is "port unreachable" from
// a loopback address. No other network can send one from there.
func isPortClosed(oob []byte) bool {
	msgs, err := syscall.ParseSocketControlMessage(oob)
	if err != nil {
		return false
	}
	for _, m := range msgs {
		// struct sock_extended_err, then the sender as struct sockaddr_in
		if m.Header.Level == syscall.IPPROTO_IP && m.Header.Type == syscall.IP_RECVERR && len(m.Data) >= 24 {
			const originICMP = 2
			sender, _ := netip.AddrFromSlice(m.Data[20:24])
			return syscall.Errno(binary.NativeEndian.Uint32(m.Data)) == syscall.ECONNREFUSED && m.Data[4] == originICMP && sender.IsLoopback()
		}
	}
	return false
}
