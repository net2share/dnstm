package updater

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/golden"
)

// TestManifestFormat pins the layout of versions.json, which go-corelib
// writes.
func TestManifestFormat(t *testing.T) {
	m := NewManifest()
	for _, b := range []binary.BinaryType{
		binary.BinaryDNSTTServer, binary.BinarySlipstreamServer, binary.BinarySSServer,
		binary.BinarySSHTunUser, binary.BinaryVayDNSServer,
	} {
		m.SetVersion(string(b), "v1.2.3")
	}
	path := filepath.Join(t.TempDir(), VersionManifestFile)
	if err := m.m.Save(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// RFC 3339, the only part that varies.
	now := regexp.MustCompile(`"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:\d\d)"`)
	golden.Check(t, "versions.json", now.ReplaceAllString(string(data), `"TIME"`))
}
