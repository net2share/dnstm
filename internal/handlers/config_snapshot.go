package handlers

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/fsutil"
	"github.com/net2share/dnstm/internal/notice"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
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
	config []byte // nil when there was no config file
	units  map[string]unitState
	// generated holds files dnstm generates inside tunnel directories (the
	// Shadowsocks config.json), keyed by path. Their units only reference
	// them, so the unit files alone cannot restore those tunnels.
	generated map[string]fileState
	tags      []string // of the installed units
}

// fileState is a file's content and mode at snapshot time, or its target if
// it is a link.
type fileState struct {
	link    string
	content []byte
	mode    os.FileMode
	uid     int
	gid     int
}

// generatedTunnelFiles lists the files dnstm generates in tunnel directories,
// or links in their place. It skips a directory that is a link, which the
// dnstm user can plant, unless it belongs to a tunnel in tags: an admin may
// have moved it, and dnstm writes there.
func generatedTunnelFiles(tags []string) ([]string, error) {
	found, err := filepath.Glob(filepath.Join(config.TunnelsDir, "*", transport.GeneratedConfigFile))
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range found {
		dir := filepath.Dir(f)
		dirInfo, dirErr := os.Lstat(dir)
		fi, err := os.Lstat(f)
		if dirErr != nil || err != nil || !dirInfo.IsDir() && !slices.Contains(tags, filepath.Base(dir)) {
			continue
		}
		if fi.Mode().IsRegular() || fi.Mode()&os.ModeSymlink != 0 {
			files = append(files, f)
		}
	}
	return files, nil
}

// managedUnits returns the names of installed units dnstm manages: those of
// tunnels and reverse tunnels, the DNS router and the SOCKS proxy.
func managedUnits() ([]string, error) {
	names, err := service.InstalledServices(router.ServicePrefix)
	if err != nil {
		return nil, err
	}
	return names, nil
}

// createMissingUnits creates the units of services that still run although
// their unit file was deleted. Without it, a snapshot could not start them again.
func createMissingUnits() {
	lost := service.RunningWithoutUnit(router.ServicePrefix)
	if len(lost) == 0 {
		return
	}
	cfg, err := loadConfig()
	if err != nil {
		cfg = &config.Config{}
	}
	for _, name := range lost {
		tag, reverse := strings.CutPrefix(name, reversesvc.ServicePrefix)
		if !reverse {
			tag = strings.TrimPrefix(name, router.ServicePrefix)
		}
		var err error
		switch {
		case name == proxy.ServiceName:
			err = proxy.CreateService()
		case name == dnsrouter.ServiceName:
			err = dnsrouter.NewService().CreateService()
		case reverse && cfg.GetExitByTag(tag) != nil:
			err = reversesvc.CreateService(tag, "")
		case cfg.GetTunnelByTag(tag) != nil:
			err = router.RestoreUnit(cfg, tag)
		}
		if err != nil {
			notice.Warnf("%s: %v", name, err)
		}
	}
}

// readFileState reads a regular file, or a link itself. It never follows a
// link, which may have replaced the file since it was listed.
func readFileState(path string) (fileState, error) {
	if link, err := os.Readlink(path); err == nil {
		return fileState{link: link}, nil
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return fileState{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return fileState{}, err
	}
	if !fi.Mode().IsRegular() {
		return fileState{}, errors.New("not a regular file")
	}
	st := fileState{mode: fi.Mode().Perm(), uid: -1, gid: -1}
	if sys, ok := fi.Sys().(*syscall.Stat_t); ok {
		st.uid, st.gid = int(sys.Uid), int(sys.Gid)
	}
	st.content, err = io.ReadAll(f)
	return st, err
}

func takeSnapshot() (*systemSnapshot, error) {
	createMissingUnits()
	s := &systemSnapshot{
		units:     make(map[string]unitState),
		generated: make(map[string]fileState),
	}

	path := config.GetConfigPath()
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		s.config = data
	case errors.Is(err, os.ErrNotExist):
	default:
		return nil, fmt.Errorf("failed to read current config: %w", err)
	}

	names, err := managedUnits()
	if err != nil {
		return nil, fmt.Errorf("failed to list services: %w", err)
	}
	states := serviceStates(names)
	for _, name := range names {
		// One that keeps crashing is active for a moment each time.
		up := states[name].Active && !states[name].Failing
		u := unitState{
			active:  up || service.IsServiceRunning(name),
			up:      up,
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

	// From the units, which only root can write and which are there also when
	// the config cannot be read.
	for _, name := range names {
		s.tags = append(s.tags, strings.TrimPrefix(name, router.ServicePrefix))
	}
	files, err := generatedTunnelFiles(s.tags)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		st, err := readFileState(f)
		if err != nil {
			return nil, fmt.Errorf("failed to read %s: %w", f, err)
		}
		s.generated[f] = st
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
		note(fsutil.WriteFileAtomic(path, u.content, 0644))
	}

	// Generated tunnel files: put back the old ones and drop ones the failed
	// load created.
	if files, err := generatedTunnelFiles(s.tags); err == nil {
		for _, f := range files {
			if _, existed := s.generated[f]; !existed {
				_ = os.Remove(f)
			}
		}
	}
	for f, st := range s.generated {
		if st.link != "" {
			if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
				note(err)
			}
			note(os.Symlink(st.link, f))
			continue
		}
		note(fsutil.WriteFileAtomicOwned(f, st.content, st.mode, st.uid, st.gid))
	}
	if s.config != nil {
		note(config.WriteConfigFile(config.GetConfigPath(), s.config))
	} else if err := os.Remove(config.GetConfigPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		note(err)
	}
	note(service.DaemonReload())

	// The SOCKS proxy and tunnels before the DNS router that forwards to them.
	for _, name := range restoreOrder(s.units) {
		u := s.units[name]
		if u.enabled {
			note(service.EnableService(name))
		} else {
			_ = service.DisableService(name)
		}
		if u.active {
			// One that was not up before, such as a tunnel waiting for the
			// SOCKS proxy, may fail to start again.
			if err := service.StartService(name); u.up {
				note(err)
			}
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

// restoreOrder lists unit names sorted, with the DNS router last.
func restoreOrder(units map[string]unitState) []string {
	names := make([]string, 0, len(units))
	for name := range units {
		if name != dnsrouter.ServiceName {
			names = append(names, name)
		}
	}
	sort.Strings(names)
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
