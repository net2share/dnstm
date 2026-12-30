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
// link goes, as its lines would push the reason off a small screen. ok is false
// if the user cancelled.
func Ask(cfg tui.InputConfig, check func(string) error) (value string, ok bool, err error) {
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
			return value, true, nil
		}
		if cfg.Value = value; strings.Contains(value, "dnst://") {
			cfg.Value = ""
		}
		cfg.Description = strings.TrimSpace(description + "\n" + tui.WarnStyle.Render("⚠ "+MenuText(problem.Error())))
	}
}
