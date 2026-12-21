package handlers

import (
	"testing"

	"github.com/net2share/dnstm/internal/actions"
)

// Every runnable action must have a handler: SetHandler silently ignores
// unknown IDs, which is how 'router restart' shipped without one.
func TestEveryActionHasHandler(t *testing.T) {
	for _, a := range actions.All() {
		if a.IsSubmenu {
			continue
		}
		if a.Handler == nil {
			t.Errorf("action %q has no handler", a.ID)
		}
	}
}
