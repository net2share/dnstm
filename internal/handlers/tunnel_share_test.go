package handlers

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// sshTestServer accepts one SSH connection on 127.0.0.1 and accepts the
// password "good" for any user.
func sshTestServer(t *testing.T) string {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
			if string(p) == "good" {
				return nil, nil
			}
			return nil, errors.New("no")
		},
	}
	cfg.AddHostKey(signer)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				sc, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					c.Close()
					return
				}
				go ssh.DiscardRequests(reqs)
				for ch := range chans {
					ch.Reject(ssh.Prohibited, "")
				}
				sc.Close()
			}()
		}
	}()
	return l.Addr().String()
}

func TestValidateSSHAuth(t *testing.T) {
	addr := sshTestServer(t)
	if err := validateSSHPassword(addr, "u", "good"); err != nil {
		t.Errorf("good password: %v", err)
	}
	if err := validateSSHPassword(addr, "u", "bad"); !errors.Is(err, errSSHAuth) {
		t.Errorf("bad password: %v, want errSSHAuth", err)
	}

	// Nothing listening.
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := l.Addr().String()
	l.Close()
	if err := validateSSHPassword(closed, "u", "good"); !errors.Is(err, errSSHConnect) {
		t.Errorf("closed port: %v, want errSSHConnect", err)
	}

	// A listener that never answers: the probe gives up instead of hanging.
	silent, _ := net.Listen("tcp", "127.0.0.1:0")
	defer silent.Close()
	go func() {
		for {
			c, err := silent.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()
	old := sshProbeTimeout
	sshProbeTimeout = 300 * time.Millisecond
	defer func() { sshProbeTimeout = old }()
	start := time.Now()
	if err := validateSSHPassword(silent.Addr().String(), "u", "good"); !errors.Is(err, errSSHConnect) {
		t.Errorf("silent server: %v, want errSSHConnect", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("silent server took %v", d)
	}
}
