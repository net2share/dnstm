package config

import (
	"path/filepath"

	"github.com/net2share/dnstm/internal/seams"
)

// PortFreeHook, set by tests, replaces IsPortFree.
var PortFreeHook func(port int) bool

func init() {
	seams.Paths(&ConfigDir, &TunnelsDir, &LockPath)
	for t, info := range BackendTypeRegistry {
		if real := info.Binary; real != "" {
			seams.OnRoot(func(root string) {
				info.Binary = filepath.Join(root, real)
				BackendTypeRegistry[t] = info
			})
		}
	}
}
