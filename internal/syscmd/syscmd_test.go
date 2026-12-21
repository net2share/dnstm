package syscmd

import (
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func TestCommandRunsInOwnProcessGroup(t *testing.T) {
	out, err := Command("sh", "-c", "ps -o pgid= -p $$").Output()
	if err != nil {
		t.Skipf("ps unavailable: %v", err)
	}
	child, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("parse pgid %q: %v", out, err)
	}
	own, err := syscall.Getpgid(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if child == own {
		t.Errorf("child shares dnstm's process group %d", own)
	}
}
