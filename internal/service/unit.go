package service

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// QuoteExecArg quotes one argument for an ExecStart= command line so systemd
// passes it to the process unchanged. The argument must not contain NUL,
// which no process argument can hold (ExecLine rejects it).
//
// The argument is wrapped in double quotes with C-style escapes for
// backslashes, quotes, control characters and bytes that are not valid UTF-8
// (systemd ignores a setting that is not UTF-8 clean; see systemd.syntax(7)),
// and "%" and "$" are doubled so systemd neither resolves specifiers nor
// substitutes environment variables (systemd.service(5), "Command lines").
func QuoteExecArg(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := 0; i < len(s); {
		if s[i] >= utf8.RuneSelf {
			r, size := utf8.DecodeRuneInString(s[i:])
			if (r == utf8.RuneError && size == 1) || isNoncharacter(r) {
				// systemd rejects these; \x escapes deliver the raw bytes.
				for _, c := range []byte(s[i : i+size]) {
					fmt.Fprintf(&b, `\x%02x`, c)
				}
			} else {
				b.WriteString(s[i : i+size])
			}
			i += size
			continue
		}
		c := s[i]
		i++
		switch {
		case c == '\\':
			b.WriteString(`\\`)
		case c == '"':
			b.WriteString(`\"`)
		case c == '%':
			b.WriteString("%%")
		case c == '$':
			b.WriteString("$$")
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// isNoncharacter reports whether r is a Unicode noncharacter (U+FDD0-U+FDEF,
// or U+xFFFE/U+xFFFF in any plane). Go accepts them as valid UTF-8, but
// systemd and D-Bus do not.
func isNoncharacter(r rune) bool {
	return (r >= 0xFDD0 && r <= 0xFDEF) || r&0xFFFE == 0xFFFE
}

// IsUnitSafeUTF8 reports whether s is valid UTF-8 without noncharacters, so
// systemd and D-Bus accept it verbatim.
func IsUnitSafeUTF8(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if isNoncharacter(r) {
			return false
		}
	}
	return true
}

// ExecLine renders an argv as the value of ExecStart=.
func ExecLine(argv []string) (string, error) {
	if len(argv) == 0 || argv[0] == "" {
		return "", fmt.Errorf("executable not found (is the binary installed?)")
	}
	if !filepath.IsAbs(argv[0]) {
		return "", fmt.Errorf("executable path must be absolute: %q", argv[0])
	}
	quoted := make([]string, len(argv))
	for i, a := range argv {
		if strings.IndexByte(a, 0) >= 0 {
			return "", fmt.Errorf("argument %d contains a NUL byte", i)
		}
		quoted[i] = QuoteExecArg(a)
	}
	return strings.Join(quoted, " "), nil
}

// programLine finds the program in a unit, as QuoteExecArg or an admin writes it.
var programLine = regexp.MustCompile(`(?m)^ExecStart=(?:"(/(?:[^"\\]|\\.)+)"|(/\S+))`)

var unquoteExecArg = strings.NewReplacer(`\\`, `\`, `\"`, `"`, "%%", "%", "$$", "$")

// Program returns the path of the program that the unit of a service names, or "".
func Program(serviceName string) string {
	unit, _ := os.ReadFile(GetServicePath(serviceName))
	if m := programLine.FindSubmatch(unit); m != nil {
		return unquoteExecArg.Replace(string(m[1]) + string(m[2]))
	}
	return ""
}

// CheckUnitPath reports whether a path can be written to a path-list setting
// such as ReadOnlyPaths= without quoting: it must be absolute and clean, and
// contain no whitespace, quotes, backslashes or control characters.
func CheckUnitPath(p string) error {
	if !filepath.IsAbs(p) {
		return fmt.Errorf("path must be absolute: %q", p)
	}
	if filepath.Clean(p) != p {
		return fmt.Errorf("path must be clean (no '..', '//' or trailing '/'): %q", p)
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c <= ' ' || c == 0x7f || c == '"' || c == '\'' || c == '\\' {
			return fmt.Errorf("path contains an unsupported character: %q", p)
		}
	}
	if !IsUnitSafeUTF8(p) {
		return fmt.Errorf("path is not valid UTF-8 or contains noncharacters: %q", p)
	}
	return nil
}

// checkEnvironment reports whether a NAME=value setting can be written to
// Environment= without quoting.
func checkEnvironment(s string) error {
	name, _, ok := strings.Cut(s, "=")
	if !ok || name == "" {
		return fmt.Errorf("environment setting must be NAME=value: %q", s)
	}
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', strings.ContainsRune("_=:,.-/", c):
		default:
			return fmt.Errorf("environment setting contains an unsupported character: %q", s)
		}
	}
	return nil
}

// escapeSpecifiers makes a value safe for settings that resolve "%"
// specifiers, such as Description= and path lists.
func escapeSpecifiers(s string) string {
	return strings.ReplaceAll(s, "%", "%%")
}

// checkSingleLine rejects values that would end the unit-file line.
func checkSingleLine(field, s string) error {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c == 0x7f {
			return fmt.Errorf("%s contains a control character: %q", field, s)
		}
	}
	return nil
}

// RenderUnit renders the unit file for cfg.
func RenderUnit(cfg *ServiceConfig) (string, error) {
	execStart, err := ExecLine(cfg.Command)
	if err != nil {
		return "", fmt.Errorf("service %s: %w", cfg.Name, err)
	}
	for field, v := range map[string]string{"Description": cfg.Description, "User": cfg.User, "Group": cfg.Group} {
		if err := checkSingleLine(field, v); err != nil {
			return "", fmt.Errorf("service %s: %w", cfg.Name, err)
		}
	}

	var env strings.Builder
	for _, s := range cfg.Environment {
		if err := checkEnvironment(s); err != nil {
			return "", fmt.Errorf("service %s: %w", cfg.Name, err)
		}
		fmt.Fprintf(&env, "Environment=%s\n", s)
	}

	var paths strings.Builder
	for _, set := range []struct {
		key, prefix string
		paths       []string
	}{
		{"ReadOnlyPaths", "", cfg.ReadOnlyPaths},
		{"ReadWritePaths", "", cfg.ReadWritePaths},
		{"InaccessiblePaths", "-", cfg.InaccessiblePaths}, // "-": ignore if missing
	} {
		for _, p := range set.paths {
			if err := CheckUnitPath(p); err != nil {
				return "", fmt.Errorf("service %s: %s: %w", cfg.Name, set.key, err)
			}
			fmt.Fprintf(&paths, "%s=%s%s\n", set.key, set.prefix, escapeSpecifiers(p))
		}
	}

	separate, err := separation(cfg)
	if err != nil {
		return "", fmt.Errorf("service %s: %w", cfg.Name, err)
	}

	var caps string
	if cfg.BindToPrivileged {
		caps = "AmbientCapabilities=CAP_NET_BIND_SERVICE\nCapabilityBoundingSet=CAP_NET_BIND_SERVICE\n"
	}

	wants := "network-online.target"
	var unitExtra, startCheck, serviceExtra string
	for _, name := range append(slices.Clone(cfg.PartOf), cfg.StopsWith, cfg.RuntimeDirectory) {
		if err := checkSingleLine("PartOf, StopsWith or RuntimeDirectory", name); err != nil {
			return "", fmt.Errorf("service %s: %w", cfg.Name, err)
		}
	}
	for _, name := range cfg.PartOf {
		wants += " " + name + ".service"
		unitExtra += "PartOf=" + name + ".service\n"
	}
	if cfg.StopsWith != "" {
		unitExtra += "PartOf=" + cfg.StopsWith + ".service\n"
	}
	if cfg.StopTimeout > 0 {
		serviceExtra += fmt.Sprintf("KillMode=mixed\nTimeoutStopSec=%d\n", int(cfg.StopTimeout.Seconds()))
	}
	if cfg.RuntimeDirectory != "" {
		serviceExtra += "RuntimeDirectory=" + escapeSpecifiers(cfg.RuntimeDirectory) + "\n"
	}
	if len(cfg.StartCheck) > 0 {
		line, err := ExecLine(cfg.StartCheck)
		if err != nil {
			return "", fmt.Errorf("service %s: %w", cfg.Name, err)
		}
		startCheck = "ExecStartPre=" + line + "\n"
	}
	if len(cfg.StartCheck) > 0 || cfg.StopsWith != "" {
		// Never give up: restarts that come with a PartOf= service count
		// towards the limit too.
		unitExtra += "StartLimitIntervalSec=0\n"
	}

	return fmt.Sprintf(`[Unit]
Description=%[1]s
After=%[2]s
Wants=%[2]s
%[8]s
[Service]
Type=simple
User=%[3]s
Group=%[4]s
%[11]s%[9]sExecStart=%[5]s
Restart=always
RestartSec=%[10]d
%[12]sStandardOutput=journal
StandardError=journal

# Security hardening
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
%[13]s%[6]s%[7]sProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
MemoryDenyWriteExecute=yes
LockPersonality=yes

[Install]
WantedBy=multi-user.target
`, escapeSpecifiers(cfg.Description), wants, cfg.User, cfg.Group, execStart, paths.String(), caps, unitExtra, startCheck, int(RestartDelay.Seconds()), env.String(), serviceExtra, separate), nil
}
