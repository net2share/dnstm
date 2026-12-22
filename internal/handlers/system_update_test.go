package handlers

import (
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
)

// --self with --binaries is refused before anything is checked.
func TestHandleUpdate_SelfAndBinaries(t *testing.T) {
	ctx := &actions.Context{
		Values: map[string]interface{}{"self": true, "binaries": true},
		Output: NewTUIOutput(),
	}
	err := HandleUpdate(ctx)
	if err == nil || !strings.Contains(err.Error(), "cannot be used together") {
		t.Fatalf("got %v", err)
	}
}
