package binary

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestGetPath_EnvVarOverride(t *testing.T) {
	if !CPUSupported() {
		t.Skip("no builds for this CPU")
	}
	mgr := NewManager(t.TempDir())

	// Create a fake binary
	tmpFile := t.TempDir() + "/fake-binary"
	if err := os.WriteFile(tmpFile, []byte("fake"), 0755); err != nil {
		t.Fatal(err)
	}

	// Set env var
	// VayDNS has builds for every platform dnstm supports.
	t.Setenv("DNSTM_TEST_VAYDNS_CLIENT_PATH", tmpFile)

	path, err := mgr.GetPath(BinaryVayDNSClient)
	if err != nil {
		t.Fatalf("GetPath failed: %v", err)
	}

	if path != tmpFile {
		t.Errorf("Expected %s, got %s", tmpFile, path)
	}
}

func TestMakeRunOnly(t *testing.T) {
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	for name, content := range map[string]string{"program": "\x7fELF...", "linked": "\x7fELF...", "script": "#!/bin/sh\n", "empty": ""} {
		if err := os.WriteFile(path(name), []byte(content), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("linked", path("link")); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]os.FileMode{"program": RunOnly, "link": 0755, "script": 0755, "empty": 0755} {
		for range 2 {
			if err := MakeRunOnly(path(name)); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
		if fi, err := os.Stat(path(name)); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v, %v; want %o", name, fi.Mode(), err, want)
		}
	}
	if err := MakeRunOnly(path("missing")); err != nil {
		t.Errorf("missing: %v", err)
	}

	defer func(old func() bool) { CanRunOnly = old }(CanRunOnly)
	CanRunOnly = func() bool { return false } // such as with an emulator
	if err := MakeRunOnly(path("linked")); err != nil {
		t.Error(err)
	}
	if fi, err := os.Stat(path("linked")); err != nil || fi.Mode().Perm() != 0755 || programMode(BinaryVayDNSServer) != 0755 {
		t.Errorf("where such programs do not run: %v, %v", fi.Mode(), err)
	}
}

func TestToBinmanDef(t *testing.T) {
	// Test that toBinmanDef correctly converts local BinaryDef to binman.BinaryDef
	def := DefaultBinaries[BinaryDNSTTClient]
	bd := toBinmanDef(def)

	if bd.Name != string(BinaryDNSTTClient) {
		t.Errorf("Name = %s, want %s", bd.Name, string(BinaryDNSTTClient))
	}
	if bd.EnvOverride != def.EnvVar {
		t.Errorf("EnvOverride = %s, want %s", bd.EnvOverride, def.EnvVar)
	}
	if bd.URLPattern != def.URLPattern {
		t.Errorf("URLPattern = %s, want %s", bd.URLPattern, def.URLPattern)
	}
}

func TestToBinmanDef_Archive(t *testing.T) {
	def := DefaultBinaries[BinarySSServer]
	bd := toBinmanDef(def)

	if bd.ArchiveType != "tar.xz" {
		t.Errorf("ArchiveType = %s, want tar.xz", bd.ArchiveType)
	}
}

func TestArchMappings_Shadowsocks(t *testing.T) {
	def := DefaultBinaries[BinarySSServer]
	if def.archMappings == nil {
		t.Fatal("SSServer archMappings should be populated by init()")
	}

	ssarch, ok := def.archMappings["ssarch"]
	if !ok {
		t.Fatal("SSServer should have ssarch mapping")
	}

	expected := map[string]string{
		"linux/amd64":  "x86_64-unknown-linux-musl",
		"linux/arm64":  "aarch64-unknown-linux-musl",
		"darwin/amd64": "x86_64-apple-darwin",
		"darwin/arm64": "aarch64-apple-darwin",
	}

	for platform, want := range expected {
		if got := ssarch[platform]; got != want {
			t.Errorf("ssarch[%s] = %s, want %s", platform, got, want)
		}
	}
}

func TestServerBinaries(t *testing.T) {
	var got []BinaryType
	for _, def := range ServerBinaries() {
		got = append(got, def.Type)
	}
	want := map[string][]BinaryType{
		"linux/amd64": {BinaryDNSTTServer, BinarySlipstreamServer, BinarySSServer, BinarySSHTunUser, BinaryVayDNSServer},
		"linux/arm64": {BinaryDNSTTServer, BinarySlipstreamServer, BinarySSServer, BinarySSHTunUser, BinaryVayDNSServer},
		"linux/386":   {BinarySSHTunUser, BinaryVayDNSServer},
		"linux/arm":   {BinarySSHTunUser, BinaryVayDNSServer},
	}[runtime.GOOS+"/"+runtime.GOARCH]
	if want == nil || !CPUSupported() {
		t.Skipf("no expectations for %s", Platform())
	}
	if !slices.Equal(got, want) {
		t.Errorf("ServerBinaries() = %v, want %v", got, want)
	}
}

// vaydns-client is installed on some servers only, so ServerBinaries, which
// install downloads everywhere, does not have it. Both come from one release.
func TestManagedBinaries(t *testing.T) {
	if !CPUSupported() {
		t.Skip("no builds for this CPU")
	}
	n := len(ServerBinaries())
	if got := ManagedBinaries(); len(got) != n+1 || got[n].Type != BinaryVayDNSClient {
		t.Errorf("ManagedBinaries() = %v", got)
	}
	client, server := DefaultBinaries[BinaryVayDNSClient], DefaultBinaries[BinaryVayDNSServer]
	if client.PinnedVersion != server.PinnedVersion {
		t.Errorf("vaydns-client %s and vaydns-server %s", client.PinnedVersion, server.PinnedVersion)
	}
}

func TestChecksumURLs(t *testing.T) {
	for _, def := range ManagedBinaries() {
		if def.ChecksumURL == "" {
			t.Errorf("%s should have a ChecksumURL", def.Type)
		}
	}
}

func TestPlatformSupport(t *testing.T) {
	if !CPUSupported() {
		t.Skip("no builds for this CPU")
	}
	mgr := NewManager(t.TempDir())

	// VayDNS has builds for every platform dnstm supports. Not found is
	// expected here; not supported is not.
	_, err := mgr.GetPath(BinaryVayDNSClient)
	if err != nil && strings.Contains(err.Error(), "not supported") {
		t.Errorf("VayDNS should be supported on %s: %v", Platform(), err)
	}
}

func TestReleaseArchNames(t *testing.T) {
	// net2share releases name 32-bit ARM builds armv7; Go calls the
	// architecture arm.
	if got := releaseArchMappings["rarch"]["linux/arm"]; got != "armv7" {
		t.Errorf("linux/arm maps to %q, want armv7", got)
	}
}

// Every placeholder binman does not expand itself must have a mapping for
// each platform a binary lists, or its URL keeps the placeholder and 404s.
func TestEveryPlaceholderIsMapped(t *testing.T) {
	builtin := map[string]bool{"version": true, "os": true, "arch": true, "ext": true}
	placeholder := regexp.MustCompile(`\{(\w+)\}`)
	for bt, def := range DefaultBinaries {
		for _, pattern := range []string{def.URLPattern, def.ChecksumURL} {
			for _, m := range placeholder.FindAllStringSubmatch(pattern, -1) {
				name := m[1]
				if builtin[name] {
					continue
				}
				if def.archMappings[name] == nil {
					t.Errorf("%s: {%s} has no mapping", bt, name)
					continue
				}
				for goos, arches := range def.Platforms {
					for _, arch := range arches {
						if def.archMappings[name][goos+"/"+arch] == "" {
							t.Errorf("%s: {%s} does not map %s/%s", bt, name, goos, arch)
						}
					}
				}
			}
		}
	}
}

// Every server binary is pinned to a release, so install records it and
// update can replace it, and its URLs name that release.
func TestServerBinariesArePinned(t *testing.T) {
	for typ, def := range DefaultBinaries {
		if !strings.Contains(def.URLPattern, "{version}") || (def.ChecksumURL != "" && !strings.Contains(def.ChecksumURL, "{version}")) {
			t.Errorf("%s: URLs do not name the pinned release: %s %s", typ, def.URLPattern, def.ChecksumURL)
		}
		if def.PinnedVersion == "" || def.PinnedVersion == "latest" {
			t.Errorf("%s: not pinned (%q)", typ, def.PinnedVersion)
		}
	}
	if DefaultBinaries[BinaryDNSTTServer].ChecksumURL == "" {
		t.Error("dnstt-server has no checksum URL")
	}
}

// Every platform of a third-party binary needs a hash, or it cannot be
// installed there.
func TestShadowsocksSHA256(t *testing.T) {
	for _, bt := range []BinaryType{BinarySSServer, BinarySSLocal} {
		def := toBinmanDef(DefaultBinaries[bt])
		if def.PinnedVersion != "v1.25.0" {
			t.Errorf("%s is now %s: update shadowsocksSHA256 and this test", bt, def.PinnedVersion)
		}
		seen := map[string]bool{}
		for goos, arches := range def.Platforms {
			for _, arch := range arches {
				hash := def.SHA256[goos+"/"+arch]
				if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(hash) || seen[hash] {
					t.Errorf("%s on %s/%s: hash %q", bt, goos, arch, hash)
				}
				seen[hash] = true
			}
		}
	}
}
