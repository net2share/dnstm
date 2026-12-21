package proxy

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/net2share/dnstm/internal/service"
)

// microsocks served the socks backend before the built-in proxy. These
// remove it from servers set up by older versions of dnstm.
const (
	microsocksService = "microsocks"
	microsocksBinary  = "/usr/local/bin/microsocks"
)

// MicrosocksInstalled reports whether the microsocks unit exists.
func MicrosocksInstalled() bool {
	return service.IsServiceInstalled(microsocksService)
}

// MicrosocksRunning reports whether microsocks is running or starting.
func MicrosocksRunning() bool {
	return service.IsServiceRunning(microsocksService)
}

// RemoveMicrosocks stops and removes the microsocks unit and binary, if
// present.
func RemoveMicrosocks() error {
	if MicrosocksInstalled() {
		if MicrosocksRunning() {
			if err := service.StopService(microsocksService); err != nil {
				return fmt.Errorf("failed to stop microsocks: %w", err)
			}
		}
		if err := service.RemoveService(microsocksService); err != nil {
			return fmt.Errorf("failed to remove the microsocks service: %w", err)
		}
	}
	if err := os.Remove(microsocksBinary); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("failed to remove %s: %w", microsocksBinary, err)
	}
	return nil
}
