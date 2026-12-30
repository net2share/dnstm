//go:build !linux

package dnsrouter

import "net"

func keepReturned(*net.UDPConn) {}

func forReturned(*net.UDPConn, []byte, func([]byte)) {}
