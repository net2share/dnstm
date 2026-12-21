package handlers

import (
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/service"
)

// healthCheckDelay is how long services must stay up after starting before
// a change counts as applied. systemctl start returns as soon as a simple
// service has forked, so a crash on bind shows up only afterwards.
var healthCheckDelay = 3 * time.Second

// changeServices runs change, which may stop, rewrite and start dnstm's
// services, as one transaction. If change fails, or a service named by
// mustRun (evaluated after change) is not running healthCheckDelay later,
// the config, unit files and service states are restored to what they were.
func changeServices(ctx *actions.Context, change func() error, mustRun func() []string) error {
	// An SSH session carried by a tunnel being switched may drop midway;
	// stopping halfway would leave nothing on port 53.
	defer holdSignals(syscall.SIGHUP, syscall.SIGPIPE, os.Interrupt, syscall.SIGTERM)()

	snap, err := takeSnapshot()
	if err != nil {
		return fmt.Errorf("failed to record the current state: %w", err)
	}
	err = change()
	if err == nil {
		err = checkRunning(mustRun())
	}
	if err == nil {
		return nil
	}

	restoreErr := snap.restore()
	// The failed change modified the in-memory config; drop it.
	_ = ctx.Reload()
	if restoreErr != nil {
		return fmt.Errorf("%w; restoring the previous state was incomplete: %v", err, restoreErr)
	}
	return fmt.Errorf("%w (previous state restored)", err)
}

// checkRunning waits healthCheckDelay and reports the services that are not
// running by then.
func checkRunning(names []string) error {
	if len(names) == 0 {
		return nil
	}
	time.Sleep(healthCheckDelay)
	var down []string
	for _, name := range names {
		if !service.IsServiceActive(name) {
			down = append(down, name)
		}
	}
	if len(down) > 0 {
		return fmt.Errorf("services did not stay running: %s (see journalctl -u %s)", strings.Join(down, ", "), down[0])
	}
	return nil
}

// holdSignals routes sigs to a private channel that is drained and discarded
// until the returned function is called, so they neither terminate dnstm
// midway through a change nor interfere with handlers registered elsewhere
// (the TUI's). The commands dnstm runs during a change are started in their
// own process group (syscmd), so terminal signals do not reach them either.
func holdSignals(sigs ...os.Signal) (release func()) {
	ch := make(chan os.Signal, 8)
	signal.Notify(ch, sigs...)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-ch:
			case <-done:
				return
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			signal.Stop(ch)
			close(done)
		})
	}
}
