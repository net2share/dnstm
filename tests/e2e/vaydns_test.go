package e2e

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/net2share/dnstm/internal/keys"
)

func TestVayDNS_LocalMode(t *testing.T) {
	for _, tt := range []struct {
		name string
		args []string // for the server and the client
	}{
		{"native", nil},
		{"dnstt-compat", []string{"-dnstt-compat"}},
		{"record type", []string{"-record-type", "cname"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := NewE2EEnv(t)
			priv, pub := filepath.Join(env.ConfigDir, "server.key"), filepath.Join(env.ConfigDir, "server.pub")
			pubKey, err := keys.Generate(priv, pub)
			if err != nil {
				t.Fatalf("failed to generate keys: %v", err)
			}
			dnsPort, err := env.AllocatePort()
			if err != nil {
				t.Fatalf("failed to allocate DNS port: %v", err)
			}
			clientPort, err := env.AllocatePort()
			if err != nil {
				t.Fatalf("failed to allocate client port: %v", err)
			}
			socksPort := env.StartSOCKSServer(t)

			start := func(name string, args ...string) {
				t.Helper()
				cmd := exec.Command(env.GetBinaryPath(name), append(args, tt.args...)...)
				if err := cmd.Start(); err != nil {
					t.Fatalf("failed to start %s: %v", name, err)
				}
				env.Processes = append(env.Processes, cmd)
			}
			start("vaydns-server",
				"-udp", "127.0.0.1:"+itoa(dnsPort),
				"-privkey-file", priv,
				"-domain", "test.example.com",
				"-upstream", "127.0.0.1:"+itoa(socksPort))
			if err := env.WaitForUDPPort(dnsPort, 5*time.Second); err != nil {
				t.Fatalf("vaydns-server failed to start: %v", err)
			}
			start("vaydns-client",
				"-udp", "127.0.0.1:"+itoa(dnsPort),
				"-pubkey", pubKey,
				"-domain", "test.example.com",
				"-listen", "127.0.0.1:"+itoa(clientPort))
			if err := env.WaitForPort(clientPort, 10*time.Second); err != nil {
				t.Fatalf("vaydns-client failed to start: %v", err)
			}
			if err := env.TestSOCKSProxy("127.0.0.1:" + itoa(clientPort)); err != nil {
				t.Errorf("SOCKS proxy test failed: %v", err)
			}
		})
	}
}
