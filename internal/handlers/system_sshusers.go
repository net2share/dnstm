package handlers

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/transport"
	"github.com/net2share/go-corelib/tui"
)

func init() {
	actions.SetSystemHandler(actions.ActionSSHUsers, HandleSSHUsers)
}

// HandleSSHUsers launches the sshtun-user binary. From the menu it returns to
// the menu afterwards; on the command line sshtun-user replaces dnstm.
func HandleSSHUsers(ctx *actions.Context) error {
	binary, err := transport.SSHTunUserBinaryPath()
	if err != nil {
		return actions.NewActionError(
			"sshtun-user is not installed",
			"Run 'dnstm install' first",
		)
	}

	if ctx.IsInteractive {
		tui.EndSession()
		defer tui.BeginSession()
		// Ctrl-C reaches dnstm too, which must outlive sshtun-user. Caught
		// rather than ignored: sshtun-user would inherit that.
		ints := make(chan os.Signal, 1)
		signal.Notify(ints, os.Interrupt)
		defer signal.Stop(ints)
		// Not syscmd: it needs the terminal, so dnstm's process group.
		cmd := exec.Command(binary)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			tui.WaitForEnter() // before the menu covers what it printed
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
