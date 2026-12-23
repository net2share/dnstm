package handlers

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/transport"
)

func TestGeneratedTunnelFilesSkipsLinks(t *testing.T) {
	prev := config.TunnelsDir
	t.Cleanup(func() { config.TunnelsDir = prev })
	root := t.TempDir()
	config.TunnelsDir = filepath.Join(root, "tunnels")
	outside := filepath.Join(root, "app")
	for _, dir := range []string{outside, filepath.Join(config.TunnelsDir, "good"), filepath.Join(config.TunnelsDir, "linked-file")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	good := filepath.Join(config.TunnelsDir, "good", transport.GeneratedConfigFile)
	theirs := filepath.Join(outside, transport.GeneratedConfigFile)
	linked := filepath.Join(config.TunnelsDir, "linked-file", transport.GeneratedConfigFile)
	for _, f := range []string{good, theirs} {
		if err := os.WriteFile(f, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{linked: theirs, filepath.Join(config.TunnelsDir, "linked-dir"): outside} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}

	files, err := generatedTunnelFiles(nil)
	if err != nil || !slices.Equal(files, []string{good, linked}) {
		t.Errorf("got %v, %v; want %s and %s", files, err, good, linked)
	}
	moved := filepath.Join(config.TunnelsDir, "linked-dir", transport.GeneratedConfigFile)
	if files, _ = generatedTunnelFiles([]string{"linked-dir"}); !slices.Contains(files, moved) {
		t.Errorf("a configured tunnel's linked directory is missing: %v", files)
	}
	if st, err := readFileState(good); err != nil || string(st.content) != "x" || st.mode != 0600 {
		t.Errorf("readFileState = %v, %v", st, err)
	}
	if st, err := readFileState(linked); err != nil || st.link != theirs || st.content != nil {
		t.Errorf("readFileState of a link = %v, %v", st, err)
	}
}
