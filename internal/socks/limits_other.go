//go:build !linux

package socks

// DefaultMaxConns is the connection cap when memory cannot be read.
func DefaultMaxConns() int { return 2048 }
