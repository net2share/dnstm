package router

import (
	"github.com/net2share/dnstm/internal/config"
)

// ConfigDir is the dnstm configuration directory.
const ConfigDir = config.ConfigDir

// Load reads the configuration from disk.
func Load() (*config.Config, error) {
	return config.Load()
}
