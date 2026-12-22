package handlers

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/net2share/dnstm/internal/actions"
)

// sshTestServer serves SSH on 127.0.0.1 and accepts the password "good"
// for any user.
func sshTestServer(t *testing.T) string {
	return sshTestServerWith(t, true, 0)
}

// sshTestServerWith serves SSH on 127.0.0.1. With passwords false it offers
// only public-key login (accepting no key); maxTries > 0 limits the failed
// logins before it disconnects.
func sshTestServerWith(t *testing.T, passwords bool, maxTries int) string {
	return sshTestServerCfg(t, func(cfg *ssh.ServerConfig) {
		cfg.MaxAuthTries = maxTries
		cfg.PublicKeyCallback = func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
			return nil, errors.New("no")
		}
		if passwords {
			cfg.PasswordCallback = func(_ ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
				if string(p) == "good" {
					return nil, nil
				}
				return nil, errors.New("no")
			}
		}
	})
}

// sshTestServerCfg serves SSH on 127.0.0.1 with the auth set up by setup.
func sshTestServerCfg(t *testing.T, setup func(*ssh.ServerConfig)) string {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{}
	setup(cfg)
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
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := l.Addr().String()
	l.Close()
	if err := validateSSHPassword(closed, "u", "good"); !errors.Is(err, errSSHConnect) {
		t.Errorf("closed port: %v, want errSSHConnect", err)
	}

	// A listener that never answers: the probe gives up instead of hanging.
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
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

func TestValidateSSHAuth_Methods(t *testing.T) {
	// A server that takes no passwords: the password is not tried, so it is
	// not called wrong.
	keysOnly := sshTestServerWith(t, false, 0)
	if err := validateSSHPassword(keysOnly, "u", "good"); !errors.Is(err, errSSHMethod) {
		t.Errorf("password to a keys-only server: %v, want errSSHMethod", err)
	}
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(priv)
	if err := validateSSHAuth(keysOnly, "u", keyCredential(signer)); !errors.Is(err, errSSHAuth) {
		t.Errorf("unknown key: %v, want errSSHAuth", err)
	}

	// A server that disconnects after one failure: a refused login, not an
	// unreachable server.
	strict := sshTestServerWith(t, true, 1)
	err := validateSSHPassword(strict, "u", "bad")
	if !errors.Is(err, errSSHAuth) {
		t.Errorf("wrong password, MaxAuthTries 1: %v, want errSSHAuth", err)
	}
}

func TestSSHCheckError(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{errSSHAuth, "SSH authentication failed for 'u'"},
		{fmt.Errorf("%w: ssh: disconnect, reason 2: too many", errSSHAuth), "SSH authentication failed for 'u': ssh: disconnect"},
		{errSSHMethod, "does not accept password login for 'u'"},
		{fmt.Errorf("%w: refused", errSSHConnect), "could not check the SSH credentials: no SSH session could be set up: refused"},
		{errSSHTimeout, "did not finish the login in time"},
		{errSSHPartial, "wants another login method as well"},
	} {
		if got := sshCheckError("a:22", "u", "password", false, c.err, "hint").Error(); !strings.Contains(got, c.want) {
			t.Errorf("%v: got %q, want %q", c.err, got, c.want)
		}
	}
}

func TestValidateSSHAuth_KeyboardInteractiveAndPartial(t *testing.T) {
	// A server that asks for the password through keyboard-interactive only,
	// as sshd with PAM does: the password works there, as it does in dnstc.
	ki := sshTestServerCfg(t, func(cfg *ssh.ServerConfig) {
		cfg.KeyboardInteractiveCallback = func(_ ssh.ConnMetadata, c ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			a, err := c("", "", []string{"Password: "}, []bool{false})
			if err != nil || len(a) != 1 || a[0] != "good" {
				return nil, errors.New("no")
			}
			return nil, nil
		}
	})
	if err := validateSSHPassword(ki, "u", "good"); err != nil {
		t.Errorf("keyboard-interactive, good password: %v", err)
	}
	if err := validateSSHPassword(ki, "u", "bad"); !errors.Is(err, errSSHAuth) {
		t.Errorf("keyboard-interactive, bad password: %v, want errSSHAuth", err)
	}

	// A server that wants a password and then a key: the right password
	// alone is not called a method the server does not offer.
	both := sshTestServerCfg(t, func(cfg *ssh.ServerConfig) {
		cfg.PasswordCallback = func(_ ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
			if string(p) != "good" {
				return nil, errors.New("no")
			}
			return nil, &ssh.PartialSuccessError{Next: ssh.ServerAuthCallbacks{
				PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
					return nil, errors.New("no")
				},
			}}
		}
	})
	if err := validateSSHPassword(both, "u", "good"); !errors.Is(err, errSSHPartial) {
		t.Errorf("password then key: %v, want errSSHPartial", err)
	}

	// A server that offers password and keyboard-interactive: a wrong
	// password is one failed login, not two.
	var attempts atomic.Int32
	pwAndKI := sshTestServerCfg(t, func(cfg *ssh.ServerConfig) {
		cfg.PasswordCallback = func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) {
			attempts.Add(1)
			return nil, errors.New("no")
		}
		cfg.KeyboardInteractiveCallback = func(_ ssh.ConnMetadata, c ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			attempts.Add(1)
			return nil, errors.New("no")
		}
	})
	if err := validateSSHPassword(pwAndKI, "u", "bad"); !errors.Is(err, errSSHAuth) {
		t.Errorf("password and keyboard-interactive, bad password: %v, want errSSHAuth", err)
	}
	if n := attempts.Load(); n != 1 {
		t.Errorf("a wrong password was tried %d times, want 1", n)
	}
}

// A server that wants a key and then a password (AuthenticationMethods
// publickey,password) offers only publickey at first: share given both
// checks them together.
func TestCheckSSHCredentialsBoth(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(priv)
	pemBlock, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(t.TempDir(), "id")
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(pemBlock), 0600); err != nil {
		t.Fatal(err)
	}
	_, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	otherBlock, _ := ssh.MarshalPrivateKey(otherPriv, "")
	otherPath := filepath.Join(t.TempDir(), "other")
	os.WriteFile(otherPath, pem.EncodeToMemory(otherBlock), 0600)

	keyThenPassword := sshTestServerCfg(t, func(cfg *ssh.ServerConfig) {
		cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if !bytes.Equal(k.Marshal(), signer.PublicKey().Marshal()) {
				return nil, errors.New("no")
			}
			return nil, &ssh.PartialSuccessError{Next: ssh.ServerAuthCallbacks{
				PasswordCallback: func(_ ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
					if string(p) == "good" {
						return nil, nil
					}
					return nil, errors.New("no")
				},
			}}
		}
	})
	either := sshTestServerCfg(t, func(cfg *ssh.ServerConfig) {
		cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if bytes.Equal(k.Marshal(), signer.PublicKey().Marshal()) {
				return nil, nil
			}
			return nil, errors.New("no")
		}
		cfg.PasswordCallback = func(_ ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
			if string(p) == "good" {
				return nil, nil
			}
			return nil, errors.New("no")
		}
	})
	keysOnly := sshTestServerCfg(t, func(cfg *ssh.ServerConfig) {
		cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if bytes.Equal(k.Marshal(), signer.PublicKey().Marshal()) {
				return nil, nil
			}
			return nil, errors.New("no")
		}
	})
	for _, c := range []struct {
		name, addr, password, key, want string
	}{
		{"both wanted, both right", keyThenPassword, "good", keyPath, ""},
		{"both wanted, wrong password", keyThenPassword, "bad", keyPath, "SSH authentication failed"},
		{"both wanted, wrong key", keyThenPassword, "good", otherPath, "SSH key authentication failed"},
		{"both wanted, key only", keyThenPassword, "", keyPath, "wants another login method as well"},
		{"either, both right", either, "good", keyPath, ""},
		{"either, wrong password", either, "bad", keyPath, "SSH authentication failed"},
		{"either, wrong key", either, "good", otherPath, "SSH key authentication failed"},
		{"keys only, password given too", keysOnly, "good", keyPath, "Leave out the password"},
	} {
		err := checkSSHCredentials(c.addr, "u", c.password, c.key)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(actionErrorText(err), c.want)):
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}

// actionErrorText is an error's message with its hint, if it has one.
func actionErrorText(err error) string {
	if ae, ok := errors.AsType[*actions.ActionError](err); ok {
		return ae.Message + " / " + ae.Hint
	}
	return err.Error()
}
