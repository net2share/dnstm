package service

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/net2share/dnstm/internal/syscmd"
	"github.com/net2share/dnstm/internal/system"
)

// A tunnel sees only its own files in the config directory. All the rest is
// hidden, not single files: one that is hidden by itself is visible again as
// soon as dnstm replaces it.

// separation returns the settings for that, or "" for a service that sees the
// whole directory.
func separation(cfg *ServiceConfig) (string, error) {
	if cfg.HiddenDir == "" {
		return "", nil
	}
	settings := hides(cfg.HiddenDir)
	for _, p := range show(cfg.VisiblePaths, cfg.HiddenDir, cfg.ReadOnlyPaths) {
		if err := CheckUnitPath(p); err != nil {
			return "", err
		}
		// Without the backslash, a colon ends the path. "-": ignore if missing.
		settings += "BindReadOnlyPaths=-" + strings.ReplaceAll(escapeSpecifiers(p), ":", `\:`) + "\n"
	}
	return settings, nil
}

// hides is the setting that hides dir. An admin's own one is for another.
func hides(dir string) string { return "TemporaryFileSystem=" + escapeSpecifiers(dir) + ":ro\n" }

// show returns visible with those of paths that are in dir, and not visible yet.
func show(visible []string, dir string, paths []string) []string {
	visible = slices.Clone(visible)
	for _, p := range paths {
		if within(p, dir) && !slices.ContainsFunc(visible, func(v string) bool { return within(p, v) }) {
			visible = append(visible, p)
		}
	}
	return visible
}

func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, dir+"/")
}

// withLinkTargets returns cfg with the files visible to which links lead that
// the service reads.
func withLinkTargets(cfg ServiceConfig) *ServiceConfig {
	for _, p := range cfg.ReadOnlyPaths {
		cfg.VisiblePaths = show(cfg.VisiblePaths, cfg.HiddenDir, linkSteps(p))
	}
	return &cfg
}

// linkSteps returns path, and the path after each link on the way to the file.
func linkSteps(path string) []string {
	steps := []string{path}
	for i := 1; i <= len(path) && len(steps) < 40; i++ { // more are a loop, as for the kernel
		if i < len(path) && path[i] != '/' {
			continue
		}
		target, err := os.Readlink(path[:i])
		if err != nil {
			continue
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path[:i]), target)
		}
		path, i = filepath.Join(target, path[i:]), 0
		steps = append(steps, path)
	}
	return steps
}

// CanSeparate reports whether systemd can do this here. Some containers do not
// allow it, and a service that asks for it does not start there. It is replaced
// in tests.
var CanSeparate = sync.OnceValue(func() bool {
	// A oneshot service has ended when its start returns. --wait needs D-Bus,
	// which a small server may not have.
	return syscmd.Command("systemd-run", "--quiet", "--collect", "--service-type=oneshot", "--uid="+system.DnstmUser,
		"--property=TemporaryFileSystem=/etc/dnstm:ro", "true").Run() == nil
})

// Separate adds the settings to the unit of cfg, written by an older dnstm. One
// that has them stays as it is.
func Separate(cfg *ServiceConfig) error {
	settings, err := separation(withLinkTargets(*cfg))
	if err != nil {
		return err
	}
	return EditUnit(GetServicePath(cfg.Name), func(unit string) string {
		if strings.Contains(unit, "\n"+hides(cfg.HiddenDir)) {
			return unit
		}
		return strings.Replace(unit, "\nPrivateTmp=yes\n", "\nPrivateTmp=yes\n"+settings, 1)
	})
}

// UndoSeparate takes them out again, and reports whether the unit had them.
func UndoSeparate(name, hiddenDir string) (undone bool, err error) {
	separated := regexp.MustCompile("(?m)^" + regexp.QuoteMeta(hides(hiddenDir)) + `(BindReadOnlyPaths=-.*\n)*`)
	err = EditUnit(GetServicePath(name), func(unit string) string {
		without := separated.ReplaceAllString(unit, "")
		undone = without != unit
		return without
	})
	return undone && err == nil, err
}
