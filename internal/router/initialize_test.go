package router

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/testutil"
)

// The services run as the dnstm user and read the config, whatever the umask of
// the install is, or was. A mode of the admin's that lets them in stays.
func TestInitializeUmask(t *testing.T) {
	old := dnstmCanRead
	t.Cleanup(func() { dnstmCanRead = old })
	dnstmCanRead = func(path string, _ []string) error { // as a user who is in the directory's group
		fi, err := os.Stat(filepath.Dir(path))
		if err == nil && fi.Mode().Perm()&0010 == 0 {
			err = os.ErrPermission
		}
		return err
	}
	for name, tt := range map[string]struct {
		umask        int
		before, want os.FileMode // before: 0 for none
	}{
		"usual":              {0022, 0, 0755},
		"strict":             {0077, 0, 0755},
		"left by such a one": {0022, 0700, 0755},
		"the admin's own":    {0077, 0750, 0750},
		"the admin's, usual": {0022, 0711, 0711},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.FakeServer(t, nil, nil)
			config.ConfigDir = filepath.Join(config.ConfigDir, "dnstm")
			config.TunnelsDir = filepath.Join(config.ConfigDir, "tunnels")
			if tt.before != 0 {
				if err := os.Mkdir(config.ConfigDir, tt.before); err != nil {
					t.Fatal(err)
				}
			}
			defer syscall.Umask(syscall.Umask(tt.umask))
			if err := Initialize(); err != nil {
				t.Fatal(err)
			}
			if fi, err := os.Stat(config.ConfigDir); err != nil || fi.Mode().Perm() != tt.want {
				t.Errorf("%v, %v; want %o", fi.Mode(), err, tt.want)
			}
		})
	}
}
