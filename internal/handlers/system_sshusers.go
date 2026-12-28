package handlers

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/transport"
	"github.com/net2share/dnstm/internal/ui"
	"github.com/net2share/go-corelib/tui"
	"golang.org/x/term"
)

func init() {
	actions.SetSystemHandler(actions.ActionSSHUsers, HandleSSHUsers)
}

// sshtunUserHint says how to install sshtun-user: install refuses on a server
// that is set up, and update on one that is not.
func sshtunUserHint(setUp, interactive bool) string {
	switch {
	case !setUp:
		return "Run 'dnstm install' first"
	case interactive:
		return "Choose Update in the main menu to install it"
	}
	return "Run 'dnstm update --force' to install it"
}

// HandleSSHUsers launches the sshtun-user binary. From the menu it returns to
// the menu afterwards; on the command line sshtun-user replaces dnstm.
func HandleSSHUsers(ctx *actions.Context) error {
	binary, err := transport.SSHTunUserBinaryPath()
	if err != nil {
		return actions.NewActionError("sshtun-user is not installed", sshtunUserHint(config.ConfigExists(), ctx.IsInteractive))
	}

	if ctx.IsInteractive {
		tui.EndSession()
		defer tui.BeginSession()
		// Ctrl-C reaches dnstm too, which must outlive sshtun-user. Caught
		// rather than ignored: sshtun-user would inherit that.
		ints := make(chan os.Signal, 1)
		signal.Notify(ints, os.Interrupt)
		// Put back afterwards: killed, sshtun-user leaves the terminal raw.
		stdin := int(os.Stdin.Fd())
		state, stateErr := term.GetState(stdin)
		// Not syscmd: it needs the terminal, so dnstm's process group.
		cmd := exec.Command(binary)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		err := cmd.Run()
		signal.Stop(ints)
		if stateErr == nil {
			_ = term.Restore(stdin, state)
		}
		if err != nil {
			ui.WaitForEnter() // before the menu covers what it printed
			return fmt.Errorf("sshtun-user: %w", err)
		}
		return nil
	}

	// Use syscall.Exec to replace the current process with sshtun-user
	// This allows sshtun-user to run in fully interactive mode
	if err := syscall.Exec(binary, []string{binary}, os.Environ()); err != nil {
		return err
	}

	// This line is never reached as Exec replaces the process
	return nil
}
