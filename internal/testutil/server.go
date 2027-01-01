package testutil

import (
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/system"
)

// FakeServer puts temporary files in place of the config, the units and the
// lock, the user of this test in place of dnstm's, and a script in place of the
// programs that dnstm calls. It answers as systemctl does while the services in
// active run, and fails to start or stop those in broken. Services in the environment variable DNSTM_TEST_ENABLED are
// enabled, and DNSTM_TEST_FRAGMENT is the file of every unit that it is asked for. calls returns what it was asked to change.
func FakeServer(t *testing.T, active, broken []string) (calls func() []string) {
	t.Helper()
	bin, log := t.TempDir(), filepath.Join(t.TempDir(), "calls")
	script := `#!/bin/sh
echo "$*" >> '` + log + `'
case "$1" in
is-active) case " ` + strings.Join(active, " ") + ` " in *" $2 "*) echo active;; *) echo inactive;; esac;;
is-enabled) case " $DNSTM_TEST_ENABLED " in *" $2 "*) echo enabled;; *) echo disabled;; esac;;
show) [ "$3" != FragmentPath ] || { echo "$DNSTM_TEST_FRAGMENT"; exit; }; for name in ` + strings.Join(active, " ") + `; do printf 'Names=%s.service\nActiveState=active\n\n' "$name"; done;;
list-units) for name in ` + strings.Join(active, " ") + `; do case "$name.service" in $6) echo "$name.service loaded active running x";; esac; done;;
start|restart|stop) case " ` + strings.Join(broken, " ") + ` " in *" $2 "*) echo broken; exit 1;; esac;;
esac
`
	for _, name := range []string{"systemctl", "chown"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	units, dir, tunnels, lock, lookup, can := service.UnitDir, config.ConfigDir, config.TunnelsDir, config.LockPath, system.LookupUser, service.CanSeparate
	t.Cleanup(func() {
		service.UnitDir, config.ConfigDir, config.TunnelsDir, config.LockPath, system.LookupUser, service.CanSeparate = units, dir, tunnels, lock, lookup, can
	})
	service.CanSeparate = func() bool { return true }
	system.LookupUser = func(string) (*user.User, error) { return user.Current() }
	service.UnitDir, config.ConfigDir, config.LockPath = t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "lock")
	config.TunnelsDir = filepath.Join(config.ConfigDir, "tunnels") // worked out at the start, from the real one
	return func() []string {
		data, _ := os.ReadFile(log)
		return slices.DeleteFunc(strings.Split(strings.TrimSpace(string(data)), "\n"), func(call string) bool {
			return call == "" || strings.HasPrefix(call, "is-") || strings.HasPrefix(call, "show") || strings.HasPrefix(call, "list-units") || strings.HasPrefix(call, "reset-failed")
		})
	}
}
