package reversesvc

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/golden"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/reverse"
	"github.com/net2share/dnstm/internal/service"
)

func TestUnitText(t *testing.T) {
	for name, tunnelUnit := range map[string]string{"inside": "dnstm-tag", "outside": ""} {
		text, err := service.RenderUnit(unit("tag", tunnelUnit))
		if err != nil {
			t.Fatal(err)
		}
		golden.Check(t, name+".service", text)
	}
}

// useRunDir points runDir at a temporary directory that has the ones of tags.
func useRunDir(t *testing.T, tags ...string) {
	t.Helper()
	old := runDir
	t.Cleanup(func() { runDir = old })
	runDir = t.TempDir()
	for _, tag := range tags {
		if err := os.Mkdir(filepath.Dir(StatePath(tag)), 0755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestState(t *testing.T) {
	useRunDir(t, "tag")
	if s, err := ReadState("tag"); err == nil {
		t.Errorf("a missing file: %+v", s)
	}
	since := time.Now().Truncate(time.Second)
	want := &State{Number: 1<<64 - 1, Resolver: "8.8.8.8", Problem: "no answer", Since: since}
	if err := want.write("tag"); err != nil {
		t.Fatal(err)
	}
	got, err := ReadState("tag")
	if err != nil || got.Number != want.Number || got.Resolver != want.Resolver || got.Problem != want.Problem || !got.Since.Equal(since) {
		t.Errorf("%+v, %v", got, err)
	}
	want = &State{Servers: []reverse.Server{{Number: 7, Since: since, Main: true}}}
	if err := want.write("tag"); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadState("tag"); err != nil || len(got.Servers) != 1 || !got.Servers[0].Main || Number(got.Servers[0].Number) != "0000000000000007" {
		t.Errorf("%+v, %v", got, err)
	}
	if fi, err := os.Stat(StatePath("tag")); err != nil || fi.Mode().Perm() != 0600 {
		t.Errorf("%v, %v", fi, err)
	}
}

// Root reads what the dnstm user can write.
func TestStateIsNotTrusted(t *testing.T) {
	useRunDir(t, "tag")
	path := StatePath("tag")
	if err := os.WriteFile(path, []byte(`{"resolver":"\u001b[2J8.8.8.8\n","problem":"a\u0007b\u009bc d"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if s, err := ReadState("tag"); err != nil || s.Resolver != "[2J8.8.8.8" || s.Problem != "abc d" {
		t.Errorf("%+v, %v", s, err)
	}
	if err := os.WriteFile(path, []byte("root:x:0:0"), 0600); err != nil {
		t.Fatal(err)
	}
	if s, err := ReadState("tag"); err == nil {
		t.Errorf("not JSON: %+v", s)
	}
	if err := os.WriteFile(path, []byte("{}"+strings.Repeat(" ", maxState)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadState("tag"); err == nil {
		t.Error("a huge file")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0755); err != nil {
		t.Fatal(err)
	}
	if s, err := ReadState("tag"); err == nil {
		t.Errorf("a directory: %+v", s)
	}
}

// fakeClient is the environment variable that makes this program behave as
// vaydns-client, with the address of the inside server.
const fakeClient = "DNSTM_TEST_REVERSE_STREAMS"

func TestMain(m *testing.M) {
	if inside := os.Getenv(fakeClient); inside != "" {
		runFakeClient(inside)
		return
	}
	os.Exit(m.Run())
}

func runFakeClient(inside string) {
	ln, err := net.Listen("tcp", os.Args[slices.Index(os.Args, "-listen")+1])
	if err != nil {
		os.Exit(1)
	}
	for {
		a, err := ln.Accept()
		if err != nil {
			os.Exit(1)
		}
		b, err := net.Dial("tcp", inside)
		if err != nil {
			a.Close()
			continue
		}
		go func() { io.Copy(a, b); a.Close() }()
		go func() { io.Copy(b, a); b.Close() }()
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// serve runs Serve until the returned func is called.
func serve(t *testing.T, cfg *config.Config, tag string) (stop func()) {
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, cfg, tag) }()
	return func() {
		t.Helper()
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("%s: %v at the end", tag, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s does not end", tag)
		}
	}
}

// waitState waits until the state of tag is as wanted.
func waitState(t *testing.T, tag string, wanted func(*State) bool) *State {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		s, err := ReadState(tag)
		if err == nil && wanted(s) {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %+v, %v", tag, s, err)
		}
	}
}

// Both sides together, with a stand-in for the DNS tunnel.
func TestServe(t *testing.T) {
	if _, err := os.Stat("/proc/net/tcp"); err != nil {
		t.Skip(err)
	}
	if !binary.CPUSupported() {
		t.Skip("no vaydns-client for this CPU")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	address := func() string {
		port, err := proxy.FindAvailablePort()
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("127.0.0.1:%d", port)
	}
	key := strings.Repeat("0a", reverse.SecretSize)
	b := config.BackendConfig{Tag: "own", Type: config.BackendReverse, Address: address(), Reverse: &config.ReverseConfig{Secret: key, Proxy: address(), User: "me", Password: "pw1"}}
	cfg := &config.Config{
		Backends: []config.BackendConfig{b},
		Tunnels:  []config.TunnelConfig{{Tag: "way-out", Transport: config.TransportVayDNS, Backend: "own", Domain: "r.example.com"}},
		Exits:    []config.ExitConfig{{Tag: "home", Domain: "r.example.com", PubKey: key, Secret: key, Resolvers: []string{"192.0.2.1"}}},
	}
	t.Setenv(binary.DefaultBinaries[binary.BinaryVayDNSClient].EnvVar, self)
	t.Setenv(fakeClient, b.Address)
	useRunDir(t, "way-out", "home")

	var logged syncBuffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	stopInside := serve(t, cfg, "way-out")
	waitState(t, "way-out", func(s *State) bool { return len(s.Servers) == 0 })
	stopOutside := serve(t, cfg, "home")
	out := waitState(t, "home", func(s *State) bool { return s.Problem == "" && s.Resolver == "192.0.2.1" })
	if out.First {
		t.Error("it works, but still counts as the first moment")
	}
	in := waitState(t, "way-out", func(s *State) bool { return len(s.Servers) == 1 })
	if s := in.Servers[0]; s.Number != out.Number || !s.Main || out.Since.IsZero() {
		t.Errorf("inside %+v, outside %+v", in, out)
	}

	// ask sends what a program does, and expects the answers from the proxy.
	ask := func(what string, steps ...string) {
		t.Helper()
		c, err := net.Dial("tcp", b.Reverse.Proxy)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(10 * time.Second))
		for i := 0; i < len(steps); i += 2 {
			c.Write([]byte(steps[i]))
			got := make([]byte, len(steps[i+1]))
			if _, err := io.ReadFull(c, got); err != nil || string(got) != steps[i+1] {
				t.Errorf("%s, step %d: %x, %v; want %x", what, i/2, got, err, steps[i+1])
				return
			}
		}
	}
	ask("without the login", "\x05\x01\x00", "\x05\xff")
	ask("wrong password", "\x05\x01\x02", "\x05\x02", "\x01\x02me\x03pw2", "\x01\x01")
	// The outside server refuses its own addresses: its answer comes back.
	ask("with the login", "\x05\x02\x00\x02", "\x05\x02", "\x01\x02me\x03pw1", "\x01\x00", "\x05\x01\x00\x01\x7f\x00\x00\x01\x00\x50", "\x05\x02")

	stopOutside() // with a goodbye
	waitState(t, "way-out", func(s *State) bool { return len(s.Servers) == 0 })
	// The log has every change of the state.
	stopOutside = serve(t, cfg, "home")
	in = waitState(t, "way-out", func(s *State) bool { return len(s.Servers) == 1 })
	waitState(t, "home", func(s *State) bool { return s.Problem == "" && s.Number == in.Servers[0].Number })
	stopOutside()
	waitState(t, "way-out", func(s *State) bool { return len(s.Servers) == 0 })
	for text, want := range map[string]int{"servers connected: 1, in use: ": 2, "no server is connected": 2, "the tunnel works, through 192.0.2.1": 2} {
		if n := strings.Count(logged.String(), text); n < want {
			t.Errorf("%q is %d times in the log, want at least %d", text, n, want)
		}
	}
	stopInside()
	if c, err := net.Dial("tcp", b.Reverse.Proxy); err == nil {
		c.Close()
		t.Error("the proxy still listens")
	}
}

// A change of the server in use is one of the state, so it is always logged.
func TestLogs(t *testing.T) {
	var logged syncBuffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	logf := newLogf()
	for i := range 3 {
		logf(reverse.LogMain, "main %d.", i)
		logf(change, "change %d.", i)
		logf("other", "other %d.", i)
	}
	for text, want := range map[string]int{"[reverse] main ": 3, "[reverse] change ": 3, "[reverse] other ": 1} {
		if n := strings.Count(logged.String(), text); n != want {
			t.Errorf("%q is %d times in the log, want %d", text, n, want)
		}
	}
}

// Right after the start, no answer is no problem yet.
func TestServeOutsideFirstState(t *testing.T) {
	if !binary.CPUSupported() {
		t.Skip("no vaydns-client for this CPU")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(binary.DefaultBinaries[binary.BinaryVayDNSClient].EnvVar, self)
	t.Setenv(fakeClient, "127.0.0.1:1") // nothing listens there
	key := strings.Repeat("0a", reverse.SecretSize)
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	var states []State
	if err := serveOutside(ctx, &config.ExitConfig{Tag: "home", Domain: "r.example.com", PubKey: key, Secret: key}, func(string, string, ...any) {}, func(s *State) {
		states = append(states, *s)
		stop()
	}); err != nil {
		t.Fatal(err)
	}
	if len(states) == 0 || !states[0].First || states[0].Problem == "" || states[0].Resolver == "" {
		t.Errorf("%+v", states)
	}
}

// The tunnel's service starts as soon as the address for its streams is in use.
// So that one comes last: if another program holds the proxy's port, it is
// never opened.
func TestServeOrder(t *testing.T) {
	useRunDir(t, "way-out")
	var taken []string
	for range 2 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		taken = append(taken, ln.Addr().String())
	}
	cfg := &config.Config{Backends: []config.BackendConfig{{Tag: "own", Type: config.BackendReverse, Address: taken[0],
		Reverse: &config.ReverseConfig{Secret: strings.Repeat("0a", reverse.SecretSize), Proxy: taken[1]}}},
		Tunnels: []config.TunnelConfig{{Tag: "way-out", Backend: "own"}}}
	if err := Serve(t.Context(), cfg, "way-out"); err == nil || !strings.Contains(err.Error(), taken[1]) {
		t.Errorf("%v, want the proxy's address %s first", err, taken[1])
	}
}

func TestServeRefuses(t *testing.T) {
	cfg := &config.Config{Backends: []config.BackendConfig{{Tag: "own", Type: config.BackendReverse, Address: "127.0.0.1:2000",
		Reverse: &config.ReverseConfig{Secret: strings.Repeat("0a", reverse.SecretSize), Proxy: "0.0.0.0:1080"}}},
		Tunnels: []config.TunnelConfig{{Tag: "way-out", Backend: "own"}}}
	half := cfg.Backends[0]
	half.Tag, half.Reverse = "half", &config.ReverseConfig{Secret: half.Reverse.Secret, Proxy: "127.0.0.1:1080", User: "me"}
	cfg.Backends = append(cfg.Backends, half)
	cfg.Tunnels = append(cfg.Tunnels, config.TunnelConfig{Tag: "half-login", Backend: "half"})
	for tag, want := range map[string]string{"half-login": "reverse.password is required", "way-out": "must be a loopback address", "gone": "no such reverse tunnel"} {
		if err := Serve(t.Context(), cfg, tag); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", tag, err, want)
		}
	}
}
