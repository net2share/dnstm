package transport

import (
	"github.com/net2share/dnstm/internal/binary"
)

// IsInstalled checks if all required transport binaries are installed.
func IsInstalled() bool {
	return len(GetMissingBinaries()) == 0
}

// GetMissingBinaries returns the required transport binaries that are not
// installed.
func GetMissingBinaries() []string {
	mgr := binary.NewDefaultManager()
	var missing []string
	for _, bin := range RequiredBinaries() {
		if _, err := mgr.GetPath(bin); err != nil {
			missing = append(missing, string(bin))
		}
	}
	return missing
}
