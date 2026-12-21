package integration

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/service"
)

// TestEnv provides an isolated environment for integration tests.
type TestEnv struct {
	T           *testing.T
	ConfigDir   string
	MockSystemd *service.MockSystemdManager
	OriginalDir string
	Cleanup     []func()
}

// NewTestEnv creates a new test environment.
func NewTestEnv(t *testing.T) *TestEnv {
	t.Helper()

	// Create temp directories
	tmpDir := t.TempDir()
	configDir := filepath.Join(tmpDir, "dnstm")

	for _, subdir := range []string{"", "tunnels"} {
		if err := os.MkdirAll(filepath.Join(configDir, subdir), 0755); err != nil {
			t.Fatalf("failed to create dir: %v", err)
		}
	}

	stateDir := filepath.Join(tmpDir, "state")
	if err := os.MkdirAll(stateDir, 0755); err != nil {
		t.Fatalf("failed to create state dir: %v", err)
	}

	// Create mock systemd manager
	mockSystemd := service.NewMockSystemdManager(stateDir)
	service.SetDefaultManager(mockSystemd)

	env := &TestEnv{
		T:           t,
		ConfigDir:   configDir,
		MockSystemd: mockSystemd,
		Cleanup:     []func(){},
	}

	// Register cleanup
	t.Cleanup(func() {
		service.ResetDefaultManager()
		for _, fn := range env.Cleanup {
			fn()
		}
	})

	return env
}

// WriteConfig writes a config to the test environment.
func (e *TestEnv) WriteConfig(cfg *config.Config) error {
	return cfg.SaveToPath(filepath.Join(e.ConfigDir, "config.json"))
}

// ReadConfig reads the config from the test environment.
func (e *TestEnv) ReadConfig() (*config.Config, error) {
	return config.LoadFromPath(filepath.Join(e.ConfigDir, "config.json"))
}

// DefaultConfig returns a minimal valid config for testing.
func (e *TestEnv) DefaultConfig() *config.Config {
	return &config.Config{
		Listen: config.ListenConfig{
			Address: "127.0.0.1:5353",
		},
		Proxy: config.ProxyConfig{
			Port: 1080,
		},
		Route: config.RouteConfig{
			Mode: "single",
		},
		Backends: []config.BackendConfig{
			{Tag: "socks", Type: config.BackendSOCKS, Address: "127.0.0.1:1080"},
			{Tag: "ssh", Type: config.BackendSSH, Address: "127.0.0.1:22"},
		},
		Tunnels: []config.TunnelConfig{},
	}
}

// ConfigWithTunnel returns a config with a sample tunnel.
func (e *TestEnv) ConfigWithTunnel() *config.Config {
	cfg := e.DefaultConfig()
	cfg.Tunnels = append(cfg.Tunnels, config.TunnelConfig{
		Tag:       "test-tunnel",
		Transport: config.TransportSlipstream,
		Backend:   "socks",
		Domain:    "test.example.com",
		Port:      5310,
		Enabled:   boolPtr(true),
	})
	cfg.Route.Active = "test-tunnel"
	return cfg
}

func boolPtr(b bool) *bool {
	return &b
}
