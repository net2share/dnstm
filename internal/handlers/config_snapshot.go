package handlers

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/system"
	"github.com/net2share/dnstm/internal/transport"
)

// unitState is a unit file's content and runtime state at snapshot time.
type unitState struct {
	link    string // symlink target (a masked unit) instead of content
	content []byte
	active  bool // running or about to (restarted on restore)
	up      bool // running (expected to be running after restore)
	enabled bool
}

// systemSnapshot records what config load may change: the raw config file and
// every dnstm-managed unit, so a failed load can put back exactly what was
// there, even when the current config could not be parsed.
type systemSnapshot struct {
	config     []byte // nil when there was no config file
	configMode os.FileMode
	units      map[string]unitState
	// generated holds files dnstm generates inside tunnel directories (the
	// Shadowsocks config.json), keyed by path. Their units only reference
	// them, so the unit files alone cannot restore those tunnels.
	generated map[string]fileState
}

// fileState is a file's content and mode at snapshot time.
type fileState struct {
	content []byte
	mode    os.FileMode
}

// generatedTunnelFiles lists files dnstm generates in tunnel directories.
func generatedTunnelFiles() ([]string, error) {
	return filepath.Glob(filepath.Join(config.TunnelsDir, "*", transport.GeneratedConfigFile))
}

// managedUnits returns the names of installed units dnstm manages: tunnel
// units, the DNS router and microsocks.
func managedUnits() ([]string, error) {
	names, err := service.InstalledServices(router.ServicePrefix)
	if err != nil {
		return nil, err
	}
	if service.IsServiceInstalled(proxy.MicrosocksServiceName) {
		names = append(names, proxy.MicrosocksServiceName)
	}
	return names, nil
}

// installedTunnelUnits returns the names of installed tunnel units.
func installedTunnelUnits() ([]string, error) {
	names, err := service.InstalledServices(router.ServicePrefix)
	if err != nil {
		return nil, err
	}
	tunnels := names[:0]
	for _, n := range names {
		if n != dnsrouter.ServiceName {
			tunnels = append(tunnels, n)
		}
	}
	return tunnels, nil
}

func takeSnapshot() (*systemSnapshot, error) {
	s := &systemSnapshot{
		units:      make(map[string]unitState),
		generated:  make(map[string]fileState),
		configMode: 0644,
	}

	path := config.GetConfigPath()
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		s.config = data
		if fi, err := os.Stat(path); err == nil {
			s.configMode = fi.Mode().Perm()
		}
	case errors.Is(err, os.ErrNotExist):
	default:
		return nil, fmt.Errorf("failed to read current config: %w", err)
	}

	names, err := managedUnits()
	if err != nil {
		return nil, fmt.Errorf("failed to list services: %w", err)
	}
	for _, name := range names {
		state := service.ActiveState(name)
		u := unitState{
			active:  service.IsRunningState(state),
			up:      state == "active",
			enabled: service.IsServiceEnabled(name),
		}
		path := service.GetServicePath(name)
		if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			if u.link, err = os.Readlink(path); err != nil {
				return nil, fmt.Errorf("failed to read unit link %s: %w", name, err)
			}
		} else if u.content, err = os.ReadFile(path); err != nil {
			return nil, fmt.Errorf("failed to read unit %s: %w", name, err)
		}
		s.units[name] = u
	}

	files, err := generatedTunnelFiles()
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		fi, err := os.Lstat(f)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		content, err := os.ReadFile(f)
		if err != nil {
			return nil, fmt.Errorf("failed to read %s: %w", f, err)
		}
		s.generated[f] = fileState{content: content, mode: fi.Mode().Perm()}
	}
	return s, nil
}

// restore puts the config file and units back as they were and returns them
// to their previous running and enabled states. It keeps going after errors
// so as much as possible is restored, and returns all of them.
func (s *systemSnapshot) restore() error {
	var errs []error
	note := func(err error) {
		if err != nil {
			errs = append(errs, err)
		}
	}

	// Stop everything dnstm manages so ports are free, and drop units the
	// failed load created.
	current, err := managedUnits()
	note(err)
	for _, name := range current {
		_ = service.StopService(name)
		if _, existed := s.units[name]; !existed {
			_ = service.DisableService(name)
			if err := os.Remove(service.GetServicePath(name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				note(fmt.Errorf("remove unit %s: %w", name, err))
			}
		}
	}

	for name, u := range s.units {
		path := service.GetServicePath(name)
		if u.link != "" {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				note(err)
			}
			note(os.Symlink(u.link, path))
			continue
		}
		note(config.WriteFileAtomic(path, u.content, 0644))
	}

	// Generated tunnel files: put back the old ones and drop ones the failed
	// load created. Only regular files are dnstm's; others are left alone.
	if files, err := generatedTunnelFiles(); err == nil {
		for _, f := range files {
			fi, err := os.Lstat(f)
			if err != nil || !fi.Mode().IsRegular() {
				continue
			}
			if _, existed := s.generated[f]; !existed {
				_ = os.Remove(f)
			}
		}
	}
	for f, st := range s.generated {
		note(config.WriteFileAtomic(f, st.content, st.mode))
		note(system.ChownToDnstm(f))
	}
	if s.config != nil {
		note(config.WriteFileAtomic(config.GetConfigPath(), s.config, s.configMode))
	} else if err := os.Remove(config.GetConfigPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		note(err)
	}
	note(service.DaemonReload())

	// Microsocks and tunnels before the DNS router that forwards to them.
	for _, name := range restoreOrder(s.units) {
		u := s.units[name]
		if u.enabled {
			note(service.EnableService(name))
		} else {
			_ = service.DisableService(name)
		}
		if u.active {
			note(service.StartService(name))
		}
	}
	return errors.Join(errs...)
}

// runningUnits returns the units that were running when the snapshot was
// taken. A unit then in a crash loop is restarted on restore but not
// expected to stay up.
func (s *systemSnapshot) runningUnits() []string {
	var names []string
	for _, name := range restoreOrder(s.units) {
		if s.units[name].up {
			names = append(names, name)
		}
	}
	return names
}

// restoreOrder lists unit names with the DNS router last.
func restoreOrder(units map[string]unitState) []string {
	names := make([]string, 0, len(units))
	for name := range units {
		if name != dnsrouter.ServiceName {
			names = append(names, name)
		}
	}
	if _, ok := units[dnsrouter.ServiceName]; ok {
		names = append(names, dnsrouter.ServiceName)
	}
	return names
}

// pathWithin reports whether path is dir or lies inside it.
func pathWithin(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}

// resolvePath cleans p and resolves symlinks where it can.
func resolvePath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}
