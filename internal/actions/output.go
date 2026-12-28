package actions

import "github.com/net2share/dnstm/internal/service"

// OutputWriter defines the interface for action output.
// This abstracts the output mechanism so handlers work in both CLI and TUI.
type OutputWriter interface {
	// Printf outputs formatted text.
	Printf(format string, args ...interface{})
	// Println outputs a line with newline.
	Println(args ...interface{})

	// Info outputs an informational message.
	Info(msg string)
	// Success outputs a success message.
	Success(msg string)
	// Warning outputs a warning message.
	Warning(msg string)
	// Error outputs an error message.
	Error(msg string)

	// Status outputs a status update (checkmark + message).
	Status(msg string)
	// Step outputs a step progress message.
	Step(current, total int, msg string)

	// Box outputs content in a bordered box.
	Box(title string, lines []string)
	// KV formats a key-value pair.
	KV(key, value string) string

	// Separator outputs a horizontal separator line.
	Separator(length int)

	// ShowInfo displays information in a fullscreen TUI view (interactive mode)
	// or prints to console (CLI mode).
	ShowInfo(cfg InfoConfig) error

	// BeginProgress starts a progress view with the given title.
	// All subsequent output calls will be shown in the progress view.
	// Call EndProgress() when done to wait for user dismissal.
	BeginProgress(title string)
	// EndProgress signals progress is complete and waits for user dismissal.
	EndProgress()
	// DismissProgress closes the progress view immediately without waiting.
	DismissProgress()
}

// InfoConfig configures an info display.
type InfoConfig struct {
	Title    string
	Sections []InfoSection
}

// InfoSection represents a section in the info view.
type InfoSection struct {
	Title string
	Rows  []InfoRow
}

// InfoRow represents a single row in an info section.
type InfoRow struct {
	Key     string
	Value   string
	Columns []string // If set, renders as aligned columns (ignores Key/Value)
}

// Standard symbols for output.
const (
	SymbolError   = "✗"
	SymbolRunning = "●"
	SymbolStopped = "○"
	SymbolArrow   = "→"
	SymbolBranch  = "└─"
)

// GetPickerOptions retrieves picker options from context after PickerFunc is called.
// Returns nil if no options are available.
func GetPickerOptions(ctx *Context) []SelectOption {
	optionsVal, ok := ctx.Values["_picker_options"]
	if !ok {
		return nil
	}
	options, ok := optionsVal.([]SelectOption)
	if !ok {
		return nil
	}
	return options
}

// StateSymbol returns the symbol for the state of a service.
func StateSymbol(s service.State) string {
	switch {
	case s.Failing:
		return SymbolError
	case s.Active:
		return SymbolRunning
	}
	return SymbolStopped
}
