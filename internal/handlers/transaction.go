package handlers

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/network"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/reversesvc"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
)

// healthCheckDelay is how long services must stay up after starting before
// a change counts as applied. systemctl start returns as soon as a simple
// service has forked, so a crash on bind shows up only afterwards.
var healthCheckDelay = 3 * time.Second

// secondCheckDelay is how much longer a service that systemd restarted is
// watched.
var secondCheckDelay = service.SettleTime

// heldSignals are held while dnstm changes services. An SSH session
// carried by a tunnel being switched may drop midway (SIGHUP), and stopping
// halfway would leave nothing on port 53.
var heldSignals = []os.Signal{syscall.SIGHUP, syscall.SIGPIPE, os.Interrupt, syscall.SIGTERM, syscall.SIGQUIT}

// Seams for tests: the real snapshot and service state touch the system.
var (
	takeStateSnapshot = func() (stateSnapshot, error) { return takeSnapshot() }
	isServiceActive   = service.IsServiceActive
	isServiceEnabled  = service.IsServiceEnabled
	serviceStates     = service.States
	loadConfig        = config.Load
	portHolders       = network.PortHolders
)

// stateSnapshot is a recorded config and service state that can be put back.
type stateSnapshot interface {
	restore() error
	runningUnits() []string
}

// changeServices runs change, which may stop, rewrite and start dnstm's
// services, as one transaction. If change fails, or a service named by
// mustRun (evaluated after change) is not running healthCheckDelay later,
// the config, unit files and service states are restored to what they were.
// A change that fails with router.ErrNotApplied touched nothing and is not
// restored. The firewall is not restored: every mode needs port 53 open.
func changeServices(ctx *actions.Context, change func() error, mustRun func() []string) error {
	defer holdSignals(heldSignals...)()

	snap, err := takeStateSnapshot()
	if err != nil {
		return fmt.Errorf("failed to record the current state: %w", err)
	}
	err = change()
	if errors.Is(err, router.ErrNotApplied) {
		return err
	}
	if err == nil {
		err = checkRunning(mustRun())
	}
	if err == nil {
		return nil
	}

	ctx.Output.Info("Restoring the previous state...")
	restoreErr := snap.restore()
	if restoreErr == nil {
		restoreErr = checkRunning(snap.runningUnits())
	}
	// The failed change modified the in-memory config; reload it in place so
	// every holder of the pointer sees the restored one.
	if fresh, loadErr := loadConfig(); loadErr == nil {
		if ctx.Config != nil {
			*ctx.Config = *fresh
		} else {
			ctx.Config = fresh
		}
	}
	if restoreErr != nil {
		return fmt.Errorf("%w\nrestoring the previous state was incomplete: %v\nfix the cause, then run 'dnstm router start'", err, restoreErr)
	}
	return fmt.Errorf("%w (previous state restored)", err)
}

// checkRunning waits healthCheckDelay and reports the services that are not
// running by then. One that keeps crashing counts as running each time
// systemd tries it again. So one that was restarted just now is watched for
// longer, and must stay in the same run: it may only have waited for the SOCKS
// proxy.
func checkRunning(names []string) error {
	return downError(notRunning(names))
}

func downError(down []string) error {
	if len(down) == 0 {
		return nil
	}
	return fmt.Errorf("services did not stay running: %s (see journalctl -u %s)", strings.Join(down, ", "), down[0])
}

// notRunning returns the services that checkRunning reports.
func notRunning(names []string) (down []string) {
	if len(names) == 0 {
		return nil
	}
	time.Sleep(healthCheckDelay)
	states := serviceStates(names)
	var restarted []string
	for _, name := range names {
		if !states[name].Active {
			down = append(down, name)
		} else if states[name].Restarted && states[name].Age < secondCheckDelay {
			restarted = append(restarted, name)
		}
	}
	if len(down) == 0 && len(restarted) > 0 {
		time.Sleep(secondCheckDelay)
		later := serviceStates(restarted)
		for _, name := range restarted {
			if !later[name].Active || later[name].Run != states[name].Run {
				down = append(down, name)
			}
		}
	}
	return down
}

// dnsService returns the service that takes the queries of resolvers under
// this config, and the address on which it listens.
func dnsService(cfg *config.Config) (name, address string) {
	if cfg.IsSingleMode() {
		return router.GetServiceName(cfg.Route.Active), config.DefaultListenAddress
	}
	return dnsrouter.ServiceName, cmp.Or(cfg.Listen.Address, config.DefaultListenAddress)
}

// dnsPortTaken says which programs hold the port of dnsService, or returns "".
// Ask only if that service is down: it would be named itself.
func dnsPortTaken(cfg *config.Config) string {
	_, address := dnsService(cfg)
	host, portName, err := net.SplitHostPort(network.ResolveListenAddress(address))
	if err != nil {
		return ""
	}
	port, err := net.LookupPort("udp", portName)
	if err != nil {
		return ""
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		host = "" // a socket on any address is in the way
	}
	holders := portHolders(port, host)
	if holders == "" {
		return ""
	}
	return fmt.Sprintf("port %d is in use by %s", port, holders)
}

// tunnelPrograms are the names of the programs that tunnels run, as ss shows
// them: at most 15 characters.
var tunnelPrograms = regexp.MustCompile(`\b(vaydns-server|dnstt-server|slipstream-serv|ssserver)\b`)

// ownHolder returns the running service of dnstm that has the port of dnsService
// in its place, as after the config was lost, or "". taken is what dnsPortTaken
// says. Without names of programs in it, any may be meant.
func ownHolder(cfg *config.Config, taken string) string {
	if taken == "" {
		return ""
	}
	unnamed := !strings.Contains(taken, "(")
	want, _ := dnsService(cfg)
	if want != dnsrouter.ServiceName && isServiceActive(dnsrouter.ServiceName) && (unnamed || strings.Contains(taken, "(dnstm")) {
		return dnsrouter.ServiceName
	}
	if !unnamed && !tunnelPrograms.MatchString(taken) {
		return ""
	}
	units, _ := router.InstalledTunnelUnits()
	for _, name := range units {
		if name != want && isServiceActive(name) && router.ListensOutside(strings.TrimPrefix(name, router.ServicePrefix)) {
			return name
		}
	}
	return ""
}

// downDNSError is downError, and if dnsService is down, it names what holds its
// port.
func downDNSError(cfg *config.Config, down []string) error {
	err := downError(down)
	if name, _ := dnsService(cfg); !slices.Contains(down, name) || isServiceActive(name) {
		return err
	}
	taken := dnsPortTaken(cfg)
	if own := ownHolder(cfg, taken); own != "" {
		return fmt.Errorf("%w\nits port is in use by %s, which still runs with an older config; stop it with 'systemctl disable --now %s' and try again", err, own, own)
	}
	if taken != "" {
		return fmt.Errorf("%w\n%s; stop it and try again", err, taken)
	}
	return err
}

// stopTunnel is a seam for tests.
var stopTunnel = func(t *config.TunnelConfig) error { return router.NewTunnel(t).Stop() }

// proxiedTunnels returns the tunnels among the named services that connect
// out through the SOCKS proxy.
func proxiedTunnels(cfg *config.Config, names []string) []*config.TunnelConfig {
	var tunnels []*config.TunnelConfig
	for i := range cfg.Tunnels {
		t := &cfg.Tunnels[i]
		if b := cfg.GetBackendByTag(t.Backend); b != nil && b.BlocksPrivate() && slices.Contains(names, router.GetServiceName(t.Tag)) {
			tunnels = append(tunnels, t)
		}
	}
	return tunnels
}

// withReverse adds the other service of each reverse tunnel among the named
// services: the tunnel's unit starts it.
func withReverse(cfg *config.Config, names []string) []string {
	names = slices.Clone(names)
	for i := range cfg.Tunnels {
		t := &cfg.Tunnels[i]
		other := reversesvc.ServiceName(t.Tag)
		if j := slices.Index(names, router.GetServiceName(t.Tag)); cfg.IsReverse(t) && j >= 0 && !slices.Contains(names, other) {
			// Before the tunnel's, which waits for it: messages name the log of
			// the first that fails.
			names = slices.Insert(names, j, other)
		}
	}
	return names
}

// checkTunnels is checkRunning for tunnels just started. Those that connect
// out through the SOCKS proxy are stopped if it does not run: whatever else
// listens on its port may let their clients reach private addresses.
func checkTunnels(cfg *config.Config, names []string) error {
	names = withReverse(cfg, names)
	proxied := proxiedTunnels(cfg, names)
	if len(proxied) > 0 && !slices.Contains(names, proxy.ServiceName) {
		names = append(slices.Clone(names), proxy.ServiceName)
	}
	down := notRunning(names)
	// A proxy that keeps crashing, as while another program holds its port,
	// may be active right now.
	if len(proxied) > 0 && len(down) > 0 && !slices.Contains(down, proxy.ServiceName) {
		down = append(down, notRunning([]string{proxy.ServiceName})...)
	}
	err := downDNSError(cfg, down)
	if len(proxied) == 0 || !slices.Contains(down, proxy.ServiceName) && isServiceActive(proxy.ServiceName) {
		return err
	}
	errs := []error{err}
	for _, t := range proxied {
		if err := stopTunnel(t); err != nil {
			errs = append(errs, fmt.Errorf("tunnel '%s' still runs, without block_private: %w", t.Tag, err))
			continue
		}
		errs = append(errs, fmt.Errorf("tunnel '%s' was stopped: its backend has block_private, which needs the SOCKS proxy; if another program holds port %d, stop it, then run 'dnstm tunnel start -t %s'", t.Tag, cfg.Proxy.Port, t.Tag))
	}
	return errors.Join(errs...)
}

// held is the first signal (other than SIGPIPE, which only makes writes
// fail) received while signals were held.
var held struct {
	sync.Mutex
	sig os.Signal
}

// holdSignals delays sigs until the returned function is called, so they
// cannot terminate dnstm midway through a change. The first one received
// is kept for RaiseHeldSignal, so Ctrl-C, SIGTERM or a hangup still take
// effect once the command has finished and reported its result. Handlers
// registered elsewhere (the TUI's) still receive the signals as they
// arrive. The commands dnstm runs are started in their own process group
// (syscmd), so terminal signals do not reach them.
func holdSignals(sigs ...os.Signal) (release func()) {
	ch := make(chan os.Signal, 8)
	signal.Notify(ch, sigs...)

	note := func(s os.Signal) {
		held.Lock()
		if held.sig == nil && s != syscall.SIGPIPE {
			held.sig = s
		}
		held.Unlock()
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case s := <-ch:
				note(s)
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
			wg.Wait()
			for len(ch) > 0 {
				note(<-ch)
			}
		})
	}
}

// raise delivers sig to dnstm with its default action. A signal that was
// ignored when dnstm started (SIGHUP under nohup) stays ignored, and dnstm
// carries on.
var raise = func(sig syscall.Signal) {
	signal.Reset(sig)
	_ = syscall.Kill(os.Getpid(), sig)
	time.Sleep(100 * time.Millisecond)
}

// signalHeld reports whether a signal held during a change awaits
// RaiseHeldSignal.
func signalHeld() bool {
	held.Lock()
	defer held.Unlock()
	return held.sig != nil
}

// RaiseHeldSignal delivers the signal held during a change, if any. Call it
// once the command (or, in the menu, the action) has reported its result.
func RaiseHeldSignal() {
	held.Lock()
	s := held.sig
	held.sig = nil
	held.Unlock()
	if sig, ok := s.(syscall.Signal); ok {
		raise(sig)
	}
}
