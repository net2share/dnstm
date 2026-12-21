// Package notice carries warnings from the system packages (router, DNS
// router, firewall) to whatever is showing output, so they do not write
// over the TUI. Until a handler routes them, they go to the standard logger.
package notice

import (
	"fmt"
	"log"
	"sync"
)

var (
	mu   sync.Mutex
	warn = func(msg string) { log.Print("[warning] " + msg) }
)

// SetWarner sends warnings to w until the returned function restores the
// previous destination.
func SetWarner(w func(string)) (restore func()) {
	mu.Lock()
	prev := warn
	warn = w
	mu.Unlock()
	return func() {
		mu.Lock()
		warn = prev
		mu.Unlock()
	}
}

// Warnf reports a problem that does not fail the operation.
func Warnf(format string, args ...any) {
	mu.Lock()
	w := warn
	mu.Unlock()
	w(fmt.Sprintf(format, args...))
}
