package testutil

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/service"
)

// TestEnv provides a test environment with isolated config and mock services.
type TestEnv struct {
	T           *testing.T
	ConfigDir   string
	BinDir      string
	MockSystemd *service.MockSystemdManager

	cleanup []func()
}

// NewTestEnv creates a new isolated test environment.
func NewTestEnv(t *testing.T) *TestEnv {
	t.Helper()

	// Create temp directories
	tmpDir := t.TempDir()
	configDir := filepath.Join(tmpDir, "config")
	binDir := filepath.Join(tmpDir, "bin")
	stateDir := filepath.Join(tmpDir, "state")

	for _, dir := range []string{configDir, binDir, stateDir} {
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

	// Create mock systemd manager
	mockSystemd := service.NewMockSystemdManager(stateDir)

	env := &TestEnv{
		T:           t,
		ConfigDir:   configDir,
		BinDir:      binDir,
		MockSystemd: mockSystemd,
		cleanup:     []func(){},
	}

	// Set the default manager to our mock
	service.SetDefaultManager(mockSystemd)

	// Register cleanup with testing framework
	t.Cleanup(func() {
		service.ResetDefaultManager()
		for _, fn := range env.cleanup {
			fn()
		}
	})

	return env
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
