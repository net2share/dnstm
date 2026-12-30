package handlers

import (
	"slices"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/ui"
	"github.com/net2share/go-corelib/tui"
)

type fakePage struct{ shown []string }

func (p *fakePage) AddLine(_ tui.ProgressLineType, msg string) { p.shown = append(p.shown, msg) }
func (*fakePage) Done()                                        {}
func (*fakePage) Dismiss()                                     {}

func TestProgressNamesMenu(t *testing.T) {
	const text = "run 'dnstm router start'"
	page := &fakePage{}
	out := &TUIOutput{progressView: page}
	out.Error(text)
	out.Println(text) // could be a log
	if want := []string{"run Router → Start/Restart", text}; !slices.Equal(page.shown, want) {
		t.Errorf("shown: %q, want %q", page.shown, want)
	}
	if out.lines[0].msg != text {
		t.Errorf("for the terminal: %q", out.lines[0].msg)
	}
}

func TestHiddenPasswordNamesMenu(t *testing.T) {
	if got := ui.MenuText(hiddenPassword("socks")); got != "hidden (Backends → socks → Status)" {
		t.Errorf("menu: %q", got)
	}
}

func TestStartAgain(t *testing.T) {
	if got := startAgain(&actions.Context{}, "a"); got != "dnstm tunnel start -t a" {
		t.Errorf("command: %q", got)
	}
	if got := startAgain(&actions.Context{IsInteractive: true}, "a"); got != "dnstm router start" {
		t.Errorf("menu: %q", got)
	}
}
