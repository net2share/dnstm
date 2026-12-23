package installer

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/net2share/dnstm/internal/network"
	"github.com/net2share/dnstm/internal/updater"
)

func TestRemoveConfig(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dnstm")
	if err := os.MkdirAll(filepath.Join(dir, "tunnels", "a"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"config.json", updater.VersionManifestFile, network.FirewalldMarksFile} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := removeConfig(dir, true); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 2 {
		t.Errorf("left %v, want the two records", left)
	}
	for _, keep := range []bool{false, true, false} { // also when it is gone
		if err := removeConfig(dir, keep); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Error("the directory is still there")
		}
	}
}
