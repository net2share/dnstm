package handlers

import (
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/clientcfg"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/fsutil"
	"github.com/net2share/dnstm/internal/system"
	"github.com/net2share/dnstm/internal/ui"
	"github.com/net2share/go-corelib/tui"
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
			hint := "Provide --password-stdin or --key"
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

		if err := checkSSHCredentials(addr, opts.User, opts.Password, opts.PrivateKey); err != nil {
			return err
		}
	}

	encoded, readable, err := shareLinks(tunnelCfg, backend, opts)
	if err != nil {
		return err
	}

	if ctx.IsInteractive && backend.Type == config.BackendReverse {
		showReverseShare(tunnelCfg, encoded)
		return nil
	}
	if ctx.IsInteractive {
		showShare(tag, encoded, readable, tunnelCfg, backend)
		return nil
	}

	if ctx.GetBool("readable") {
		ctx.Output.Println(readable)
	} else {
		ctx.Output.Println(encoded)
	}
	return nil
}

// shareLinks returns the tunnel's URL in both forms.
func shareLinks(t *config.TunnelConfig, backend *config.BackendConfig, opts clientcfg.GenerateOptions) (encoded, readable string, err error) {
	clientCfg, err := clientcfg.Generate(t, backend, opts)
	if err != nil {
		return "", "", fmt.Errorf("failed to generate client config: %w", err)
	}
	encoded, err = clientcfg.Encode(clientCfg)
	if err == nil {
		readable, err = clientcfg.EncodeReadable(clientCfg)
	}
	if err != nil {
		return "", "", fmt.Errorf("failed to encode client config: %w", err)
	}
	return encoded, readable, nil
}

// showShare prints the URLs on the normal screen, not the menu's: they can be
// longer than the window, and only there can the user scroll and select them.
func showShare(tag, encoded, readable string, t *config.TunnelConfig, backend *config.BackendConfig) {
	tui.EndSession()
	defer tui.BeginSession()
	fmt.Printf("\nShare: %s\n", tag)
	fmt.Printf("Transport: %s\n", config.GetTransportTypeDisplayName(t.Transport))
	fmt.Printf("Backend:   %s\n", config.GetBackendTypeDisplayName(backend.Type))
	domains := domainsRow(t.AllDomains())
	fmt.Printf("%-10s %s\n", domains.Key+":", domains.Value)
	fmt.Printf("\nReadable form:\n\n%s\n", readable)
	fmt.Printf("\nThe same, encoded:\n\n%s\n", encoded)
	fmt.Println("\nAnyone who has one of these URLs can use the tunnel.")
	if backend.Type == config.BackendSSH || backend.Type == config.BackendShadowsocks || backend.HasSocksAuth() {
		fmt.Println("Both contain the password or key.")
	}
	fmt.Println("They stay in this terminal's history.")
	ui.WaitForEnter()
}

// showReverseShare is showShare for the link of a reverse tunnel, in the form
// that needs no care in a shell. The lines of more follow it.
func showReverseShare(t *config.TunnelConfig, link string, more ...string) {
	tui.EndSession()
	defer tui.BeginSession()
	fmt.Printf("\nReverse tunnel: %s (%s)\n\nPrivate link:\n\n%s\n\n%s\n", t.Tag, strings.Join(t.AllDomains(), ", "), link, strings.Join(joinHelp(link), "\n"))
	fmt.Println("It stays in this terminal's history.")
	if len(more) > 0 {
		fmt.Printf("\n%s\n", strings.Join(more, "\n"))
	}
	ui.WaitForEnter()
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

// sshMethod is one login method of a credential, with its RFC 4252 name.
type sshMethod struct {
	name string
	auth ssh.AuthMethod
}

// sshCredential is a credential to check, built by passwordCredential or
// keyCredential. Its methods call tried with their name when the server
// lets them run.
type sshCredential func(tried func(name string)) []sshMethod

// passwordCredential logs in with a password, sent as clients send it: as a
// password, or as the answers to a keyboard-interactive prompt.
func passwordCredential(password string) sshCredential {
	return func(tried func(string)) []sshMethod {
		return []sshMethod{
			{"password", ssh.PasswordCallback(func() (string, error) {
				tried("password")
				return password, nil
			})},
			{"keyboard-interactive", ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				tried("keyboard-interactive")
				answers := make([]string, len(questions))
				for i := range answers {
					answers[i] = password
				}
				return answers, nil
			})},
		}
	}
}

// keyCredential logs in with a private key.
func keyCredential(signer ssh.Signer) sshCredential {
	return func(tried func(string)) []sshMethod {
		return []sshMethod{{"publickey", ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
			tried("publickey")
			return []ssh.Signer{signer}, nil
		})}}
	}
}

const (
	passwordRefusedHint = "Check the password and try again"
	keyRefusedHint      = "Check the private key path and ensure its public key is in authorized_keys"
)

// checkSSHCredentials logs in to the SSH server at addr as user, to check
// the password and key (either may be empty) that share puts in the client
// config.
func checkSSHCredentials(addr, user, password, keyPath string) error {
	if password != "" && keyPath != "" {
		signer, err := loadSSHSigner(keyPath)
		if err != nil {
			return sshCheckError(addr, user, "key", true, err, keyRefusedHint)
		}
		if done, err := checkSSHPair(addr, user, password, signer); done {
			return err
		}
	}
	if password != "" {
		if err := validateSSHPassword(addr, user, password); err != nil {
			return sshCheckError(addr, user, "password", keyPath != "", err, passwordRefusedHint)
		}
	}
	if keyPath != "" {
		if err := validateSSHKey(addr, user, keyPath); err != nil {
			return sshCheckError(addr, user, "key", password != "", err, keyRefusedHint)
		}
	}
	return nil
}

// checkSSHPair logs in with the key and the password together, as a client
// given both does, for a server that wants both (such as with
// AuthenticationMethods publickey,password): each alone is then refused or
// only partly accepted. done says the result settles the check: the server
// took both, refused one, or could not be reached. Otherwise, such as when
// the server accepted one alone, each is checked on its own.
func checkSSHPair(addr, user, password string, signer ssh.Signer) (done bool, err error) {
	both := func(tried func(string)) []sshMethod {
		return append(keyCredential(signer)(tried), passwordCredential(password)(tried)...)
	}
	res, err := sshLogin(addr, user, both, true)
	switch {
	case err == nil:
		// A key accepted alone, or a password taken twice, leaves the
		// other credential unchecked.
		return res.partial && res.used["publickey"] && (res.used["password"] || res.used["keyboard-interactive"]), nil
	case errors.Is(err, errSSHConnect), errors.Is(err, errSSHTimeout):
		return true, sshCheckError(addr, user, "password", true, err, "")
	case errors.Is(err, errSSHAuth) && res.refused != "":
		// A key the server accepted is not to blame: after a disconnect the
		// last method that ran may be it, when the password was refused
		// without a prompt.
		if res.refused == "publickey" && !slices.Contains(res.accepted, "publickey") {
			return true, sshCheckError(addr, user, "key", true, err, keyRefusedHint)
		}
		return true, sshCheckError(addr, user, "password", true, err, passwordRefusedHint)
	}
	return false, nil
}

// validateSSHAuth logs in at addr as user with cred and closes the session.
// Its errors wrap errSSHAuth, errSSHMethod, errSSHTimeout, errSSHPartial or
// errSSHConnect.
func validateSSHAuth(addr, user string, cred sshCredential) error {
	_, err := sshLogin(addr, user, cred, false)
	return err
}

// sshLoginResult tells how a login went, beyond its error.
type sshLoginResult struct {
	// partial says the server accepted a method while wanting another;
	// accepted lists those methods.
	partial  bool
	accepted []string
	// used holds the methods the server let run.
	used map[string]bool
	// refused is the method the login failed on, if it failed on one.
	refused string
}

// sshLogin logs in at addr as user with cred and closes the session. With
// partialOK, a method the server accepts while wanting another as well is
// not an error: the login goes on with a method of cred that the server
// still wants and has not accepted yet.
func sshLogin(addr, user string, cred sshCredential, partialOK bool) (sshLoginResult, error) {
	res := sshLoginResult{used: map[string]bool{}}
	deadline := time.Now().Add(sshProbeTimeout)
	conn, err := (&net.Dialer{Deadline: deadline}).Dial("tcp", addr)
	if err != nil {
		return res, fmt.Errorf("%w: %v", errSSHConnect, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(deadline)
	var last string
	methods := cred(func(name string) {
		res.used[name] = true
		last = name
	})
	auths := make([]ssh.AuthMethod, len(methods))
	for i, m := range methods {
		auths[i] = m.auth
	}
	// answered says the server took part in the key exchange.
	var answered atomic.Bool
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, &ssh.ClientConfig{
		User: user,
		Auth: auths,
		AuthCallback: func(ac *ssh.ClientAuthContext) (ssh.AuthMethod, error) {
			if !time.Now().Before(deadline) {
				// A method cut off by the deadline is not refused.
				return nil, os.ErrDeadlineExceeded
			}
			if len(ac.PartialSuccessMethods) > 0 {
				res.partial = true
				res.accepted = slices.Clone(ac.PartialSuccessMethods)
			}
			// One refused attempt is the answer: a password refused as a
			// password is not sent again through keyboard-interactive.
			for _, m := range ac.TriedMethods {
				if m != "none" {
					res.refused = m
					return nil, errSSHAuth
				}
			}
			if !res.partial {
				return nil, nil
			}
			if !partialOK {
				return nil, errSSHPartial
			}
			// The same key again would be refused.
			for _, m := range methods {
				if slices.Contains(ac.AllowedMethods, m.name) && !slices.Contains(ac.PartialSuccessMethods, m.name) {
					return m.auth, nil
				}
			}
			return nil, errSSHPartial
		},
		HostKeyCallback: func(string, net.Addr, ssh.PublicKey) error {
			answered.Store(true)
			return nil
		},
	})
	if err != nil {
		switch {
		case !answered.Load():
			return res, fmt.Errorf("%w: %v", errSSHConnect, err)
		case errors.Is(err, os.ErrDeadlineExceeded):
			return res, errSSHTimeout
		case errors.Is(err, errSSHPartial):
			return res, errSSHPartial
		case errors.Is(err, errSSHAuth):
			return res, errSSHAuth
		case len(res.used) == 0:
			return res, errSSHMethod
		}
		// The server ended the login after the last method ran, as after
		// too many failures: that method was refused.
		if res.refused == "" {
			res.refused = last
		}
		if strings.Contains(err.Error(), "unable to authenticate") {
			return res, errSSHAuth
		}
		return res, fmt.Errorf("%w: %v", errSSHAuth, err)
	}
	ssh.NewClient(c, chans, reqs).Close()
	return res, nil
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
		hint := "If the server wants both a password and a key, give both; it may also want a method share cannot check"
		if otherGiven {
			hint = fmt.Sprintf("Leave out the %s if the other credential logs in alone; otherwise the server wants a login method share cannot give", kind)
		}
		return actions.NewActionError(
			fmt.Sprintf("the SSH server accepted the %s for '%s' but wants another login method as well", kind, user),
			hint,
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
	signer, err := loadSSHSigner(keyPath)
	if err != nil {
		return err
	}
	return validateSSHAuth(addr, user, keyCredential(signer))
}

// loadSSHSigner reads the private key at keyPath.
func loadSSHSigner(keyPath string) (ssh.Signer, error) {
	keyData, err := fsutil.ReadRegularFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("cannot read key file: %w", err)
	}
	signer, err := ssh.ParsePrivateKey(keyData)
	if err != nil {
		return nil, fmt.Errorf("invalid private key: %w", err)
	}
	return signer, nil
}
