package syscmd

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
)

// Set by tests, these replace the functions they are named after.
var (
	CommandHook     func(name string, args ...string) *exec.Cmd
	LookPathHook    func(name string) (string, error)
	LookupUserHook  func(name string) (*user.User, error)
	LookupGroupHook func(name string) (*user.Group, error)
	GeteuidHook     func() int
)

// refused returns a command that fails to start: a test that forgets
// CommandHook must not change the machine it runs on.
func refused(name string, args ...string) *exec.Cmd {
	return &exec.Cmd{Path: name, Args: append([]string{name}, args...),
		Err: fmt.Errorf("test ran %q without a syscmd.CommandHook", append([]string{name}, args...))}
}

// LookPath is exec.LookPath.
func LookPath(name string) (string, error) {
	if LookPathHook != nil {
		return LookPathHook(name)
	}
	return exec.LookPath(name)
}

// LookupUser is user.Lookup.
func LookupUser(name string) (*user.User, error) {
	if LookupUserHook != nil {
		return LookupUserHook(name)
	}
	return user.Lookup(name)
}

// LookupGroup is user.LookupGroup.
func LookupGroup(name string) (*user.Group, error) {
	if LookupGroupHook != nil {
		return LookupGroupHook(name)
	}
	return user.LookupGroup(name)
}

// Geteuid is os.Geteuid.
func Geteuid() int {
	if GeteuidHook != nil {
		return GeteuidHook()
	}
	return os.Geteuid()
}
