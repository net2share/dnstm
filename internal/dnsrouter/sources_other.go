//go:build !linux

package dnsrouter

import (
	"errors"
	"net"
	"net/netip"
	"syscall"
)

func listenOn(string) (*net.UDPConn, error) { return nil, errors.ErrUnsupported }

func sendFrom(netip.Addr) []byte { return nil }

func choosePortLate(_, _ string, _ syscall.RawConn) error { return nil }
