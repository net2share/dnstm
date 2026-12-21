package socks

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// DefaultMaxConns is the connection cap for the memory this proxy may use:
// about a quarter of it at 64 KiB per relay (buffers and goroutines), from
// 512 to 8192 connections.
func DefaultMaxConns() int {
	n := memoryLimit() / 4 / (64 << 10)
	return int(min(max(n, 512), 8192))
}

// memoryLimit is the server's memory, or the cgroup's limit if lower (a
// container, or a memory limit on the unit).
func memoryLimit() uint64 {
	var si syscall.Sysinfo_t
	limit := uint64(8 << 30)
	if err := syscall.Sysinfo(&si); err == nil {
		limit = uint64(si.Totalram) * uint64(si.Unit)
	}
	return min(limit, cgroupMemoryMax("/sys/fs/cgroup", "/proc/self/cgroup"))
}

// cgroupMemoryMax returns the lowest memory.max (cgroup v2) on the path from
// this process's cgroup to the root, or the largest uint64 if none is set.
func cgroupMemoryMax(root, selfCgroup string) uint64 {
	limit := ^uint64(0)
	data, err := os.ReadFile(selfCgroup)
	if err != nil {
		return limit
	}
	path, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "0::")
	if !ok {
		return limit
	}
	for dir := filepath.Join(root, path); ; dir = filepath.Dir(dir) {
		if b, err := os.ReadFile(filepath.Join(dir, "memory.max")); err == nil {
			if v, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64); err == nil {
				limit = min(limit, v)
			}
		}
		if dir == root || len(dir) <= len(root) {
			return limit
		}
	}
}
