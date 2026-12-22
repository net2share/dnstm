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
				if !errors.Is(err, errSSHAuth) {
					return sshUnreachableError(addr, err)
				}
				return actions.NewActionError(
					fmt.Sprintf("SSH authentication failed for '%s'", opts.User),
					"Check the password and try again",
				)
			}
		}

		if opts.PrivateKey != "" {
			if err := validateSSHKey(addr, opts.User, opts.PrivateKey); err != nil {
				if errors.Is(err, errSSHConnect) {
					return sshUnreachableError(addr, err)
				}
				return actions.NewActionError(
					fmt.Sprintf("SSH key authentication failed for '%s': %v", opts.User, err),
					"Check the private key path and ensure its public key is in authorized_keys",
				)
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
	// errSSHAuth means the SSH server refused the credentials.
	errSSHAuth = errors.New("authentication failed")
	// errSSHConnect means no SSH session could be set up to try them.
	errSSHConnect = errors.New("cannot reach the SSH server")
)

// sshProbeTimeout bounds the whole credential check: connecting, the SSH
// handshake and authentication, so a server that accepts the connection and
// never answers cannot hang share.
var sshProbeTimeout = 10 * time.Second

// validateSSHAuth attempts an SSH connection with the given auth methods.
// It returns an error wrapping errSSHAuth when the server refuses them, and
// one wrapping errSSHConnect when the check could not be made.
func validateSSHAuth(addr, user string, methods ...ssh.AuthMethod) error {
	conn, err := net.DialTimeout("tcp", addr, sshProbeTimeout)
	if err != nil {
		return fmt.Errorf("%w: %v", errSSHConnect, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(sshProbeTimeout))
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, &ssh.ClientConfig{
		User:            user,
		Auth:            methods,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		// x/crypto reports refused credentials only in this message.
		if strings.Contains(err.Error(), "unable to authenticate") {
			return errSSHAuth
		}
		return fmt.Errorf("%w: %v", errSSHConnect, err)
	}
	ssh.NewClient(c, chans, reqs).Close()
	return nil
}

// sshUnreachableError reports a credential check that could not be made.
func sshUnreachableError(addr string, err error) error {
	return actions.NewActionError(
		fmt.Sprintf("could not check the SSH credentials: %v", err),
		fmt.Sprintf("Check that an SSH server is running at %s (the ssh backend's address)", addr),
	)
}

// validateSSHPassword attempts an SSH connection with password auth.
func validateSSHPassword(addr, user, password string) error {
	return validateSSHAuth(addr, user, ssh.Password(password))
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

	return validateSSHAuth(addr, user, ssh.PublicKeys(signer))
}
