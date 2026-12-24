// Package golden compares what dnstm writes on a server with files in
// testdata. Existing servers, and the tool that migrates them to the next
// major version, read these formats: a change here must be on purpose.
package golden

import (
	"os"
	"path/filepath"
	"testing"
)

// Check compares got with testdata/<name>. With UPDATE_GOLDEN=1 it writes the
// file instead.
func Check(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s changed. Existing servers and the 1.x migration tool read this format. If you meant it, update the file in the same PR: see \"Server formats\" in docs/TESTING.md.\n--- got\n%s\n--- want\n%s", path, got, want)
	}
}
