package cmd

import (
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/spf13/cobra"
)

// Showing the mode and checking for updates take no lock; changing either
// does.
func TestLooksOnly(t *testing.T) {
	update := &cobra.Command{Use: "update"}
	update.Flags().Bool("check", false, "")
	mode := actions.Get(actions.ActionRouterMode)
	upd := actions.Get(actions.ActionUpdate)
	add := actions.Get(actions.ActionTunnelAdd)

	if !looksOnly(mode, &cobra.Command{}, nil) {
		t.Error("router mode with no argument should only look")
	}
	if looksOnly(mode, &cobra.Command{}, []string{"single"}) {
		t.Error("router mode single changes the server")
	}
	if looksOnly(upd, update, nil) {
		t.Error("update changes the server")
	}
	if err := update.Flags().Set("check", "true"); err != nil {
		t.Fatal(err)
	}
	if !looksOnly(upd, update, nil) {
		t.Error("update --check should only look")
	}
	if looksOnly(add, update, nil) {
		t.Error("tunnel add changes the server")
	}
}
