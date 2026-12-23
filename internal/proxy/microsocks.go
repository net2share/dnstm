package proxy

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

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

// MicrosocksEnabled reports whether microsocks starts at boot.
func MicrosocksEnabled() bool {
	return service.IsServiceEnabled(microsocksService)
}

// StopMicrosocks stops microsocks.
func StopMicrosocks() error {
	if err := service.StopService(microsocksService); err != nil {
		return fmt.Errorf("failed to stop microsocks: %w", err)
	}
	return nil
}

// StartMicrosocks starts microsocks again.
func StartMicrosocks() error {
	return service.StartService(microsocksService)
}

// microsocksDescription is the unit's description as older versions wrote it.
const microsocksDescription = "Microsocks SOCKS5 Proxy"

// MicrosocksIsOurs reports whether the microsocks unit is the one an older
// version of dnstm set up, not the admin's own.
func MicrosocksIsOurs() bool {
	data, err := os.ReadFile(service.GetServicePath(microsocksService))
	return err == nil && slices.Contains(strings.Split(string(data), "\n"), "Description="+microsocksDescription)
}

// RemoveMicrosocks stops and removes the microsocks unit and binary, if
// present.
func RemoveMicrosocks() error {
	if MicrosocksInstalled() {
		if MicrosocksRunning() {
			if err := StopMicrosocks(); err != nil {
				return err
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
