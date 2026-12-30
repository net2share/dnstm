package ui

import (
	"errors"
	"strings"
	"testing"

	"github.com/net2share/go-corelib/tui"
)

// The field shows only the reason for the last wrong answer.
func TestAskShowsOneReason(t *testing.T) {
	defer func(old func(tui.InputConfig) (string, bool, error)) { RunInput = old }(RunInput)
	answers := []string{"one", "two", "good"}
	var shown []string
	RunInput = func(c tui.InputConfig) (string, bool, error) {
		shown = append(shown, c.Description)
		return answers[len(shown)-1], true, nil
	}
	value, ok, err := Ask(tui.InputConfig{Description: "Hint"}, func(v string) error {
		if v != "good" {
			return errors.New("not " + v)
		}
		return nil
	})
	if value != "good" || !ok || err != nil {
		t.Errorf("got %q, %v, %v", value, ok, err)
	}
	if shown[0] != "Hint" || !strings.Contains(shown[1], "not one") || strings.Contains(shown[2], "not one") || !strings.Contains(shown[2], "Hint") || !strings.Contains(shown[2], "not two") {
		t.Errorf("shown: %q", shown)
	}
}

// A link is longer than a small screen has room for, above the reason. The
// reason names the way through the menu, not a command.
func TestAskDropsLinks(t *testing.T) {
	defer func(old func(tui.InputConfig) (string, bool, error)) { RunInput = old }(RunInput)
	answers := []string{"dnst://wrong", "good"}
	var shown []tui.InputConfig
	RunInput = func(c tui.InputConfig) (string, bool, error) {
		shown = append(shown, c)
		return answers[len(shown)-1], true, nil
	}
	if _, _, err := Ask(tui.InputConfig{}, func(v string) error {
		if v != "good" {
			return errors.New("made by 'dnstm reverse add'")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if shown[1].Value != "" || strings.Contains(shown[1].Description, "dnstm") || !strings.Contains(shown[1].Description, "Reverse tunnels") {
		t.Errorf("%+v", shown[1])
	}
}
