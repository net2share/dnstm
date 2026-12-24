// Package testserver simulates a server for tests: dnstm's handlers run
// against a temporary directory and a pretend systemd, as a normal user,
// without network, and touch nothing else on the machine.
package testserver

import (
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/fsutil"
	"github.com/net2share/dnstm/internal/handlers"
	"github.com/net2share/dnstm/internal/network"
	"github.com/net2share/dnstm/internal/proxy"
	"github.com/net2share/dnstm/internal/router"
	"github.com/net2share/dnstm/internal/seams"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/syscmd"
)

// IP is the server's address.
const IP = "203.0.113.10"

// Unit is what systemd knows about a unit.
type Unit struct{ Running, Enabled bool }

// Owner is what a file or directory was given to.
type Owner struct{ UID, GID int }

// Command pretends to run a program: it returns what the program prints and
// its exit code.
type Command func(args ...string) (out string, code int)

// Server is the simulated server. A test may change its fields at any time.
type Server struct {
	Root string
	// Units holds the units that were started or enabled, by name without
	// ".service".
	Units map[string]Unit
	// Users maps the system users to their uid, which is also the gid of
	// the group of the same name.
	Users map[string]int
	// Owners holds the ownership the server's files would have, by path
	// without Root. A directory's covers what was in it at that time.
	Owners map[string]Owner
	// Commands holds the programs there are, by name. Running another one
	// fails the test.
	Commands map[string]Command
	// Calls lists the commands run, with Root removed.
	Calls []string
	// UsedPorts holds the UDP ports that other programs hold.
	UsedPorts map[int]bool

	t testing.TB
}

// New starts a server with the dnstm user and every binary, but no config.
// Only one can exist at a time, so its test must not be parallel.
func New(t testing.TB) *Server {
	s := &Server{
		Root: t.TempDir(), Units: map[string]Unit{}, Users: map[string]int{"dnstm": 990},
		Owners: map[string]Owner{}, UsedPorts: map[int]bool{}, t: t,
	}
	s.Commands = map[string]Command{
		"systemctl": s.systemctl, "chown": s.chown, "chmod": s.chmod, "getent": s.getent, "useradd": s.useradd,
	}

	seams.SetRoot(s.Root)
	syscmd.CommandHook = s.command
	syscmd.LookPathHook = s.lookPath
	syscmd.LookupUserHook = s.lookupUser
	syscmd.LookupGroupHook = s.lookupGroup
	syscmd.GeteuidHook = func() int { return 0 }
	fsutil.ChownHook = func(path string, uid, gid int) error { s.own(path, uid, gid); return nil }
	network.ExternalIPHook = func() (string, error) { return IP, nil }
	network.IsUplinkHook = func() bool { return true }
	network.CheckUDPPortHook = func(port int) error {
		if s.UsedPorts[port] {
			return fmt.Errorf("UDP port %d is in use", port)
		}
		return nil
	}
	config.PortFreeHook = func(port int) bool { return !s.UsedPorts[port] }
	proxy.FindPortHook = func() (int, error) { return 10800, nil }
	router.AddressGoneHook = func(addr netip.Addr) bool { return addr.String() != IP && !addr.IsLoopback() }
	handlers.SSHPortHook = func() string { return "22" }
	restoreDelay := handlers.SetHealthCheckDelay(0)
	t.Cleanup(func() {
		restoreDelay()
		handlers.SSHPortHook = nil
		router.AddressGoneHook = nil
		proxy.FindPortHook = nil
		config.PortFreeHook = nil
		network.CheckUDPPortHook, network.IsUplinkHook, network.ExternalIPHook = nil, nil, nil
		fsutil.ChownHook = nil
		syscmd.GeteuidHook, syscmd.LookupGroupHook, syscmd.LookupUserHook = nil, nil, nil
		syscmd.LookPathHook, syscmd.CommandHook = nil, nil
		seams.SetRoot("/")
	})

	for _, dir := range []string{service.UnitDir, filepath.Dir(config.LockPath), binary.DefaultInstallDir} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	s.AddBinary("dnstm")
	for _, def := range binary.ServerBinaries() {
		t.Setenv(def.EnvVar, "") // would replace the server's own
		s.AddBinary(string(def.Type))
	}
	return s
}

// AddBinary puts an empty program in the install directory.
func (s *Server) AddBinary(name string) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(binary.DefaultInstallDir, name), []byte("#!/bin/false\n"), 0755); err != nil {
		s.t.Fatal(err)
	}
}

// Path returns where the server's file path really is.
func (s *Server) Path(path string) string { return filepath.Join(s.Root, path) }

// ReadFile returns the server's file path, with Root removed from its text.
func (s *Server) ReadFile(path string) string {
	s.t.Helper()
	data, err := os.ReadFile(s.Path(path))
	if err != nil {
		s.t.Fatal(err)
	}
	return s.strip(string(data))
}

// Unit returns the text of a unit file.
func (s *Server) Unit(name string) string {
	s.t.Helper()
	return s.ReadFile("/etc/systemd/system/" + name + ".service")
}

// strip turns real paths into the server's.
func (s *Server) strip(text string) string { return strings.ReplaceAll(text, s.Root, "") }

// command returns a real command that prints and exits as the pretended one
// did: exec.Cmd has no other way to give a result.
func (s *Server) command(name string, args ...string) *exec.Cmd {
	call := s.strip(strings.Join(append([]string{name}, args...), " "))
	s.Calls = append(s.Calls, call)
	run, ok := s.Commands[filepath.Base(name)]
	if !ok {
		s.t.Errorf("the test server has no command for: %s", call)
		return &exec.Cmd{Path: name, Args: []string{name}, Err: &exec.Error{Name: name, Err: exec.ErrNotFound}}
	}
	out, code := run(args...)
	return exec.Command("/bin/sh", "-c", `printf %s "$1"; exit "$2"`, "sh", out, strconv.Itoa(code))
}

func (s *Server) lookPath(name string) (string, error) {
	if _, ok := s.Commands[name]; ok {
		return "/usr/bin/" + name, nil
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

// systemctl knows the units by their files in UnitDir. It does not follow
// dependencies between units (PartOf=, Wants=).
func (s *Server) systemctl(args ...string) (string, int) {
	switch args[0] {
	case "daemon-reload":
		return "", 0
	case "show": // no property is set
		return "\n", 0
	}
	name := strings.TrimSuffix(args[len(args)-1], ".service")
	u, installed := s.Units[name], service.IsServiceInstalled(name)
	switch args[0] {
	case "is-active":
		if u.Running {
			return "active\n", 0
		}
		return "inactive\n", 3
	case "is-enabled":
		if u.Enabled {
			return "enabled\n", 0
		}
		return "disabled\n", 1
	}
	if !installed && !u.Running {
		return "Unit " + name + ".service not found.\n", 5
	}
	switch args[0] {
	case "start", "restart":
		u.Running = true
	case "stop":
		u.Running = false
	case "enable":
		u.Enabled = true
	case "disable":
		u.Enabled = false
	case "reset-failed":
	default:
		s.t.Errorf("the test server's systemctl has no %q", args[0])
		return "", 1
	}
	s.Units[name] = u
	return "", 0
}

func (s *Server) own(path string, uid, gid int) { s.Owners[s.strip(path)] = Owner{uid, gid} }

// chown knows "-R user:group path", with names or numbers.
func (s *Server) chown(args ...string) (string, int) {
	if len(args) != 3 || args[0] != "-R" {
		s.t.Errorf("the test server's chown does not know %q", args)
		return "", 1
	}
	u, g, _ := strings.Cut(args[1], ":")
	s.own(args[2], s.id(u), s.id(g))
	return "", 0
}

func (s *Server) id(name string) int {
	if n, err := strconv.Atoi(name); err == nil {
		return n
	}
	id, ok := s.Users[name]
	if !ok {
		s.t.Errorf("chown to unknown user or group %q", name)
	}
	return id
}

// chmod knows "mode path", for a path on this server.
func (s *Server) chmod(args ...string) (string, int) {
	mode, err := strconv.ParseUint(args[0], 8, 32)
	if err != nil || len(args) != 2 || !strings.HasPrefix(args[1], s.Root+"/") {
		s.t.Errorf("the test server's chmod does not know %q", args)
		return "", 1
	}
	if err := os.Chmod(args[1], os.FileMode(mode)); err != nil {
		return err.Error(), 1
	}
	return "", 0
}

func (s *Server) getent(args ...string) (string, int) {
	id, ok := s.Users[args[len(args)-1]]
	if !ok {
		return "", 2
	}
	return fmt.Sprintf("%s:x:%d:\n", args[len(args)-1], id), 0
}

func (s *Server) useradd(args ...string) (string, int) {
	s.Users[args[len(args)-1]] = 900 + len(s.Users)
	return "", 0
}

func (s *Server) lookupUser(name string) (*user.User, error) {
	id, ok := s.Users[name]
	if !ok {
		return nil, user.UnknownUserError(name)
	}
	return &user.User{Username: name, Uid: strconv.Itoa(id), Gid: strconv.Itoa(id)}, nil
}

func (s *Server) lookupGroup(name string) (*user.Group, error) {
	id, ok := s.Users[name]
	if !ok {
		return nil, user.UnknownGroupError(name)
	}
	return &user.Group{Name: name, Gid: strconv.Itoa(id)}, nil
}
