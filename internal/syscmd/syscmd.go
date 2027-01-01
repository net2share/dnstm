// Package syscmd runs the system commands dnstm uses to change services and
// firewall rules.
package syscmd

import (
	"context"
	"os/exec"
	"syscall"
)

// Command returns a command that runs in its own process group. Signals the
// terminal sends to dnstm's process group (Ctrl-C, or a hangup when an SSH
// session carried by a tunnel drops) then cannot kill it halfway through a
// change; dnstm itself decides whether to stop or roll back. Use it only for
// commands whose output is captured: a background process group cannot read
// from the terminal.
func Command(name string, args ...string) *exec.Cmd {
	return CommandContext(context.Background(), name, args...)
}

// CommandContext is Command for one that has to end with ctx.
func CommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}
