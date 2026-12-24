package proxy

import "github.com/net2share/dnstm/internal/seams"

// FindPortHook, set by tests, replaces FindAvailablePort.
var FindPortHook func() (int, error)

func init() {
	seams.Paths(&microsocksBinary)
	for i := range socketTables {
		seams.Paths(&socketTables[i])
	}
}
