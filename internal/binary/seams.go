package binary

import (
	"fmt"

	"github.com/net2share/dnstm/internal/seams"
)

// fakeRoot is set while a test runs on a root of its own: the binaries are
// the ones in its DefaultInstallDir, and nothing is downloaded.
var fakeRoot bool

// DownloadHook, set by tests, replaces downloads on a test's own root. It
// puts the binary at InstalledPath.
var DownloadHook func(binType BinaryType, version string) error

func fakeDownload(binType BinaryType, version string) error {
	if DownloadHook == nil {
		return fmt.Errorf("test: no DownloadHook for %s %s", binType, version)
	}
	return DownloadHook(binType, version)
}

func init() {
	seams.Paths(&DefaultInstallDir, &DnstmPath)
	seams.OnRoot(func(root string) { fakeRoot = root != "/" })
}
