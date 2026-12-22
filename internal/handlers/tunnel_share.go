package handlers

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/clientcfg"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/fsutil"
	"github.com/net2share/dnstm/internal/system"
	"golang.org/x/crypto/ssh"
)

func init() {
	actions.SetTunnelHandler(actions.ActionTunnelShare, HandleTunnelShare)
}

// HandleTunnelShare generates a dnst:// URL for client configuration.
func HandleTunnelShare(ctx *actions.Context) error {
	cfg, err := RequireConfig(ctx)
	if err != nil {
		return err
	}

	tag, err := RequireTag(ctx, "tunnel")
	if err != nil {
		return err
	}

	tunnelCfg := cfg.GetTunnelByTag(tag)
	if tunnelCfg == nil {
		return actions.TunnelNotFoundError(tag)
	}

	backend := cfg.GetBackendByTag(tunnelCfg.Backend)
	if backend == nil {
		return actions.BackendNotFoundError(tunnelCfg.Backend)
	}

	opts := clientcfg.GenerateOptions{
		NoCert: ctx.GetBool("no-cert"),
	}

	// Collect and validate SSH-specific inputs
	if backend.Type == config.BackendSSH {
		opts.User = ctx.GetString("user")
		opts.Password = ctx.GetString("password")
		opts.PrivateKey = ctx.GetString("key")

		if opts.User == "" {
			hint := "Provide --user flag"
			if ctx.IsInteractive {
				hint = "Enter a valid system user"
			}
			return actions.NewActionError("SSH user is required", hint)
		}
		if !system.UserExists(opts.User) {
			hint := "Provide a valid system user with --user"
			if ctx.IsInteractive {
				hint = "The user must exist on this system"
			}
			return actions.NewActionError(
				fmt.Sprintf("user '%s' does not exist on this system", opts.User), hint,
			)
		}
		if opts.Password == "" && opts.PrivateKey == "" {
			hint := "Provide --password or --key flag"
			if ctx.IsInteractive {
				hint = "Provide a password or path to a private key"
			}
			return actions.NewActionError("SSH password or private key is required", hint)
		}

		// Validate credentials by attempting SSH connection
		addr := backend.Address
		if addr == "" {
			addr = GetDefaultSSHAddress()
		}

		if opts.Password != "" {
			if err := validateSSHPassword(addr, opts.User, opts.Password); err != nil {
				return sshCheckError(addr, opts.User, "password", opts.PrivateKey != "", err,
					"Check the password and try again")
			}
		}

		if opts.PrivateKey != "" {
			if err := validateSSHKey(addr, opts.User, opts.PrivateKey); err != nil {
				return sshCheckError(addr, opts.User, "key", opts.Password != "", err,
					"Check the private key path and ensure its public key is in authorized_keys")
			}
		}
	}

	clientCfg, err := clientcfg.Generate(tunnelCfg, backend, opts)
	if err != nil {
		return fmt.Errorf("failed to generate client config: %w", err)
	}

	encoded, err := clientcfg.Encode(clientCfg)
	if err != nil {
		return fmt.Errorf("failed to encode client config: %w", err)
	}
	readable, err := clientcfg.EncodeReadable(clientCfg)
	if err != nil {
		return fmt.Errorf("failed to encode client config: %w", err)
	}

	if ctx.IsInteractive {
		// Print directly to terminal (not TUI) so the URL is easily selectable
		fmt.Println()
		fmt.Printf("Share: %s\n\n", tag)
		fmt.Println(encoded)
		fmt.Println()
		fmt.Println("The same, in the readable form (shows the domain and settings in plain text):")
		fmt.Println()
		fmt.Println(readable)
		fmt.Println()
		fmt.Printf("Transport: %s\n", config.GetTransportTypeDisplayName(tunnelCfg.Transport))
		fmt.Printf("Backend:   %s\n", config.GetBackendTypeDisplayName(backend.Type))
		fmt.Printf("Domain:    %s\n", tunnelCfg.Domain)
		fmt.Println()
		fmt.Print("Press Enter to continue...")
		fmt.Scanln()
		return nil
	}

	if ctx.GetBool("readable") {
		ctx.Output.Println(readable)
	} else {
		ctx.Output.Println(encoded)
	}
	return nil
}

var (
	// errSSHAuth means the SSH server answered and the login failed: it
	// refused the credentials or ended the login.
	errSSHAuth = errors.New("authentication failed")
	// errSSHMethod means the SSH server does not offer the login method
	// (password or public key) for this user, so it was never tried.
	errSSHMethod = errors.New("login method not accepted")
	// errSSHConnect means no SSH session could be set up: nothing answered,
	// or what answered did not complete an SSH key exchange.
	errSSHConnect = errors.New("no SSH session could be set up")
	// errSSHTimeout means the SSH server answered but did not finish the
	// login in time.
	errSSHTimeout = errors.New("the SSH server did not finish the login in time")
	// errSSHPartial means the SSH server accepted the credential but wants
	// another login method as well.
	errSSHPartial = errors.New("the SSH server wants another login method as well")
)

// sshProbeTimeout bounds the whole credential check: connecting, the SSH
// handshake and authentication, so a server that accepts the connection and
// never answers cannot hang share.
var sshProbeTimeout = 10 * time.Second

// sshCredential is a login method to check, built by passwordCredential or
// keyCredential. Its auth methods call tried when the server lets them run.
type sshCredential func(tried func()) []ssh.AuthMethod

// passwordCredential logs in with a password, sent as clients send it: as a
// password, or as the answers to a keyboard-interactive prompt.
func passwordCredential(password string) sshCredential {
	return func(tried func()) []ssh.AuthMethod {
		return []ssh.AuthMethod{
			ssh.PasswordCallback(func() (string, error) {
				tried()
				return password, nil
			}),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				tried()
				answers := make([]string, len(questions))
				for i := range answers {
					answers[i] = password
				}
				return answers, nil
			}),
		}
	}
}

// keyCredential logs in with a private key.
func keyCredential(signer ssh.Signer) sshCredential {
	return func(tried func()) []ssh.AuthMethod {
		return []ssh.AuthMethod{ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
			tried()
			return []ssh.Signer{signer}, nil
		})}
	}
}

// validateSSHAuth logs in at addr as user with cred and closes the session.
// Its errors wrap errSSHAuth, errSSHMethod, errSSHTimeout or errSSHConnect.
func validateSSHAuth(addr, user string, cred sshCredential) error {
	deadline := time.Now().Add(sshProbeTimeout)
	conn, err := (&net.Dialer{Deadline: deadline}).Dial("tcp", addr)
	if err != nil {
		return fmt.Errorf("%w: %v", errSSHConnect, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(deadline)
	// The server took part in the key exchange; it let a method run.
	var answered, tried atomic.Bool
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, &ssh.ClientConfig{
		User: user,
		Auth: cred(func() { tried.Store(true) }),
		// One refused attempt is the answer: a password refused as a
		// password is not sent again through keyboard-interactive.
		AuthCallback: func(ac *ssh.ClientAuthContext) (ssh.AuthMethod, error) {
			if len(ac.PartialSuccessMethods) > 0 {
				return nil, errSSHPartial
			}
			for _, m := range ac.TriedMethods {
				if m != "none" {
					return nil, errSSHAuth
				}
			}
			return nil, nil
		},
		HostKeyCallback: func(string, net.Addr, ssh.PublicKey) error {
			answered.Store(true)
			return nil
		},
	})
	if err != nil {
		switch {
		case !answered.Load():
			return fmt.Errorf("%w: %v", errSSHConnect, err)
		case errors.Is(err, os.ErrDeadlineExceeded):
			return errSSHTimeout
		case errors.Is(err, errSSHPartial):
			return errSSHPartial
		case errors.Is(err, errSSHAuth):
			return errSSHAuth
		case !tried.Load():
			return errSSHMethod
		case strings.Contains(err.Error(), "unable to authenticate"):
			return errSSHAuth
		default: // a disconnect, such as after too many failures
			return fmt.Errorf("%w: %v", errSSHAuth, err)
		}
	}
	ssh.NewClient(c, chans, reqs).Close()
	return nil
}

// sshCheckError reports a failed credential check for kind ("password" or
// "key") with the hint for refused credentials; otherGiven says the other
// kind was given too.
func sshCheckError(addr, user, kind string, otherGiven bool, err error, refusedHint string) error {
	switch {
	case errors.Is(err, errSSHConnect):
		return actions.NewActionError(
			fmt.Sprintf("could not check the SSH credentials: %v", err),
			fmt.Sprintf("Check that an SSH server is running at %s (the ssh backend's address)", addr),
		)
	case errors.Is(err, errSSHPartial):
		return actions.NewActionError(
			fmt.Sprintf("the SSH server accepted the %s for '%s' but wants another login method as well", kind, user),
			"dnstm checks one login method at a time, so it cannot check this user",
		)
	case errors.Is(err, errSSHTimeout):
		return actions.NewActionError(
			fmt.Sprintf("could not check the SSH credentials for '%s': %v", user, err),
			"Try again; if it persists, check the SSH server's logs",
		)
	case errors.Is(err, errSSHMethod):
		hint := "Share with a private key instead, or allow password login for this user"
		if kind == "key" {
			hint = "Share with a password instead, or allow key login for this user"
		}
		if otherGiven {
			hint = fmt.Sprintf("Leave out the %s: this user logs in only another way", kind)
		}
		return actions.NewActionError(
			fmt.Sprintf("the SSH server does not accept %s login for '%s'", kind, user),
			hint,
		)
	}
	title := "SSH authentication failed"
	if kind == "key" {
		title = "SSH key authentication failed"
	}
	msg := fmt.Sprintf("%s for '%s'", title, user)
	if err != errSSHAuth { // a reason beyond refused credentials
		msg += ": " + strings.TrimPrefix(err.Error(), errSSHAuth.Error()+": ")
	}
	return actions.NewActionError(msg, refusedHint)
}

// validateSSHPassword attempts an SSH connection with password auth.
func validateSSHPassword(addr, user, password string) error {
	return validateSSHAuth(addr, user, passwordCredential(password))
}

// validateSSHKey attempts an SSH connection with private key auth.
func validateSSHKey(addr, user, keyPath string) error {
	keyData, err := fsutil.ReadRegularFile(keyPath)
	if err != nil {
		return fmt.Errorf("cannot read key file: %w", err)
	}

	signer, err := ssh.ParsePrivateKey(keyData)
	if err != nil {
		return fmt.Errorf("invalid private key: %w", err)
	}

	return validateSSHAuth(addr, user, keyCredential(signer))
}
