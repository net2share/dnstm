package handlers

import (
	"net"
	"time"

	"github.com/net2share/dnstm/internal/seams"
)

func init() {
	seams.Paths(&installPath, &upgradeStatePath, &renamePlanPath)
	for _, dirs := range [][]string{hiddenHomes, hiddenTmps} {
		for i := range dirs {
			seams.Paths(&dirs[i])
		}
	}
}

// SSHPortHook, set by tests, replaces the look at sshd's configuration.
var SSHPortHook func() string

// DialSSHHook, set by tests, replaces the connection to the SSH server that a
// login is tried on.
var DialSSHHook func(addr string) (net.Conn, error)

func dialSSH(addr string, deadline time.Time) (net.Conn, error) {
	if DialSSHHook != nil {
		return DialSSHHook(addr)
	}
	return (&net.Dialer{Deadline: deadline}).Dial("tcp", addr)
}

// SetHealthCheckDelay lets tests shorten the wait of checkRunning. The
// returned func restores it.
func SetHealthCheckDelay(d time.Duration) (restore func()) {
	prev := healthCheckDelay
	healthCheckDelay = d
	return func() { healthCheckDelay = prev }
}
