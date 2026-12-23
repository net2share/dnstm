package version

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

// Update offers releases of Major, so it must be the released one.
func TestMajorMatchesRelease(t *testing.T) {
	data, err := os.ReadFile("../../.release-please-manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]string
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(manifest["."], fmt.Sprintf("%d.", Major)) {
		t.Errorf("Major is %d, but the release is %s", Major, manifest["."])
	}
}
