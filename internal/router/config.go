package router

import (
	"github.com/net2share/dnstm/internal/config"
)

// Load reads the configuration from disk.
func Load() (*config.Config, error) {
	return config.Load()
}
