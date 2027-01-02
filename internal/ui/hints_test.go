package ui

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/net2share/go-corelib/tui"
)

func TestMenuText(t *testing.T) {
	for text, want := range map[string]string{
		"Run 'dnstm install' first":                                    "Run Install in the main menu first",
		"Use 'dnstm router switch -t home' to activate it":             "Use Router → Switch Active to activate it",
		"Use 'dnstm router mode single' to switch modes first":         "Use Router → Mode to switch modes first",
		"run 'dnstm tunnel start -t a'; 'dnstm tunnel share -t a' too": "run Tunnels → a → Start; Tunnels → a → Share too",
		"Start one with 'dnstm tunnel start -t <tag>'":                 "Start one with Tunnels → the tunnel → Start",
		"Use 'dnstm router mode multi'":                                "Use Router → Mode",
		"'dnstm reverse share -t home'; 'dnstm reverse list'":          "Reverse tunnels → home → Share; Reverse tunnels",
		"'dnstm reverse start -t a', 'dnstm reverse remove -t a'":      "Reverse tunnels → a → Start, Reverse tunnels → a → Remove",
		"the server does: 'dnstm reverse share -t <tag>' there":        "the server does: Reverse tunnels → its name → Share there",
		"run 'dnstm reverse remove -t a --force' again":                "run Reverse tunnels → a → Remove again",
		"for example 'dnstm backend auth'":                             "for example Backends → the backend → Authentication",
		"'dnstm tunnel domain add -t a -d t.example.net --first'":      "Tunnels → a → Domains → t.example.net → Make it the first",
		"run 'dnstm uninstall --force' again":                          "run 'dnstm uninstall --force' again",
		"backend 'dnstm  ': invalid tag":                               "backend 'dnstm  ': invalid tag",
		"tunnel 'dnstm' not found":                                     "tunnel 'dnstm' not found",
	} {
		if got := MenuText(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

func TestMessageNamesMenu(t *testing.T) {
	defer func(old func(tui.AppMessage) error) { message = old }(message)
	var shown string
	message = func(m tui.AppMessage) error { shown = m.Message; return nil }
	if err := ShowMessage(tui.AppMessage{Message: "Run 'dnstm install' first"}); err != nil || strings.Contains(shown, "'") {
		t.Errorf("shown: %q, %v", shown, err)
	}
}

// Each command that a message names is in the menu, or known not to be.
func TestCommandsInMenu(t *testing.T) {
	notInMenu := []string{"config load <file>", "config validate <file>", "install --force", "tunnel add --help", "uninstall --force"}
	found := 0
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, "ui/hints.go") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		code := regexp.MustCompile(`(?m)^\s*//.*$`).ReplaceAllString(string(src), "")
		for _, m := range command.FindAllStringSubmatch(code, -1) {
			found++
			if MenuText(m[0]) == m[0] && !slices.Contains(notInMenu, m[1]) {
				t.Errorf("%s: %s is not in the table", path, m[0])
			}
		}
		return nil
	})
	if err != nil || found < 20 {
		t.Errorf("%d commands found, %v", found, err)
	}
}
