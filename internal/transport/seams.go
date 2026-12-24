package transport

import "github.com/net2share/dnstm/internal/seams"

// The manager remembers the directory it was made for.
func init() { seams.OnRoot(func(string) { binManager = nil }) }
