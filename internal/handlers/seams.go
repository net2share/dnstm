package handlers

import (
	"time"

	"github.com/net2share/dnstm/internal/seams"
)

func init() { seams.Paths(&installPath, &upgradeStatePath, &renamePlanPath) }

// SSHPortHook, set by tests, replaces the look at sshd's configuration.
var SSHPortHook func() string

// SetHealthCheckDelay lets tests shorten the wait of checkRunning. The
// returned func restores it.
func SetHealthCheckDelay(d time.Duration) (restore func()) {
	prev := healthCheckDelay
	healthCheckDelay = d
	return func() { healthCheckDelay = prev }
}
