// Package ui asks the user of the interactive menu. Tests answer instead: see
// uitest.
package ui

import "github.com/net2share/go-corelib/tui"

var (
	RunMenu      = tui.RunMenu
	RunInput     = tui.RunInput
	RunConfirm   = tui.RunConfirm
	ShowMessage  = tui.ShowMessage
	WaitForEnter = tui.WaitForEnter
)
