package socks

import "syscall"

// DefaultMaxConns is the connection cap for this server's memory: about a
// quarter of it at 64 KiB per relay (buffers and goroutines), from 512 to
// 8192 connections.
func DefaultMaxConns() int {
	var si syscall.Sysinfo_t
	if err := syscall.Sysinfo(&si); err != nil {
		return 2048
	}
	n := uint64(si.Totalram) * uint64(si.Unit) / 4 / (64 << 10)
	return int(min(max(n, 512), 8192))
}
