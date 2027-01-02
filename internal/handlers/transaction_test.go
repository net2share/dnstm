package handlers

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/service"
)

type fakeSnapshot struct {
	restored   int
	restoreErr error
	running    []string
}

func (f *fakeSnapshot) restore() error         { f.restored++; return f.restoreErr }
func (f *fakeSnapshot) runningUnits() []string { return f.running }

// fakeSystem replaces the snapshot, service state and config loading, so
// nothing here touches the real system.
func fakeSystem(t *testing.T, snap *fakeSnapshot, active map[string]bool, onDisk *config.Config) {
	t.Helper()
	prevSnap, prevActive, prevLoad, prevDelay := takeStateSnapshot, isServiceActive, loadConfig, healthCheckDelay
	fakeStates(t, func(name string) service.State { return service.State{Active: active[name]} })
	takeStateSnapshot = func() (stateSnapshot, error) { return snap, nil }
	isServiceActive = func(name string) bool { return active[name] }
	loadConfig = func() (*config.Config, error) { c := *onDisk; return &c, nil }
	healthCheckDelay = 0
	t.Cleanup(func() {
		takeStateSnapshot, isServiceActive, loadConfig, healthCheckDelay = prevSnap, prevActive, prevLoad, prevDelay
	})
}

// fakeStates replaces what systemd says about the services.
func fakeStates(t *testing.T, state func(name string) service.State) {
	prevStates, prevSecond := serviceStates, secondCheckDelay
	t.Cleanup(func() { serviceStates, secondCheckDelay = prevStates, prevSecond })
	secondCheckDelay = time.Millisecond
	serviceStates = func(names []string) map[string]service.State {
		states := map[string]service.State{}
		for _, name := range names {
			states[name] = state(name)
		}
		return states
	}
}

func TestCheckRunning(t *testing.T) {
	if secondCheckDelay <= service.RestartDelay {
		t.Error("the second look comes before systemd has tried again")
	}
	up, down := service.State{Active: true, Run: "1"}, service.State{}
	retried, again := service.State{Active: true, Restarted: true, Run: "2"}, service.State{Active: true, Restarted: true, Run: "3"}
	for name, tt := range map[string]struct {
		looks []service.State // what each look at the service "x" sees
		ok    bool
	}{
		"runs":                      {[]service.State{up}, true},
		"stopped":                   {[]service.State{down}, false},
		"crashes, seen in a retry":  {[]service.State{retried, down}, false},
		"crashes in the same run":   {[]service.State{retried, {Restarted: true, Run: "2"}}, false},
		"crashes, seen in retries":  {[]service.State{retried, again}, false},
		"restarted long ago":        {[]service.State{{Active: true, Restarted: true, Age: time.Hour}}, true},
		"started late, then stayed": {[]service.State{retried, retried}, true},
	} {
		t.Run(name, func(t *testing.T) {
			defer func(d time.Duration) { healthCheckDelay = d }(healthCheckDelay)
			healthCheckDelay = 0
			looks := 0
			fakeStates(t, func(name string) service.State {
				if name != "x" {
					return up
				}
				looks++
				return tt.looks[looks-1]
			})
			err := checkRunning([]string{"y", "x"})
			if (err == nil) != tt.ok || looks != len(tt.looks) {
				t.Errorf("got %v after %d looks", err, looks)
			}
			if err != nil && !strings.Contains(err.Error(), "running: x (") {
				t.Errorf("the message names the wrong service: %v", err)
			}
		})
	}
}

// A service that is down does not hide another one that keeps crashing.
func TestNotRunningBoth(t *testing.T) {
	defer func(d time.Duration) { healthCheckDelay = d }(healthCheckDelay)
	healthCheckDelay = 0
	looks := 0
	fakeStates(t, func(name string) service.State {
		if name == "down" {
			return service.State{}
		}
		looks++
		return service.State{Active: looks == 1, Restarted: true, Run: "2"}
	})
	if got := notRunning([]string{"crashes", "down"}); !slices.Equal(got, []string{"down", "crashes"}) {
		t.Errorf("got %q", got)
	}
}

// What holds port 53 is named if the service that needs it is down.
func TestDownDNSError(t *testing.T) {
	defer func(old func(int, string) string, units string) { portHolders, service.UnitDir = old, units }(portHolders, service.UnitDir)
	service.UnitDir = t.TempDir()
	for name, tt := range map[string]struct {
		mode, listen, down string
		holders            string
		active             bool
		port               int // asked about; 0 if not asked
		want               string
	}{
		"active tunnel":           {mode: "single", down: "dnstm-a", holders: "0.0.0.0:53 (named)", port: 53, want: "port 53 is in use by 0.0.0.0:53 (named); stop it"},
		"nothing holds it":        {mode: "single", down: "dnstm-a", port: 53},
		"another tunnel":          {mode: "single", down: "dnstm-b", holders: "0.0.0.0:53"},
		"DNS router":              {mode: "multi", down: "dnstm-dnsrouter", holders: "*:53", port: 53, want: "in use by *:53; stop it"},
		"own listen address":      {mode: "multi", listen: "192.0.2.1:5353", down: "dnstm-dnsrouter", holders: "192.0.2.1:5353", port: 5353, want: "port 5353 is in use"},
		"tunnel behind it":        {mode: "multi", down: "dnstm-a", holders: "0.0.0.0:53 (dnstm)"},
		"up again, holds it":      {mode: "single", down: "dnstm-a", active: true, holders: "0.0.0.0:53 (vaydns-server)"},
		"nonsense listen address": {mode: "multi", listen: "x", down: "dnstm-dnsrouter", holders: "0.0.0.0:53"},
	} {
		t.Run(name, func(t *testing.T) {
			fakeSystem(t, &fakeSnapshot{}, map[string]bool{tt.down: tt.active}, nil)
			asked := 0
			portHolders = func(port int, ip string) string {
				asked = port
				if tt.listen == "192.0.2.1:5353" && ip != "192.0.2.1" {
					t.Errorf("asked about address %q", ip)
				}
				return tt.holders
			}
			cfg := &config.Config{Listen: config.ListenConfig{Address: tt.listen}, Route: config.RouteConfig{Mode: tt.mode, Active: "a"}}
			err := downDNSError(cfg, []string{tt.down})
			if err == nil || !strings.HasPrefix(err.Error(), "services did not stay running: "+tt.down) || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
			if asked != tt.port || tt.want == "" && strings.Contains(err.Error(), "in use") {
				t.Errorf("asked about port %d, want %d: %v", asked, tt.port, err)
			}
		})
	}
	if err := downDNSError(&config.Config{}, nil); err != nil {
		t.Errorf("nothing is down: %v", err)
	}
	portHolders = func(_ int, ip string) string { return "asked for " + ip }
	cfg := &config.Config{Listen: config.ListenConfig{Address: "[::]:53"}, Route: config.RouteConfig{Mode: "multi"}}
	if got := dnsPortTaken(cfg); got != "port 53 is in use by asked for " {
		t.Errorf("listening on every address: %q", got)
	}
}

// After the config was lost, dnstm's own services may hold port 53. They are no
// other program, and must not come back at the next boot.
func TestOwnHolder(t *testing.T) {
	defer func(old func(int, string) string, units string) { portHolders, service.UnitDir = old, units }(portHolders, service.UnitDir)
	service.UnitDir = t.TempDir()
	for name, address := range map[string]string{"dnstm-old": "192.0.2.1:53", "dnstm-behind": "127.0.0.1:5310"} {
		unit := "[Service]\nExecStart=\"/usr/local/bin/vaydns-server\" \"-udp\" \"" + address + "\" \"-mtu\" \"1232\"\n"
		if err := os.WriteFile(service.GetServicePath(name), []byte(unit), 0644); err != nil {
			t.Fatal(err)
		}
	}
	single, multi := &config.Config{Route: config.RouteConfig{Mode: "single", Active: "a"}}, &config.Config{Route: config.RouteConfig{Mode: "multi"}}
	for name, tt := range map[string]struct {
		cfg     *config.Config
		holders string
		active  []string
		want    string
	}{
		"the router, now single":               {single, "192.0.2.1:53 (dnstm)", []string{"dnstm-dnsrouter", "dnstm-behind"}, "dnstm-dnsrouter"},
		"a tunnel, now single":                 {single, "192.0.2.1:53 (vaydns-server)", []string{"dnstm-old"}, "dnstm-old"},
		"a tunnel, now multi":                  {multi, "192.0.2.1:53 (vaydns-server)", []string{"dnstm-old", "dnstm-behind"}, "dnstm-old"},
		"no names of programs":                 {single, "192.0.2.1:53", []string{"dnstm-dnsrouter"}, "dnstm-dnsrouter"},
		"another program, tunnels run":         {multi, "*:53 (named)", []string{"dnstm-behind"}, ""},
		"another program, nothing runs":        {single, "*:53 (named)", nil, ""},
		"another program, router elsewhere":    {single, "192.0.2.2:53 (named)", []string{"dnstm-dnsrouter"}, ""},
		"another program, tunnel elsewhere":    {multi, "192.0.2.2:5353 (named)", []string{"dnstm-old"}, ""},
		"a tunnel's program that is no unit's": {multi, "*:53 (slipstream-serv)", []string{"dnstm-behind"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			active := map[string]bool{}
			for _, a := range tt.active {
				active[a] = true
			}
			fakeSystem(t, &fakeSnapshot{}, active, nil)
			portHolders = func(int, string) string { return tt.holders }
			wanted, _ := dnsService(tt.cfg)
			out := &installOutput{}
			reportInstalled(&actions.Context{Output: out}, tt.cfg, nil)
			if quiet := tt.want != ""; quiet != (len(out.lines) == 1) {
				t.Errorf("install said %q", out.lines)
			}
			want := "port 53 is in use by " + tt.holders + "; stop it"
			if tt.want != "" {
				want = "in use by " + tt.want + ", which still runs with an older config; stop it with 'systemctl disable --now " + tt.want + "'"
			}
			if err := downDNSError(tt.cfg, []string{wanted}); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("got %v, want %q", err, want)
			}
		})
	}
}

func TestChangeServices(t *testing.T) {
	onDisk := &config.Config{Route: config.RouteConfig{Mode: "single", Active: "old"}}
	failed := errors.New("start failed")
	cases := []struct {
		name         string
		change       error
		active       map[string]bool
		restoreErr   error
		wantErr      string // "" = success
		wantRestored int
	}{
		{"applied and running", nil, map[string]bool{"dnstm-new": true}, nil, "", 0},
		{"nothing changed", fmt.Errorf("bad tunnel (%w)", router.ErrNotApplied), nil, nil, "nothing was changed", 0},
		{"change failed", failed, map[string]bool{"dnstm-old": true}, nil, "previous state restored", 1},
		{"did not stay running", nil, map[string]bool{"dnstm-old": true}, nil, "did not stay running: dnstm-new", 1},
		{"restored but old not running", failed, nil, nil, "restoring the previous state was incomplete", 1},
		{"restore failed", failed, map[string]bool{"dnstm-old": true}, errors.New("disk full"), "incomplete: disk full", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			snap := &fakeSnapshot{restoreErr: c.restoreErr, running: []string{"dnstm-old"}}
			fakeSystem(t, snap, c.active, onDisk)
			cfg := &config.Config{Route: config.RouteConfig{Mode: "single", Active: "new"}}
			ctx := &actions.Context{Config: cfg, Output: NewTUIOutput()}

			err := changeServices(ctx, func() error { return c.change }, func() []string { return []string{"dnstm-new"} })
			if c.wantErr == "" && err != nil || c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)) {
				t.Fatalf("err = %v, want %q", err, c.wantErr)
			}
			if snap.restored != c.wantRestored {
				t.Errorf("restored %d times, want %d", snap.restored, c.wantRestored)
			}
			// After a restore, the handler's own pointer sees the config on disk.
			if c.wantRestored > 0 && cfg.Route.Active != "old" {
				t.Errorf("handler config still has active=%q after the restore", cfg.Route.Active)
			}
		})
	}
}

// waitFor polls cond for up to 2 seconds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestHeldSignalIsRaisedAfterTheCommand(t *testing.T) {
	var raised []syscall.Signal
	prev := raise
	raise = func(sig syscall.Signal) { raised = append(raised, sig) }
	defer func() { raise = prev }()

	// Stands in for a handler registered elsewhere (the TUI's), which still
	// sees the signals as they arrive. It also keeps them from terminating
	// the test once released.
	outer := make(chan os.Signal, 8)
	signal.Notify(outer, syscall.SIGHUP, syscall.SIGINT, syscall.SIGPIPE)
	defer signal.Stop(outer)

	release := holdSignals(syscall.SIGHUP, syscall.SIGINT, syscall.SIGPIPE)
	// One at a time: the runtime merges a signal sent again before the
	// first is delivered, and delivers pending ones by number.
	for i, sig := range []syscall.Signal{syscall.SIGPIPE, syscall.SIGHUP, syscall.SIGINT} {
		if err := syscall.Kill(os.Getpid(), sig); err != nil {
			t.Fatal(err)
		}
		waitFor(t, sig.String()+" to arrive", func() bool { return len(outer) == i+1 })
	}
	// The hold's own goroutine records signals as they arrive.
	waitFor(t, "a signal to be held", signalHeld)
	release()
	release() // idempotent
	if len(raised) != 0 {
		t.Fatalf("raised %v on release, want nothing until the command is done", raised)
	}
	RaiseHeldSignal()
	RaiseHeldSignal() // only once
	if len(raised) != 1 || raised[0] != syscall.SIGHUP {
		t.Errorf("raised %v, want one SIGHUP (the first, not SIGPIPE)", raised)
	}
	if signalHeld() {
		t.Error("signal still held after RaiseHeldSignal")
	}
}
