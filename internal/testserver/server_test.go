package testserver

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/handlers"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/syscmd"
	"github.com/net2share/dnstm/internal/transport"
)

func newWithDNSTT(t *testing.T) *Server {
	t.Helper()
	if err := transport.Available(config.TransportDNSTT); err != nil {
		t.Skip(err)
	}
	return New(t)
}

// must runs a handler that has to succeed without a warning.
func must(t *testing.T, s *Server, handler actions.Handler, values map[string]any, args ...string) *Output {
	t.Helper()
	out, err := s.Run(handler, values, args...)
	if err != nil {
		t.Fatalf("%v\noutput: %s\ncalls: %s", err, strings.Join(out.Lines, "\n"), strings.Join(s.Calls, "\n"))
	}
	if len(out.Warnings) > 0 {
		t.Fatalf("warnings: %q", out.Warnings)
	}
	return out
}

func wantUnit(t *testing.T, s *Server, name string, want Unit) {
	t.Helper()
	if got := s.Units[name]; got != want {
		t.Errorf("%s = %+v, want %+v", name, got, want)
	}
}

func wantText(t *testing.T, text, want string) {
	t.Helper()
	if !strings.Contains(text, want) {
		t.Errorf("no %q in:\n%s", want, text)
	}
}

// TestHandlersOnServer takes a server through a tunnel's life, to show that
// the hooks are enough to run the handlers away from the real system.
func TestHandlersOnServer(t *testing.T) {
	s := newWithDNSTT(t)
	if err := router.Initialize(); err != nil {
		t.Fatal(err)
	}
	if err := proxy.CreateService(); err != nil {
		t.Fatal(err)
	}
	if err := proxy.Start(); err != nil {
		t.Fatal(err)
	}
	running, stopped := Unit{Running: true, Enabled: true}, Unit{}

	add := func(tag string) {
		t.Helper()
		must(t, s, handlers.HandleTunnelAdd, map[string]any{
			"transport": "dnstt", "backend": "socks", "domain": tag + ".example.com", "tag": tag,
		})
	}
	add("one")
	wantUnit(t, s, "dnstm-one", running)
	wantText(t, s.Unit("dnstm-one"), `ExecStart="/usr/local/bin/dnstt-server" "-udp" "`+IP+`:53"`)
	if got, want := s.Owners["/etc/dnstm/tunnels/one"], (Owner{990, 990}); got != want {
		t.Errorf("tunnel directory's owner = %v, want %v", got, want)
	}

	add("two")
	wantUnit(t, s, "dnstm-one", running)
	wantUnit(t, s, "dnstm-two", stopped)

	must(t, s, handlers.HandleRouterSwitch, map[string]any{"tag": "two"})
	wantUnit(t, s, "dnstm-one", stopped)
	wantUnit(t, s, "dnstm-two", running)
	wantText(t, s.Unit("dnstm-one"), `"-udp" "127.0.0.1:`)
	wantText(t, s.Unit("dnstm-two"), `"-udp" "`+IP+`:53"`)

	must(t, s, handlers.HandleRouterMode, nil, "multi")
	for _, name := range []string{"dnstm-one", "dnstm-two", "dnstm-dnsrouter"} {
		wantUnit(t, s, name, running)
	}
	wantText(t, s.Unit("dnstm-two"), `"-udp" "127.0.0.1:`)

	s.Calls = nil
	must(t, s, handlers.HandleBackendAuth, map[string]any{"tag": "socks", "user": "user1", "password": "password1"})
	wantText(t, s.ReadFile("/etc/dnstm/config.json"), `"password": "password1"`)
	if !slices.Contains(s.Calls, "systemctl restart dnstm-socks") {
		t.Errorf("the proxy was not restarted: %q", s.Calls)
	}
	if got, want := s.Owners["/etc/dnstm/config.json"], (Owner{-1, 990}); got != want {
		t.Errorf("config's owner = %v, want %v", got, want)
	}
}

// TestFailedSwitchIsUndone has a program hold port 53.
func TestFailedSwitchIsUndone(t *testing.T) {
	s := newWithDNSTT(t)
	if err := router.Initialize(); err != nil {
		t.Fatal(err)
	}
	must(t, s, handlers.HandleTunnelAdd, map[string]any{
		"transport": "dnstt", "backend": "ssh", "domain": "one.example.com", "tag": "one",
	})
	before := s.Unit("dnstm-one")

	s.UsedPorts[53] = true
	s.Commands["ss"] = func(...string) (string, int) { return "", 0 }
	if _, err := s.Run(handlers.HandleRouterMode, nil, "multi"); err == nil || !strings.Contains(err.Error(), "previous state restored") {
		t.Errorf("err = %v, want the previous state restored", err)
	}
	wantUnit(t, s, "dnstm-one", Unit{Running: true, Enabled: true})
	if after := s.Unit("dnstm-one"); after != before {
		t.Errorf("unit = %s\nwant %s", after, before)
	}
	wantText(t, s.ReadFile("/etc/dnstm/config.json"), `"mode": "single"`)
}

// TestServerEnds checks that New leaves nothing behind.
func TestServerEnds(t *testing.T) {
	paths := func() []string {
		return []string{
			config.ConfigDir, config.TunnelsDir, config.LockPath, service.UnitDir, binary.DnstmPath,
			config.BackendTypeRegistry[config.BackendSOCKS].Binary,
		}
	}
	before := paths()
	t.Run("server", func(t *testing.T) {
		s := New(t)
		for _, p := range paths() {
			if !strings.HasPrefix(p, s.Root+"/") {
				t.Errorf("%s is not under the server's root", p)
			}
		}
	})
	if after := paths(); !slices.Equal(after, before) {
		t.Errorf("paths = %q, want %q", after, before)
	}
	if err := syscmd.Command("true").Run(); err == nil {
		t.Error("a test without a server can run commands")
	}
}

// TestDownloads checks that nothing is downloaded unless the test says how.
func TestDownloads(t *testing.T) {
	s := newWithDNSTT(t)
	path := binary.NewDefaultManager().InstalledPath(binary.BinaryDNSTTServer)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := binary.NewDefaultManager().EnsureInstalled(binary.BinaryDNSTTServer); err == nil {
		t.Error("EnsureInstalled succeeded without a DownloadHook")
	}
	binary.DownloadHook = func(b binary.BinaryType, _ string) error { s.AddBinary(string(b)); return nil }
	defer func() { binary.DownloadHook = nil }()
	if got, err := binary.NewDefaultManager().EnsureInstalled(binary.BinaryDNSTTServer); err != nil || got != path {
		t.Errorf("EnsureInstalled = %q, %v, want %q", got, err, path)
	}
}
