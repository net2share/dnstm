package dnsrouter

import (
	"encoding/binary"
	"net"
	"syscall"
	"testing"
)

func TestIsPortClosed(t *testing.T) {
	message := func(sender net.IP, errno syscall.Errno, origin byte) []byte {
		oob := make([]byte, syscall.CmsgSpace(32))
		size := oob[:syscall.CmsgLen(0)-8]
		if len(size) == 8 {
			binary.NativeEndian.PutUint64(size, uint64(syscall.CmsgLen(32)))
		} else {
			binary.NativeEndian.PutUint32(size, uint32(syscall.CmsgLen(32)))
		}
		binary.NativeEndian.PutUint32(oob[len(size):], syscall.IPPROTO_IP)
		binary.NativeEndian.PutUint32(oob[len(size)+4:], syscall.IP_RECVERR)
		data := oob[syscall.CmsgLen(0):]
		binary.NativeEndian.PutUint32(data, uint32(errno))
		data[4] = origin
		copy(data[20:], sender.To4())
		return oob
	}
	for _, tt := range []struct {
		name string
		oob  []byte
		want bool
	}{
		{"closed port", message(net.IPv4(127, 0, 0, 1), syscall.ECONNREFUSED, 2), true},
		{"another sender", message(net.IPv4(192, 0, 2, 2), syscall.ECONNREFUSED, 2), false},
		{"another error", message(net.IPv4(127, 0, 0, 1), syscall.EMSGSIZE, 2), false},
		{"not from ICMP", message(net.IPv4(127, 0, 0, 1), syscall.ECONNREFUSED, 1), false},
		{"nothing", nil, false},
	} {
		if got := isPortClosed(tt.oob); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}
