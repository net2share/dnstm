// Package uitest answers the dialogs of the interactive menu in tests.
package uitest

import (
	"slices"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/ui"
	"github.com/net2share/go-corelib/tui"
)

// Step is one dialog that a test expects, and the answer to it.
type Step struct {
	title  string
	shows  []string
	offers []string
	preset *string
	answer func(t *testing.T, d dialog) (value string, ok bool)
}

// dialog is what the user sees.
type dialog struct {
	title, text string
	preset      string           // the text in the field, or the option the cursor is on
	options     []tui.MenuOption // nil for a text field
	password    bool             // the text is hidden
}

// Choose picks the option with this label, or the first one that starts with it.
func Choose(title, label string) Step {
	return Step{title: title, answer: func(t *testing.T, d dialog) (string, bool) {
		for _, matches := range []func(string, string) bool{func(a, b string) bool { return a == b }, strings.HasPrefix} {
			for _, o := range d.options {
				if !o.Separator && matches(o.Label, label) {
					return o.Value, true
				}
			}
		}
		t.Fatalf("%q has no option %q: %+v", d.title, label, d.options)
		return "", false
	}}
}

// Type replaces the text in the field with text and confirms it.
func Type(title, text string) Step {
	return Step{title: title, answer: func(t *testing.T, d dialog) (string, bool) {
		if d.options != nil || d.password {
			t.Fatalf("%q is not an ordinary text field", d.title)
		}
		return text, true
	}}
}

// Password types text into a field that hides it.
func Password(title, text string) Step {
	return Step{title: title, answer: func(t *testing.T, d dialog) (string, bool) {
		if !d.password {
			t.Errorf("%q shows the password", d.title)
		}
		return text, true
	}}
}

// Accept presses Enter: it takes the text or the option that is preset.
func Accept(title string) Step {
	return Step{title: title, answer: func(_ *testing.T, d dialog) (string, bool) { return d.preset, true }}
}

// Cancel presses Esc.
func Cancel(title string) Step {
	return Step{title: title, answer: func(*testing.T, dialog) (string, bool) { return "", false }}
}

// Shows also expects these texts in the dialog.
func (s Step) Shows(text ...string) Step {
	s.shows = append(slices.Clone(s.shows), text...)
	return s
}

// Has expects this text in the field.
func (s Step) Has(preset string) Step {
	s.preset = &preset
	return s
}

// Offers expects exactly these options.
func (s Step) Offers(labels ...string) Step {
	s.offers = labels
	return s
}

// Answer answers the dialogs until the end of the test, in this order. The
// test fails if not all of them were shown.
func Answer(t *testing.T, steps ...Step) {
	t.Helper()
	menu, input, confirm, message := ui.RunMenu, ui.RunInput, ui.RunConfirm, ui.ShowMessage
	t.Cleanup(func() {
		ui.RunMenu, ui.RunInput, ui.RunConfirm, ui.ShowMessage = menu, input, confirm, message
		if len(steps) > 0 {
			t.Errorf("%d dialogs were not shown, next would be %q", len(steps), steps[0].title)
		}
	})
	next := func(d dialog) (string, bool) {
		t.Helper()
		if len(steps) == 0 {
			t.Fatalf("not expected: %+v", d)
		}
		s := steps[0]
		steps = steps[1:]
		if d.title != s.title {
			t.Fatalf("got the dialog %q, want %q", d.title, s.title)
		}
		for _, text := range s.shows {
			if !strings.Contains(d.text, text) {
				t.Errorf("%q does not show %q: %q", d.title, text, d.text)
			}
		}
		if s.preset != nil && d.preset != *s.preset {
			t.Errorf("%q has %q in it, want %q", d.title, d.preset, *s.preset)
		}
		var labels []string
		for _, o := range d.options {
			labels = append(labels, o.Label)
		}
		if s.offers != nil && !slices.Equal(labels, s.offers) {
			t.Errorf("%q offers %q, want %q", d.title, labels, s.offers)
		}
		return s.answer(t, d)
	}
	ui.RunMenu = func(c tui.MenuConfig) (string, error) {
		d := dialog{title: c.Title, text: c.Description, options: c.Options}
		if c.Selected < len(c.Options) {
			d.preset = c.Options[c.Selected].Value
		}
		value, _ := next(d)
		return value, nil
	}
	ui.RunInput = func(c tui.InputConfig) (string, bool, error) {
		value, ok := next(dialog{title: c.Title, text: c.Description, preset: c.Value, password: c.Password})
		return value, ok, nil
	}
	ui.RunConfirm = func(c tui.ConfirmConfig) (bool, error) {
		d := dialog{title: c.Title, text: c.Description, preset: "no", options: []tui.MenuOption{{Label: "Yes", Value: "yes"}, {Label: "No", Value: "no"}}}
		if c.Default {
			d.preset = "yes"
		}
		value, _ := next(d)
		return value == "yes", nil
	}
	ui.ShowMessage = func(m tui.AppMessage) error {
		next(dialog{title: m.Type, text: m.Message})
		return nil
	}
}
