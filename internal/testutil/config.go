package testutil

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/net2share/dnstm/internal/config"
)

// TestEnv provides a test environment with an isolated config directory.
type TestEnv struct {
	T         *testing.T
	ConfigDir string
}

// NewTestEnv creates a new isolated test environment.
func NewTestEnv(t *testing.T) *TestEnv {
	t.Helper()

	// Create temp directories
	tmpDir := t.TempDir()
	configDir := filepath.Join(tmpDir, "config")
	for _, dir := range []string{configDir} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatalf("failed to create dir %s: %v", dir, err)
		}
	}

	// Create subdirectories that config expects
	for _, subdir := range []string{"tunnels"} {
		if err := os.MkdirAll(filepath.Join(configDir, subdir), 0755); err != nil {
			t.Fatalf("failed to create subdir %s: %v", subdir, err)
		}
	}

	return &TestEnv{T: t, ConfigDir: configDir}
}

// WriteConfig writes a config to the test environment's config directory.
func (e *TestEnv) WriteConfig(cfg *config.Config) error {
	e.T.Helper()
	return cfg.SaveToPath(filepath.Join(e.ConfigDir, "config.json"))
}

// ReadConfig reads the config from the test environment's config directory.
func (e *TestEnv) ReadConfig() (*config.Config, error) {
	e.T.Helper()
	return config.LoadFromPath(filepath.Join(e.ConfigDir, "config.json"))
}
