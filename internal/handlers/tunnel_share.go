package handlers

import (
	"errors"
	"fmt"
	"net"
	"strings"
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
				return sshCheckError(addr, opts.User, "password", err,
					"Check the password and try again")
			}
		}

		if opts.PrivateKey != "" {
			if err := validateSSHKey(addr, opts.User, opts.PrivateKey); err != nil {
				return sshCheckError(addr, opts.User, "key", err,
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
	// errSSHConnect means no SSH server answered at the address.
	errSSHConnect = errors.New("no SSH server answered")
)

// sshProbeTimeout bounds the whole credential check: connecting, the SSH
// handshake and authentication, so a server that accepts the connection and
// never answers cannot hang share.
var sshProbeTimeout = 10 * time.Second

// validateSSHAuth logs in at addr as user with auth, whose method is named
// method as SSH names it ("password" or "publickey"), and closes the
// session. Its errors wrap errSSHAuth, errSSHMethod or errSSHConnect.
func validateSSHAuth(addr, user, method string, auth ssh.AuthMethod) error {
	deadline := time.Now().Add(sshProbeTimeout)
	conn, err := (&net.Dialer{Deadline: deadline}).Dial("tcp", addr)
	if err != nil {
		return fmt.Errorf("%w: %v", errSSHConnect, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(deadline)
	answered := false // the server took part in the key exchange
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, &ssh.ClientConfig{
		User: user,
		Auth: []ssh.AuthMethod{auth},
		HostKeyCallback: func(string, net.Addr, ssh.PublicKey) error {
			answered = true
			return nil
		},
	})
	if err != nil {
		msg := err.Error()
		switch {
		case !answered:
			return fmt.Errorf("%w: %v", errSSHConnect, err)
		// x/crypto reports a login no method could complete only in this
		// message, which lists the methods it tried; a method the server
		// does not offer is not tried.
		case strings.Contains(msg, "unable to authenticate") && !strings.Contains(msg, method):
			return errSSHMethod
		case strings.Contains(msg, "unable to authenticate"):
			return errSSHAuth
		default: // a disconnect, such as too many failures, or a timeout
			return fmt.Errorf("%w: %v", errSSHAuth, err)
		}
	}
	ssh.NewClient(c, chans, reqs).Close()
	return nil
}

// sshCheckError reports a failed credential check for kind ("password" or
// "key") with the hint for refused credentials.
func sshCheckError(addr, user, kind string, err error, refusedHint string) error {
	switch {
	case errors.Is(err, errSSHConnect):
		return actions.NewActionError(
			fmt.Sprintf("could not check the SSH credentials: %v", err),
			fmt.Sprintf("Check that an SSH server is running at %s (the ssh backend's address)", addr),
		)
	case errors.Is(err, errSSHMethod):
		other := "a private key"
		if kind == "key" {
			other = "a password"
		}
		return actions.NewActionError(
			fmt.Sprintf("the SSH server does not accept %s login for '%s'", kind, user),
			fmt.Sprintf("Share with %s instead, or allow %s login for this user", other, kind),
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
	return validateSSHAuth(addr, user, "password", ssh.Password(password))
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

	return validateSSHAuth(addr, user, "publickey", ssh.PublicKeys(signer))
}
