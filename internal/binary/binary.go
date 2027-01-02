// Package binary provides binary download and management for external tools.
package binary

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/net2share/dnstm/internal/syscmd"
	"github.com/net2share/go-corelib/binman"
	"golang.org/x/sys/cpu"
)

// BinaryType identifies a binary.
type BinaryType string

const (
	// Server binaries (used in production)
	BinaryDNSTTServer      BinaryType = "dnstt-server"
	BinarySlipstreamServer BinaryType = "slipstream-server"
	BinarySSServer         BinaryType = "ssserver"
	BinarySSHTunUser       BinaryType = "sshtun-user"
	BinaryVayDNSServer     BinaryType = "vaydns-server"

	// Client binaries (used in testing; vaydns-client also by the outside
	// server of a reverse tunnel)
	BinaryDNSTTClient      BinaryType = "dnstt-client"
	BinarySlipstreamClient BinaryType = "slipstream-client"
	BinarySSLocal          BinaryType = "sslocal"
	BinaryVayDNSClient     BinaryType = "vaydns-client"
)

// BinaryDef defines how to obtain a binary.
type BinaryDef struct {
	Type          BinaryType
	EnvVar        string              // Environment variable for custom path
	URLPattern    string              // Download URL pattern with {version}, {os}, {arch} placeholders
	PinnedVersion string              // Expected version for this dnstm release
	Archive       bool                // If true, URL points to a tar.xz archive
	Platforms     map[string][]string // Supported os -> []arch
	ChecksumURL   string              // URL pattern for checksum file (empty = skip verification)
	SHA256        map[string]string   // "os/arch" -> hash of the PinnedVersion download, used instead of ChecksumURL
	OnDemand      bool                // Only for servers that run it (updater.OnDemandFor); it says its version with -v

	// archMappings is populated at init() for custom placeholder expansion.
	archMappings map[string]binman.ArchMapping
}

// Static arch mappings for shadowsocks-rust. On Linux, the musl builds:
// they are static, while the gnu ones need a recent glibc (2.39 for v1.25.0).
var shadowsocksArchMappings = map[string]binman.ArchMapping{
	"ssarch": {
		"linux/amd64":  "x86_64-unknown-linux-musl",
		"linux/arm64":  "aarch64-unknown-linux-musl",
		"darwin/amd64": "x86_64-apple-darwin",
		"darwin/arm64": "aarch64-apple-darwin",
	},
}

// shadowsocksSHA256 are the hashes of the v1.25.0 archives. shadowsocks-rust
// is the one project here that is not net2share's: with these, a release
// replaced after the version was chosen is refused, even with new checksums.
// They change with PinnedVersion; see docs/DEVELOPMENT.md.
var shadowsocksSHA256 = map[string]string{
	"linux/amd64":  "8439bf43c324b0fc273e663d0b1f8926fd8f666cbd1e0fd59b35096f0e778e92",
	"linux/arm64":  "2c24915b56a05effdab5898848bacfbcb625bc277b18febafc7a3aa45f87f3b0",
	"darwin/amd64": "f4d7e8d9e3fe905c5c4a28e05593f2bcbd247e1618454c7996b81d951556282a",
	"darwin/arm64": "58e0caf0cc9266c4ea226f38aa20fb28c1be12efc87a73cf5903197867555208",
}

// releaseArchMappings names architectures as net2share's own releases do:
// 32-bit ARM builds (GOARM=7) are published as armv7.
var releaseArchMappings = map[string]binman.ArchMapping{
	"rarch": {
		"linux/amd64":   "amd64",
		"linux/arm64":   "arm64",
		"linux/386":     "386",
		"linux/arm":     "armv7",
		"darwin/amd64":  "amd64",
		"darwin/arm64":  "arm64",
		"windows/amd64": "amd64",
	},
}

// Managed are the binaries that dnstm installs, updates and removes: on every
// server, or only where they are needed if they are marked OnDemand.
var Managed = []BinaryType{
	BinaryDNSTTServer, BinarySlipstreamServer, BinarySSServer,
	BinarySSHTunUser, BinaryVayDNSServer, BinaryVayDNSClient,
}

// DefaultBinaries contains definitions for all supported binaries.
var DefaultBinaries = map[BinaryType]BinaryDef{
	// Server binaries - versions pinned per dnstm release
	BinaryDNSTTServer: {
		Type:          BinaryDNSTTServer,
		EnvVar:        "DNSTM_DNSTT_SERVER_PATH",
		URLPattern:    "https://github.com/net2share/dnstt/releases/download/{version}/dnstt-server-{os}-{arch}{ext}",
		ChecksumURL:   "https://github.com/net2share/dnstt/releases/download/{version}/checksums.sha256",
		PinnedVersion: "v1.20260501.0",
		Platforms: map[string][]string{
			"linux":   {"amd64", "arm64"},
			"darwin":  {"amd64", "arm64"},
			"windows": {"amd64", "arm64"},
		},
	},
	BinarySlipstreamServer: {
		Type:          BinarySlipstreamServer,
		EnvVar:        "DNSTM_SLIPSTREAM_SERVER_PATH",
		URLPattern:    "https://github.com/net2share/slipstream-rust-build/releases/download/{version}/slipstream-server-{os}-{arch}",
		ChecksumURL:   "https://github.com/net2share/slipstream-rust-build/releases/download/{version}/SHA256SUMS",
		PinnedVersion: "v2026.12.24.1",
		Platforms: map[string][]string{
			"linux": {"amd64", "arm64"},
		},
	},
	BinarySSServer: {
		Type:          BinarySSServer,
		EnvVar:        "DNSTM_SSSERVER_PATH",
		URLPattern:    "https://github.com/shadowsocks/shadowsocks-rust/releases/download/{version}/shadowsocks-{version}.{ssarch}.tar.xz",
		ChecksumURL:   "https://github.com/shadowsocks/shadowsocks-rust/releases/download/{version}/shadowsocks-{version}.{ssarch}.tar.xz.sha256",
		PinnedVersion: "v1.25.0",
		SHA256:        shadowsocksSHA256,
		Archive:       true,
		Platforms: map[string][]string{
			"linux":  {"amd64", "arm64"},
			"darwin": {"amd64", "arm64"},
		},
	},
	BinarySSHTunUser: {
		Type:          BinarySSHTunUser,
		EnvVar:        "DNSTM_SSHTUN_USER_PATH",
		URLPattern:    "https://github.com/net2share/sshtun-user/releases/download/{version}/sshtun-user-linux-{rarch}",
		ChecksumURL:   "https://github.com/net2share/sshtun-user/releases/download/{version}/SHA256SUMS",
		PinnedVersion: "v0.3.17",
		Platforms: map[string][]string{
			"linux": {"amd64", "arm64", "386", "arm"},
		},
	},
	BinaryVayDNSServer: {
		Type:          BinaryVayDNSServer,
		EnvVar:        "DNSTM_VAYDNS_SERVER_PATH",
		URLPattern:    "https://github.com/net2share/vaydns/releases/download/{version}/vaydns-server-{os}-{rarch}{ext}",
		ChecksumURL:   "https://github.com/net2share/vaydns/releases/download/{version}/vaydns-server-{os}-{rarch}.sha256",
		PinnedVersion: "v0.4.2",
		Platforms: map[string][]string{
			"linux":   {"amd64", "arm64", "386", "arm"},
			"darwin":  {"amd64", "arm64"},
			"windows": {"amd64"},
		},
	},

	// Client binaries - for testing, except vaydns-client, whose version is
	// the one of vaydns-server
	BinaryDNSTTClient: {
		Type:          BinaryDNSTTClient,
		EnvVar:        "DNSTM_TEST_DNSTT_CLIENT_PATH",
		URLPattern:    "https://github.com/net2share/dnstt/releases/download/{version}/dnstt-client-{os}-{arch}{ext}",
		ChecksumURL:   "https://github.com/net2share/dnstt/releases/download/{version}/checksums.sha256",
		PinnedVersion: "v1.20260501.0",
		Platforms: map[string][]string{
			"linux":   {"amd64", "arm64"},
			"darwin":  {"amd64", "arm64"},
			"windows": {"amd64", "arm64"},
		},
	},
	BinarySlipstreamClient: {
		Type:          BinarySlipstreamClient,
		EnvVar:        "DNSTM_TEST_SLIPSTREAM_CLIENT_PATH",
		URLPattern:    "https://github.com/net2share/slipstream-rust-build/releases/download/{version}/slipstream-client-{os}-{arch}",
		ChecksumURL:   "https://github.com/net2share/slipstream-rust-build/releases/download/{version}/SHA256SUMS",
		PinnedVersion: "v2026.12.24.1",
		Platforms: map[string][]string{
			"linux": {"amd64", "arm64"},
		},
	},
	BinarySSLocal: {
		Type:          BinarySSLocal,
		EnvVar:        "DNSTM_TEST_SSLOCAL_PATH",
		URLPattern:    "https://github.com/shadowsocks/shadowsocks-rust/releases/download/{version}/shadowsocks-{version}.{ssarch}.tar.xz",
		ChecksumURL:   "https://github.com/shadowsocks/shadowsocks-rust/releases/download/{version}/shadowsocks-{version}.{ssarch}.tar.xz.sha256",
		PinnedVersion: "v1.25.0",
		SHA256:        shadowsocksSHA256,
		Archive:       true,
		Platforms: map[string][]string{
			"linux":  {"amd64", "arm64"},
			"darwin": {"amd64", "arm64"},
		},
	},
	BinaryVayDNSClient: {
		Type:          BinaryVayDNSClient,
		EnvVar:        "DNSTM_TEST_VAYDNS_CLIENT_PATH",
		URLPattern:    "https://github.com/net2share/vaydns/releases/download/{version}/vaydns-client-{os}-{rarch}{ext}",
		ChecksumURL:   "https://github.com/net2share/vaydns/releases/download/{version}/vaydns-client-{os}-{rarch}.sha256",
		PinnedVersion: "v0.4.2",
		OnDemand:      true,
		Platforms: map[string][]string{
			"linux":   {"amd64", "arm64", "386", "arm"},
			"darwin":  {"amd64", "arm64"},
			"windows": {"amd64"},
		},
	},
}

func init() {
	// Populate arch mappings for shadowsocks binaries (static).
	for _, bt := range []BinaryType{BinarySSServer, BinarySSLocal} {
		def := DefaultBinaries[bt]
		def.archMappings = shadowsocksArchMappings
		DefaultBinaries[bt] = def
	}
	for _, bt := range []BinaryType{BinarySSHTunUser, BinaryVayDNSServer, BinaryVayDNSClient} {
		def := DefaultBinaries[bt]
		def.archMappings = releaseArchMappings
		DefaultBinaries[bt] = def
	}
}

// IsAtLeast tells whether the program at path, asked with -v, says that it has
// this version or a newer one.
func IsAtLeast(path, version string) bool {
	out, err := syscmd.Command(path, "-v").Output()
	return err == nil && binman.CompareVersions(strings.TrimSpace(string(out)), version) >= 0
}

// CPUSupported reports whether this CPU runs the 32-bit ARM release builds,
// which are GOARM=7 and need VFPv3, as Go itself checks at start. A dnstm
// built for an older ARM must not install them: they would die at once.
func CPUSupported() bool {
	return runtime.GOARCH != "arm" || cpu.ARM.HasVFPv3
}

// Platform names this machine as the docs and releases do, e.g. linux/armv7.
func Platform() string {
	if !CPUSupported() {
		return runtime.GOOS + "/arm without VFPv3"
	}
	return runtime.GOOS + "/" + ReleaseArch()
}

// ReleaseArch names this machine's architecture as net2share's releases do,
// dnstm's own included.
func ReleaseArch() string {
	if a, ok := releaseArchMappings["rarch"][runtime.GOOS+"/"+runtime.GOARCH]; ok {
		return a
	}
	return runtime.GOARCH
}

// toBinmanDef converts a local BinaryDef to a binman.BinaryDef.
func toBinmanDef(def BinaryDef) binman.BinaryDef {
	archiveType := ""
	if def.Archive {
		archiveType = "tar.xz"
	}
	return binman.BinaryDef{
		Name:          string(def.Type),
		EnvOverride:   def.EnvVar,
		URLPattern:    def.URLPattern,
		PinnedVersion: def.PinnedVersion,
		ArchiveType:   archiveType,
		ChecksumURL:   def.ChecksumURL,
		SHA256:        def.SHA256,
		Platforms:     def.Platforms,
		ArchMappings:  def.archMappings,
	}
}

const (
	// DefaultInstallDir is the default directory for production binaries.
	DefaultInstallDir = "/usr/local/bin"
	// DnstmPath is where dnstm is installed. Units refer to this path, so
	// installs and self-updates write here whatever binary is running.
	DnstmPath = DefaultInstallDir + "/dnstm"
	// DefaultTestBinDir is the default directory for test binaries.
	DefaultTestBinDir = "tests/.testbin"
)

// RunOnly is the mode of the programs that the services run, dnstm included:
// every user can run them, and only root can read them. The kernel then keeps
// their processes closed to other processes of the same user.
const RunOnly = 0711

// CanRunOnly reports whether programs with this mode run here. They do not if
// an emulator runs them, such as in a container for another CPU: it has to read
// them as the user of the service. It is replaced in tests.
var CanRunOnly = sync.OnceValue(func() bool {
	if os.Geteuid() != 0 {
		return true // only root can try it, and only root changes servers
	}
	path, err := exec.LookPath("true")
	if err != nil {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	f, err := os.CreateTemp(DefaultInstallDir, ".dnstm-try-*")
	if err != nil {
		return false
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err := errors.Join(err, f.Chmod(RunOnly), f.Close()); err != nil {
		return false
	}
	cmd := exec.Command(f.Name())
	cmd.Args = []string{"true"} // one program can be many, and looks at its name
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65534, Gid: 65534}}
	return cmd.Run() == nil
})

// programMode returns the mode of a program after its download.
func programMode(binType BinaryType) os.FileMode {
	if slices.Contains(Managed, binType) && binType != BinarySSHTunUser && CanRunOnly() {
		return RunOnly
	}
	return 0755
}

// MakeRunOnly gives the installed program at path the mode RunOnly, if it runs
// with it. A link stays as it is, as it is the admin's, and so does a script,
// which must be readable to run.
func MakeRunOnly(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() == RunOnly {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	start := make([]byte, 4)
	if _, err := io.ReadFull(f, start); err != nil || string(start) != "\x7fELF" || !CanRunOnly() {
		return nil
	}
	return f.Chmod(RunOnly)
}

// Manager handles binary resolution and downloading.
type Manager struct {
	bm *binman.Manager
}

// NewManager creates a new binary manager with a specific directory.
func NewManager(binDir string) *Manager {
	return &Manager{
		bm: binman.NewManager(binDir),
	}
}

// NewDefaultManager creates a binary manager that auto-detects the environment.
// In test mode, uses tests/.testbin. In production, uses /usr/local/bin.
func NewDefaultManager() *Manager {
	if isTestEnvironment() {
		return NewManager(getTestBinDir())
	}
	return NewManager(DefaultInstallDir)
}

// isTestEnvironment reports whether this is a test binary built by go test.
func isTestEnvironment() bool {
	return testing.Testing()
}

// getTestBinDir finds the test binary directory by looking for go.mod.
func getTestBinDir() string {
	dir, _ := os.Getwd()
	for dir != "/" {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return filepath.Join(dir, DefaultTestBinDir)
		}
		dir = filepath.Dir(dir)
	}
	return DefaultTestBinDir
}

// GetPath returns the path to an existing binary. Does NOT download.
func (m *Manager) GetPath(binType BinaryType) (string, error) {
	def, ok := DefaultBinaries[binType]
	if !ok {
		return "", fmt.Errorf("unknown binary type: %s", binType)
	}

	bd := toBinmanDef(def)
	if !m.bm.IsPlatformSupported(bd) || !CPUSupported() {
		return "", fmt.Errorf("binary %s not supported on %s", binType, Platform())
	}

	return m.bm.ResolvePath(bd)
}

// EnsureInstalled ensures a binary is available, downloading if necessary.
func (m *Manager) EnsureInstalled(binType BinaryType) (string, error) {
	if path, err := m.GetPath(binType); err == nil {
		return path, nil
	}
	if err := m.DownloadVersion(binType, DefaultBinaries[binType].PinnedVersion); err != nil {
		return "", fmt.Errorf("failed to install %s: %w", binType, err)
	}
	return m.GetPath(binType)
}

// DownloadVersion downloads a specific version of a binary, replacing any existing one.
func (m *Manager) DownloadVersion(binType BinaryType, version string) error {
	def, ok := DefaultBinaries[binType]
	if !ok {
		return fmt.Errorf("unknown binary type: %s", binType)
	}

	bd := toBinmanDef(def)
	if !m.bm.IsPlatformSupported(bd) || !CPUSupported() {
		return fmt.Errorf("binary %s not supported on %s", binType, Platform())
	}

	if err := m.bm.Download(bd, version, nil); err != nil {
		return err
	}
	// The download keeps the mode of the file it replaces.
	return os.Chmod(m.InstalledPath(binType), programMode(binType))
}

// InstalledPath is where DownloadVersion and EnsureInstalled put binType,
// whatever its environment override names.
func (m *Manager) InstalledPath(binType BinaryType) string {
	return filepath.Join(m.bm.BinDir(), string(binType))
}

// EnsureDir creates the binary directory if it doesn't exist.
func (m *Manager) EnsureDir() error {
	return m.bm.EnsureDir()
}

// IsSupported reports whether binType has a build for this platform.
func IsSupported(binType BinaryType) bool {
	def, ok := DefaultBinaries[binType]
	if !ok {
		return false
	}
	if !CPUSupported() {
		return false
	}
	if def.Platforms == nil {
		return true
	}
	// As binman: an OS listed without architectures means all of them.
	arches, ok := def.Platforms[runtime.GOOS]
	return ok && (arches == nil || slices.Contains(arches, runtime.GOARCH))
}

// ServerBinaries returns definitions of the binaries that every server gets,
// if they have a build for this platform.
func ServerBinaries() []BinaryDef {
	return slices.DeleteFunc(ManagedBinaries(), func(def BinaryDef) bool { return def.OnDemand })
}

// ManagedBinaries returns definitions of the Managed binaries that have a build
// for this platform.
func ManagedBinaries() []BinaryDef {
	var defs []BinaryDef
	for _, bt := range Managed {
		if IsSupported(bt) {
			defs = append(defs, DefaultBinaries[bt])
		}
	}
	return defs
}
