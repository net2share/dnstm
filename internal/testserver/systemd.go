//go:build linux

package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/net2share/dnstm/internal/dnsrouter"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/service"
)

// Unit is the state of a systemd unit.
type Unit struct {
	Running bool
	// Failing units exit as soon as they start. systemd starts them again
	// after some seconds, for which a test calls RetryFailing.
	Failing bool
	Enabled bool
}

func (u Unit) active() bool { return u.Running || u.Failing }

// process is what a running unit runs: its text when it started, which later
// changes of the file do not reach, and the UDP addresses it listens on.
type process struct {
	text    string
	listens []string
}

// systemctl does what systemd does with dnstm's units. A changed unit file
// counts from the next daemon-reload, and an address can be used once.
func (s *Server) systemctl(args ...string) (string, int) {
	s.adopt()
	name := strings.TrimSuffix(args[len(args)-1], ".service")
	switch args[0] {
	case "daemon-reload":
		s.reload()
		return "", 0
	case "show": // -p PROPERTY --value UNIT
		if len(args) != 5 {
			s.t.Errorf("the test server's systemctl does not know %q", args)
			return "", 1
		}
		text, _ := s.load(name)
		return strings.Join(settings(text, args[2]), " ") + "\n", 0
	case "is-active":
		switch u := s.Units[name]; {
		case u.Running:
			return "active\n", 0
		case u.Failing:
			return "activating\n", 3
		}
		return "inactive\n", 3
	case "is-enabled":
		target, _ := os.Readlink(service.GetServicePath(name))
		switch {
		case target == os.DevNull:
			return "masked\n", 1
		case !service.IsServiceInstalled(name):
			return "not-found\n", 4
		case s.Units[name].Enabled:
			return "enabled\n", 0
		}
		return "disabled\n", 1
	case "enable", "disable":
		if !service.IsServiceInstalled(name) {
			return "Unit " + name + ".service does not exist\n", 1
		}
		s.reload() // as the real one does
		if text, _ := s.load(name); text == "" && args[0] == "enable" {
			return "Unit " + name + ".service is masked\n", 1
		}
		u := s.Units[name]
		u.Enabled = args[0] == "enable"
		s.Units[name] = u
		return "", 0
	case "start", "stop", "restart", "reset-failed":
	default:
		s.t.Errorf("the test server's systemctl does not know %q", args)
		return "", 1
	}

	text, ok := s.load(name)
	switch {
	case !ok && !s.Units[name].active():
		return "Unit " + name + ".service not found.\n", 5
	case text == "" && (args[0] == "start" || args[0] == "restart"):
		return "Unit " + name + ".service is masked.\n", 1
	}
	started := true
	switch args[0] {
	case "start":
		started = s.start(name)
	case "stop":
		s.stop(name)
		for _, n := range s.partOf(name) {
			s.log("stop", n, name)
			s.stop(n)
		}
	case "restart":
		parts := s.partOf(name)
		for _, n := range parts {
			s.stop(n)
		}
		s.stop(name)
		started = s.start(name)
		for _, n := range parts {
			s.log("restart", n, name)
			s.start(n)
		}
	}
	if !started {
		return "Job for " + name + ".service failed because the control process exited with error code.\n", 1
	}
	return "", 0
}

// reload reads the unit files again.
func (s *Server) reload() {
	clear(s.loaded)
	names, err := service.InstalledServices("")
	if err != nil {
		s.t.Fatal(err)
	}
	for _, n := range names {
		s.load(n)
	}
}

// adopt starts the processes of units that the test itself set to Running.
func (s *Server) adopt() {
	for name, u := range s.Units {
		if _, ok := s.processes[name]; u.Running && !ok {
			text, _ := s.load(name)
			s.processes[name] = process{text: text, listens: s.listens(name, text)}
		}
	}
}

// log adds what systemd does by itself to Calls.
func (s *Server) log(action, name, because string) {
	s.Calls = append(s.Calls, fmt.Sprintf("systemd: %s %s with %s", action, name, because))
}

// load returns a unit's text as systemd knows it, which is empty for a masked
// unit. A unit that systemd does not know yet is read from its file.
func (s *Server) load(name string) (text string, ok bool) {
	if text, ok = s.loaded[name]; ok {
		return text, true
	}
	data, err := os.ReadFile(service.GetServicePath(name))
	if err != nil {
		return "", false
	}
	s.loaded[name] = s.strip(string(data))
	return s.loaded[name], true
}

// settings returns the values of a setting in a unit's text.
func settings(text, key string) []string {
	var values []string
	for line := range strings.Lines(text) {
		if v, ok := strings.CutPrefix(line, key+"="); ok {
			values = append(values, strings.Fields(v)...)
		}
	}
	return values
}

// partOf returns the active units that stop and restart with unit name.
func (s *Server) partOf(name string) []string {
	var names []string
	for _, n := range slices.Sorted(maps.Keys(s.Units)) {
		text, _ := s.load(n)
		if s.Units[n].active() && slices.Contains(settings(text, "PartOf"), name+".service") {
			names = append(names, n)
		}
	}
	return names
}

// start starts a unit. As systemctl, it reports only a failed start check: a
// program that exits at once has started.
func (s *Server) start(name string) (ok bool) {
	u := s.Units[name]
	if u.Running {
		return true
	}
	text, _ := s.load(name)
	for _, w := range settings(text, "Wants") {
		w, isService := strings.CutSuffix(w, ".service")
		if t, _ := s.load(w); isService && t != "" && !s.Units[w].active() {
			s.log("start", w, name)
			s.start(w)
		}
	}
	p := process{text: text, listens: s.listens(name, text)}
	hasCheck := len(settings(text, "ExecStartPre")) > 0
	// The only check there is: dnstm socks check.
	ok = !hasCheck || s.canRun(text) && s.Units[proxy.ServiceName].Running
	u.Running = ok && s.canRun(text) && !slices.ContainsFunc(p.listens, s.listening)
	u.Failing = !u.Running
	s.Units[name] = u
	if u.Running {
		s.processes[name] = p
	}
	return ok
}

// canRun reports whether a unit's user, group and program exist.
func (s *Server) canRun(text string) bool {
	for _, u := range settings(text, "User") {
		if _, ok := s.Users[u]; !ok {
			return false
		}
	}
	for _, g := range settings(text, "Group") {
		if _, ok := s.Groups[g]; !ok {
			return false
		}
	}
	command := settings(text, "ExecStart")
	if len(command) == 0 {
		return false
	}
	_, err := os.Stat(s.Path(strings.Trim(command[0], `"`)))
	return err == nil
}

func (s *Server) stop(name string) {
	u := s.Units[name]
	u.Running, u.Failing = false, false
	s.Units[name] = u
	delete(s.processes, name)
}

// RetryFailing lets the time pass after which systemd starts the failing
// units again.
func (s *Server) RetryFailing() {
	s.adopt()
	for _, name := range slices.Sorted(maps.Keys(s.Units)) {
		if s.Units[name].Failing {
			s.start(name)
		}
	}
}

// listening reports whether a unit or another program has the UDP address.
func (s *Server) listening(addr string) bool {
	s.adopt()
	_, port, _ := net.SplitHostPort(addr)
	if n, _ := strconv.Atoi(port); s.UsedPorts[n] {
		return true
	}
	for _, p := range s.processes {
		if slices.Contains(p.listens, addr) {
			return true
		}
	}
	return false
}

// holder names the unit or program that has the UDP address.
func (s *Server) holder(addr string) string {
	for name, p := range s.processes {
		if slices.Contains(p.listens, addr) {
			return name
		}
	}
	return "other"
}

var (
	udpFlag  = regexp.MustCompile(` -udp (\S+)`)
	hostFlag = regexp.MustCompile(` --dns-listen-host (\S+)`)
	portFlag = regexp.MustCompile(` --dns-listen-port (\S+)`)
	fileFlag = regexp.MustCompile(` -c (\S+)`)
)

// listens returns the UDP addresses that the unit's program listens on.
func (s *Server) listens(name, text string) []string {
	if name == dnsrouter.ServiceName {
		return []string{IP + ":53"}
	}
	command := " " + strings.ReplaceAll(strings.Join(settings(text, "ExecStart"), " "), `"`, "")
	if m := udpFlag.FindStringSubmatch(command); m != nil {
		return []string{m[1]}
	}
	host, port := hostFlag.FindStringSubmatch(command), portFlag.FindStringSubmatch(command)
	if host != nil && port != nil {
		return []string{net.JoinHostPort(host[1], port[1])}
	}
	if m := fileFlag.FindStringSubmatch(command); m != nil && strings.Contains(command, "/ssserver ") {
		var c struct {
			Server string `json:"server"`
			Port   int    `json:"server_port"`
		}
		data, err := os.ReadFile(s.Path(m[1]))
		if err == nil {
			err = json.Unmarshal(data, &c)
		}
		if err != nil {
			s.t.Errorf("%s would not start: %v", name, err)
			return nil
		}
		return []string{net.JoinHostPort(c.Server, strconv.Itoa(c.Port))}
	}
	return nil
}

// Unit returns the text of a unit file.
func (s *Server) Unit(name string) string {
	s.t.Helper()
	return s.ReadFile(filepath.Join("/etc/systemd/system", name+".service"))
}

// Running returns the unit text that the unit's process started with, or ""
// if it does not run.
func (s *Server) Running(name string) string {
	s.adopt()
	return s.processes[name].text
}

// ss lists who listens on a port, for -Hlunp "sport = :PORT".
func (s *Server) ss(args ...string) (string, int) {
	addr := IP + strings.TrimPrefix(args[len(args)-1], "sport = ")
	if !s.listening(addr) {
		return "", 0
	}
	return fmt.Sprintf("UNCONN 0 0 %s 0.0.0.0:* users:((%q,pid=1,fd=3))\n", addr, s.holder(addr)), 0
}
