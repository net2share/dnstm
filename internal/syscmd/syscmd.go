// Package syscmd runs the system commands dnstm uses to change services and
// firewall rules.
package syscmd

import (
	"os/exec"
	"syscall"
	"testing"
)

// Command returns a command that runs in its own process group. Signals the
// terminal sends to dnstm's process group (Ctrl-C, or a hangup when an SSH
// session carried by a tunnel drops) then cannot kill it halfway through a
// change; dnstm itself decides whether to stop or roll back. Use it only for
// commands whose output is captured: a background process group cannot read
// from the terminal.
func Command(name string, args ...string) *exec.Cmd {
	if CommandHook != nil {
		return CommandHook(name, args...)
	}
	if testing.Testing() {
		return refused(name, args...)
	}
	return Real(name, args...)
}

// Real is Command without the hook of tests.
func Real(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}
