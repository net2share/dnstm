// Package ui asks the user of the interactive menu. Tests answer instead: see
// uitest.
package ui

import (
	"strings"

	"github.com/net2share/go-corelib/tui"
)

var (
	RunMenu      = tui.RunMenu
	RunInput     = tui.RunInput
	RunConfirm   = tui.RunConfirm
	ShowMessage  = showMessage
	WaitForEnter = tui.WaitForEnter
)

// message is a seam for tests.
var message = tui.ShowMessage

func showMessage(m tui.AppMessage) error {
	m.Message = MenuText(m.Message)
	return message(m)
}

// Ask asks for a value until check accepts it. An empty answer takes the
// preset one, cfg.Value. After a wrong answer the field keeps what was typed,
// below the reason: printed output would be erased by the next dialog. Only a
// link goes, as its lines would push the reason off a small screen. advise, if
// not nil, can have a question about an accepted answer: Yes goes back to the
// field, with the answer in it. ok is false if the user cancelled.
func Ask(cfg tui.InputConfig, check func(string) error, advise func(string) *tui.ConfirmConfig) (value string, ok bool, err error) {
	preset, description := cfg.Value, cfg.Description
	for {
		value, ok, err = RunInput(cfg)
		if err != nil || !ok {
			return "", false, err
		}
		if value == "" {
			value = preset
		}
		problem := check(value)
		if problem == nil {
			var question *tui.ConfirmConfig
			if advise != nil {
				question = advise(value)
			}
			if question == nil {
				return value, true, nil
			}
			change, ok, err := ConfirmOrCancel(*question)
			if err != nil || !ok || !change {
				return value, ok, err
			}
			cfg.Value, cfg.Description = value, description
			continue
		}
		if cfg.Value = value; strings.Contains(value, "dnst://") {
			cfg.Value = ""
		}
		cfg.Description = strings.TrimSpace(description + "\n" + tui.WarnStyle.Render("⚠ "+MenuText(problem.Error())))
	}
}

// ConfirmOrCancel asks a yes/no question, like RunConfirm, but tells
// cancelling (esc, q or Ctrl+C) apart from answering No: ok is false when
// cancelled.
func ConfirmOrCancel(cfg tui.ConfirmConfig) (yes, ok bool, err error) {
	if cfg.Affirmative == "" {
		cfg.Affirmative = "Yes"
	}
	if cfg.Negative == "" {
		cfg.Negative = "No"
	}
	selected := 0
	if !cfg.Default {
		selected = 1
	}
	v, err := RunMenu(tui.MenuConfig{
		Title:       cfg.Title,
		Description: cfg.Description,
		Options: []tui.MenuOption{
			{Label: cfg.Affirmative, Value: "yes"},
			{Label: cfg.Negative, Value: "no"},
		},
		Selected: selected,
	})
	if err != nil || v == "" {
		return false, false, err
	}
	return v == "yes", true, nil
}
