package socks

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCgroupMemoryMax(t *testing.T) {
	root := t.TempDir()
	unit := filepath.Join(root, "system.slice", "dnstm-socks.service")
	os.MkdirAll(unit, 0755)
	self := filepath.Join(t.TempDir(), "cgroup")
	os.WriteFile(self, []byte("0::/system.slice/dnstm-socks.service\n"), 0644)

	if got := cgroupMemoryMax(root, self); got != ^uint64(0) {
		t.Errorf("no limits: %d", got)
	}
	os.WriteFile(filepath.Join(unit, "memory.max"), []byte("max\n"), 0644)
	os.WriteFile(filepath.Join(root, "system.slice", "memory.max"), []byte("536870912\n"), 0644)
	if got := cgroupMemoryMax(root, self); got != 512<<20 {
		t.Errorf("a parent's limit: %d, want %d", got, 512<<20)
	}
}
