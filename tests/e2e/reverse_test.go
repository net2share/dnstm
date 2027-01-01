package e2e

import (
	"context"
	"net"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/keys"
	"github.com/net2share/dnstm/internal/reverse"
	"github.com/net2share/dnstm/internal/socks"
)

// Both sides of a reverse tunnel, with the real VayDNS programs: the pinned
// vaydns-client must know the options that dnstm gives it.
func TestReverseTunnel(t *testing.T) {
	env := NewE2EEnv(t)
	priv := filepath.Join(env.ConfigDir, "server.key")
	pubKey, err := keys.Generate(priv, filepath.Join(env.ConfigDir, "server.pub"))
	if err != nil {
		t.Fatalf("failed to generate keys: %v", err)
	}
	dnsPort, err := env.AllocatePort()
	if err != nil {
		t.Fatalf("failed to allocate DNS port: %v", err)
	}
	listen := func() net.Listener {
		t.Helper()
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		return ln
	}
	streams, programs := listen(), listen()
	logf := func(_, format string, args ...any) { t.Logf(format, args...) }

	exit := &config.ExitConfig{Tag: "home", Domain: "r.example.com", PubKey: pubKey, Secret: strings.Repeat("0a", reverse.SecretSize),
		Resolvers: []string{"127.0.0.1:" + itoa(dnsPort), "tcp://127.0.0.1:" + itoa(dnsPort)}, RecordType: "txt", IdleTimeout: "10s", KeepAlive: "2s"}
	in := &reverse.Inside{Pool: reverse.Pool{Secret: exit.SecretBytes(), Logf: logf, Changed: func([]reverse.Server) {}}}
	go in.Serve(streams)
	proxy := &socks.Server{Dial: in.Dial, DialTimeout: reverse.DialTimeout, Logf: logf}
	go proxy.Serve(programs)
	t.Cleanup(func() { proxy.Close() })
	env.Start(exec.Command(env.GetBinaryPath("vaydns-server"), "-udp", "127.0.0.1:"+itoa(dnsPort), "-privkey-file", priv,
		"-domain", exit.Domain, "-upstream", streams.Addr().String()))
	if err := env.WaitForUDPPort(dnsPort, 5*time.Second); err != nil {
		t.Fatalf("vaydns-server failed to start: %v", err)
	}

	out, err := reverse.NewOutside(exit, env.GetBinaryPath("vaydns-client"))
	if err != nil {
		t.Fatal(err)
	}
	out.Args = append(out.Args, "-rps-per-resolver", "700") // as with one of Google's
	works := make(chan struct{}, 1)
	out.Logf = logf
	out.Changed = func(problem error) {
		if problem == nil {
			select {
			case works <- struct{}{}:
			default:
			}
		}
	}
	// The web server of the test is on loopback, which dnstm refuses.
	out.Dial = func(ctx context.Context, host, port string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	}
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() { out.Run(ctx); close(ended) }()
	defer func() { cancel(); <-ended }()
	select {
	case <-works:
	case <-time.After(20 * time.Second):
		t.Fatal("the tunnel does not work")
	}
	if err := env.TestSOCKSProxy(programs.Addr().String()); err != nil {
		t.Errorf("SOCKS proxy test failed: %v", err)
	}
}
