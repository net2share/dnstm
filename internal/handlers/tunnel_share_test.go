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
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/ui"
	"github.com/net2share/go-corelib/tui"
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

// writeTestKey writes a new ed25519 private key under dir and returns its
// path and signer.
func writeTestKey(t *testing.T, dir, name string) (string, ssh.Signer) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0600); err != nil {
		t.Fatal(err)
	}
	return path, signer
}

// Share given both a password and a key checks them together, so servers
// that want both (AuthenticationMethods publickey,password) work, and
// still checks each on its own where one is enough.
func TestCheckSSHCredentialsBoth(t *testing.T) {
	dir := t.TempDir()
	keyPath, signer := writeTestKey(t, dir, "id")
	otherPath, _ := writeTestKey(t, dir, "other")
	isKey := func(k ssh.PublicKey) bool { return bytes.Equal(k.Marshal(), signer.PublicKey().Marshal()) }
	goodPassword := func(_ ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if string(p) == "good" {
			return nil, nil
		}
		return nil, errors.New("no")
	}
	goodKey := func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if isKey(k) {
			return nil, nil
		}
		return nil, errors.New("no")
	}
	partly := func(next ssh.ServerAuthCallbacks) error { return &ssh.PartialSuccessError{Next: next} }

	keyThenPassword := sshTestServerCfg(t, func(cfg *ssh.ServerConfig) {
		cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if !isKey(k) {
				return nil, errors.New("no")
			}
			return nil, partly(ssh.ServerAuthCallbacks{PasswordCallback: goodPassword})
		}
	})
	passwordThenKey := sshTestServerCfg(t, func(cfg *ssh.ServerConfig) {
		cfg.PasswordCallback = func(c ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
			if _, err := goodPassword(c, p); err != nil {
				return nil, err
			}
			return nil, partly(ssh.ServerAuthCallbacks{PublicKeyCallback: goodKey})
		}
	})
	keyThenKI := sshTestServerCfg(t, func(cfg *ssh.ServerConfig) {
		cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if !isKey(k) {
				return nil, errors.New("no")
			}
			return nil, partly(ssh.ServerAuthCallbacks{
				KeyboardInteractiveCallback: func(_ ssh.ConnMetadata, ch ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
					a, err := ch("", "", []string{"Password: "}, []bool{false})
					if err != nil || len(a) != 1 || a[0] != "good" {
						return nil, errors.New("no")
					}
					return nil, nil
				},
			})
		}
	})
	// publickey,password publickey,publickey: after the key, the server
	// takes the password or a second key; the same key again is refused.
	keyThenPasswordOrKey := sshTestServerCfg(t, func(cfg *ssh.ServerConfig) {
		cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if !isKey(k) {
				return nil, errors.New("no")
			}
			return nil, partly(ssh.ServerAuthCallbacks{
				PasswordCallback: goodPassword,
				PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
					return nil, errors.New("no")
				},
			})
		}
	})
	keyThenPasswordOneTry := sshTestServerCfg(t, func(cfg *ssh.ServerConfig) {
		cfg.MaxAuthTries = 1
		cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if !isKey(k) {
				return nil, errors.New("no")
			}
			return nil, partly(ssh.ServerAuthCallbacks{PasswordCallback: goodPassword})
		}
	})
	// password,keyboard-interactive taking the same password twice: the key
	// is never offered, so it is not taken as checked.
	passwordThenKI := sshTestServerCfg(t, func(cfg *ssh.ServerConfig) {
		cfg.PasswordCallback = func(c ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
			if _, err := goodPassword(c, p); err != nil {
				return nil, err
			}
			return nil, partly(ssh.ServerAuthCallbacks{
				KeyboardInteractiveCallback: func(_ ssh.ConnMetadata, ch ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
					if a, err := ch("", "", []string{"Code: "}, []bool{false}); err != nil || len(a) != 1 || a[0] != "good" {
						return nil, errors.New("no")
					}
					return nil, nil
				},
			})
		}
	})
	either := sshTestServerCfg(t, func(cfg *ssh.ServerConfig) {
		cfg.PublicKeyCallback = goodKey
		cfg.PasswordCallback = goodPassword
	})
	keysOnly := sshTestServerCfg(t, func(cfg *ssh.ServerConfig) { cfg.PublicKeyCallback = goodKey })
	passwordsOnly := sshTestServerCfg(t, func(cfg *ssh.ServerConfig) { cfg.PasswordCallback = goodPassword })
	missing := filepath.Join(dir, "missing")

	for _, c := range []struct {
		name, addr, password, key, want string
	}{
		{"key then password, both right", keyThenPassword, "good", keyPath, ""},
		{"key then password, wrong password", keyThenPassword, "bad", keyPath, "SSH authentication failed"},
		{"key then password, wrong key", keyThenPassword, "good", otherPath, "SSH key authentication failed"},
		{"key then password, key only", keyThenPassword, "", keyPath, "wants another login method as well"},
		{"key then password, unreadable key", keyThenPassword, "good", missing, "cannot read key file"},
		{"key then password, one try, wrong password", keyThenPasswordOneTry, "bad", keyPath, "SSH authentication failed"},
		{"password then key, both right", passwordThenKey, "good", keyPath, ""},
		{"password then key, wrong key", passwordThenKey, "good", otherPath, "SSH key authentication failed"},
		{"key then keyboard-interactive, both right", keyThenKI, "good", keyPath, ""},
		{"key then keyboard-interactive, wrong password", keyThenKI, "bad", keyPath, "SSH authentication failed"},
		{"key then password or a second key, both right", keyThenPasswordOrKey, "good", keyPath, ""},
		{"password then keyboard-interactive, wrong key", passwordThenKI, "good", otherPath, "wants another login method as well"},
		{"either, both right", either, "good", keyPath, ""},
		{"either, wrong password", either, "bad", keyPath, "SSH authentication failed"},
		{"either, wrong key", either, "good", otherPath, "SSH key authentication failed"},
		{"keys only, password given too", keysOnly, "good", keyPath, "Leave out the password"},
		{"passwords only, key given too", passwordsOnly, "good", keyPath, "Leave out the key"},
	} {
		err := checkSSHCredentials(c.addr, "u", c.password, c.key)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, actionErrorText(err))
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

// A server that stalls in the second step is reported as not finishing in
// time, not as refusing the password.
func TestCheckSSHCredentialsStalls(t *testing.T) {
	old := sshProbeTimeout
	sshProbeTimeout = 500 * time.Millisecond
	t.Cleanup(func() { sshProbeTimeout = old })
	keyPath, signer := writeTestKey(t, t.TempDir(), "id")
	stalls := sshTestServerCfg(t, func(cfg *ssh.ServerConfig) {
		cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if !bytes.Equal(k.Marshal(), signer.PublicKey().Marshal()) {
				return nil, errors.New("no")
			}
			return nil, &ssh.PartialSuccessError{Next: ssh.ServerAuthCallbacks{
				PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) {
					time.Sleep(2 * time.Second)
					return nil, errors.New("no")
				},
			}}
		}
	})
	err := checkSSHCredentials(stalls, "u", "good", keyPath)
	if err == nil || !strings.Contains(actionErrorText(err), "did not finish the login in time") {
		t.Errorf("stalled second step: %v, want a timeout", err)
	}
}

// The URLs can be longer than the window: they must be whole, on the normal
// screen, where the terminal can scroll.
func TestShowShare(t *testing.T) {
	for name, tt := range map[string]struct {
		backend config.BackendConfig
		secret  bool
	}{
		"socks with a login": {config.BackendConfig{Type: config.BackendSOCKS, Socks: &config.SocksConfig{User: "me", Password: "secret"}}, true},
		"socks without":      {config.BackendConfig{Type: config.BackendSOCKS}, false},
		"shadowsocks":        {config.BackendConfig{Type: config.BackendShadowsocks}, true},
		"ssh":                {config.BackendConfig{Type: config.BackendSSH}, true},
		"custom":             {config.BackendConfig{Type: config.BackendCustom}, false},
	} {
		t.Run(name, func(t *testing.T) { testShowShare(t, &tt.backend, tt.secret) })
	}
}

func testShowShare(t *testing.T, backend *config.BackendConfig, secret bool) {
	out, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer func(stdout *os.File, wait func()) { os.Stdout, ui.WaitForEnter = stdout, wait }(os.Stdout, ui.WaitForEnter)
	os.Stdout = out
	waited := false
	ui.WaitForEnter = func() { waited = !tui.InSession() }
	tui.BeginSession()
	defer tui.EndSession()

	encoded, readable := "dnst://"+strings.Repeat("x", 1500), "dnst://"+strings.Repeat("y", 1000)
	showShare("one", encoded, readable, &config.TunnelConfig{Transport: config.TransportSlipstream, Domain: "t.example.com"}, backend)

	if !waited || !tui.InSession() {
		t.Error("the page was not shown on the normal screen, or the menu's screen did not come back")
	}
	got, err := os.ReadFile(out.Name())
	if err != nil {
		t.Fatal(err)
	}
	_, page, _ := strings.Cut(string(got), "\x1b[?1049l")
	page, _, _ = strings.Cut(page, "\x1b[?1049h")
	for _, want := range []string{"\n" + encoded + "\n", "\n" + readable + "\n", "Share: one", "t.example.com"} {
		if !strings.Contains(page, want) {
			t.Errorf("no %.40q in %q", want, page)
		}
	}
	if _, below, _ := strings.Cut(page, encoded); strings.Contains(below, "contain the password") != secret || !strings.Contains(below, "history") {
		t.Errorf("wrong warning below the URLs: %q", below)
	}
}
