package proxy

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
)

// socketTables list the TCP sockets of every user, readable by any user.
var socketTables = []string{"/proc/net/tcp", "/proc/net/tcp6"}

// WaitListening waits until a process of user uid listens on addr, for at
// most timeout. It fails at once if another user's process does. Connecting
// to addr would not tell the proxy from another program: any SOCKS proxy may
// accept its login.
func WaitListening(addr netip.AddrPort, uid int, timeout time.Duration) error {
	addr = netip.AddrPortFrom(addr.Addr().Unmap(), addr.Port())
	for deadline := time.Now().Add(timeout); ; time.Sleep(100 * time.Millisecond) {
		owner, found, err := listenerOwner(addr)
		if err != nil {
			return err
		}
		if found && owner == uid {
			return nil
		}
		if found {
			return fmt.Errorf("a program of user %d listens on %s, not the SOCKS proxy", owner, addr)
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("the SOCKS proxy does not listen on %s", addr)
		}
	}
}

// PortInUse reports whether a program listens where the proxy would: on
// address, or on every address of its port.
func PortInUse(address string) bool {
	addr, err := netip.ParseAddrPort(address)
	if err != nil {
		return false
	}
	for _, ip := range []netip.Addr{addr.Addr().Unmap(), netip.IPv4Unspecified(), netip.IPv6Unspecified()} {
		if _, found, err := listenerOwner(netip.AddrPortFrom(ip, addr.Port())); err == nil && found {
			return true
		}
	}
	return false
}

// listenerOwner returns the user ID of the socket listening on exactly addr.
func listenerOwner(addr netip.AddrPort) (uid int, found bool, err error) {
	for _, table := range socketTables {
		data, err := os.ReadFile(table)
		if errors.Is(err, fs.ErrNotExist) { // no IPv6
			continue
		}
		if err != nil {
			return 0, false, err
		}
		if uid, found = findListener(string(data), addr); found {
			return uid, true, nil
		}
	}
	return 0, false, nil
}

// findListener looks up addr in a /proc/net/tcp table (see proc_net_tcp in
// the kernel's documentation).
func findListener(table string, addr netip.AddrPort) (uid int, found bool) {
	const stateListen = "0A"
	for line := range strings.Lines(table) {
		f := strings.Fields(line)
		if len(f) < 8 || f[3] != stateListen {
			continue
		}
		if local, ok := parseSocketAddr(f[1]); !ok || local != addr {
			continue
		}
		if uid, err := strconv.Atoi(f[7]); err == nil {
			return uid, true
		}
	}
	return 0, false
}

// parseSocketAddr parses "0100007F:1F90". The address is printed as 32-bit
// words in the machine's byte order, the port as a number.
func parseSocketAddr(s string) (netip.AddrPort, bool) {
	host, port, ok := strings.Cut(s, ":")
	raw, err := hex.DecodeString(host)
	p, portErr := strconv.ParseUint(port, 16, 16)
	if !ok || err != nil || portErr != nil || len(raw)%4 != 0 {
		return netip.AddrPort{}, false
	}
	for i := 0; i < len(raw); i += 4 {
		binary.NativeEndian.PutUint32(raw[i:], binary.BigEndian.Uint32(raw[i:]))
	}
	ip, ok := netip.AddrFromSlice(raw)
	return netip.AddrPortFrom(ip.Unmap(), uint16(p)), ok
}
