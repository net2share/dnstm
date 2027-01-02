package actions

import (
	"slices"
	"testing"
)

// The actions that change the server hold the lock; the rest only look and
// always run. Only root changes the server, and only root can take the lock.
func TestExclusiveActions(t *testing.T) {
	want := []string{
		ActionBackendAdd, ActionBackendAuth, ActionBackendRemove,
		ActionConfigLoad,
		ActionInstall, ActionUninstall, ActionUpdate,
		ActionReverseAdd, ActionReverseJoin, ActionReverseRemove, ActionReverseStart, ActionReverseStop,
		ActionRouterMode, ActionRouterRestart, ActionRouterStart, ActionRouterStop, ActionRouterSwitch,
		ActionTunnelAdd, ActionTunnelDomainAdd, ActionTunnelDomainRemove, ActionTunnelRemove, ActionTunnelRestart, ActionTunnelStart, ActionTunnelStop,
	}
	var got []string
	for _, a := range registry {
		if a.Exclusive {
			got = append(got, a.ID)
			if !a.RequiresRoot {
				t.Errorf("%s is exclusive but does not require root", a.ID)
			}
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("exclusive actions = %v\nwant %v", got, want)
	}
}
