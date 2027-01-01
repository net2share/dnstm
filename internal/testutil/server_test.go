package testutil

import (
	"path/filepath"
	"testing"

	"github.com/net2share/dnstm/internal/config"
)

// A test must never reach the folders of an installed dnstm.
func TestFakeServerHasItsOwnFolders(t *testing.T) {
	dir, tunnels := config.ConfigDir, config.TunnelsDir
	t.Run("fake", func(t *testing.T) {
		FakeServer(t, nil, nil)
		if config.ConfigDir == dir || config.TunnelsDir != filepath.Join(config.ConfigDir, "tunnels") {
			t.Errorf("config in %s, tunnels in %s", config.ConfigDir, config.TunnelsDir)
		}
	})
	if config.ConfigDir != dir || config.TunnelsDir != tunnels {
		t.Errorf("afterwards: %s, %s", config.ConfigDir, config.TunnelsDir)
	}
}
