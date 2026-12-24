//go:build linux

// Package testserver simulates a server for tests: dnstm's handlers run
// against a temporary directory and a pretend systemd, as a normal user,
// without network, and touch nothing else on the machine.
package testserver

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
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
	"github.com/net2share/dnstm/internal/updater"
	"github.com/net2share/go-corelib/binman"
)

// IP is the server's address.
const IP = "203.0.113.10"

// User is a system user.
type User struct{ UID, GID int }

// Command pretends to run a program: it returns what the program prints and
// its exit code.
type Command func(args ...string) (out string, code int)

// Server is the simulated server. A test may change its fields at any time.
type Server struct {
	Root string
	// Units holds the state of the units that were ever started or enabled,
	// by name without ".service".
	Units map[string]Unit
	// Users and Groups hold the system's users and the ids of its groups.
	Users  map[string]User
	Groups map[string]int
	// Commands holds the programs there are, by name. Running another one
	// fails the test.
	Commands map[string]Command
	// Calls lists the commands run, and the starts and stops systemd adds
	// by itself, with Root removed.
	Calls []string
	// UsedPorts holds the UDP ports that programs other than dnstm's have,
	// on every address.
	UsedPorts map[int]bool

	loaded    map[string]string // unit texts as of the last daemon-reload
	processes map[string]process
	t         testing.TB
}

// New starts a server with the dnstm user and every binary, but no config.
// The test itself counts as its installed dnstm. Only one server can exist at
// a time, so its test must not be parallel.
//
// The handler of 'dnstm ssh-users' does not work here: it runs sshtun-user
// directly.
func New(t testing.TB) *Server {
	s := &Server{
		Root: t.TempDir(), Units: map[string]Unit{}, UsedPorts: map[int]bool{},
		Users: map[string]User{"dnstm": {990, 990}}, Groups: map[string]int{"dnstm": 990},
		loaded: map[string]string{}, processes: map[string]process{}, t: t,
	}
	s.Commands = map[string]Command{
		"systemctl": s.systemctl, "ss": s.ss, "chown": s.chown, "chmod": s.chmod,
		"getent": s.getent, "useradd": s.useradd, "userdel": s.userdel, "usermod": s.usermod,
		"groupadd": s.groupadd, "groupdel": s.groupdel,
		"journalctl":  func(...string) (string, int) { return "", 0 },
		"sshtun-user": func(...string) (string, int) { return "", 0 },
		"ssserver": func(...string) (string, int) {
			return "shadowsocks " + strings.TrimPrefix(binary.DefaultBinaries[binary.BinarySSServer].PinnedVersion, "v") + "\n", 0
		},
	}

	seams.SetRoot(s.Root)
	syscmd.CommandHook = s.command
	syscmd.LookPathHook = s.lookPath
	syscmd.LookupUserHook = s.lookupUser
	syscmd.LookupGroupHook = s.lookupGroup
	syscmd.GeteuidHook = func() int { return 0 }
	fsutil.ChownHook = s.own
	fsutil.OwnerHook = func(path string) (uid, gid int) { o := s.owner(path); return o.UID, o.GID }
	network.ExternalIPHook = func() (string, error) { return IP, nil }
	network.IsUplinkHook = func() bool { return true }
	network.CheckUDPPortHook = func(port int) error {
		if s.listening(fmt.Sprintf("%s:%d", IP, port)) {
			return fmt.Errorf("UDP port %d is in use", port)
		}
		return nil
	}
	config.PortFreeHook = func(port int) bool { return !s.listening(fmt.Sprintf("127.0.0.1:%d", port)) }
	proxy.FindPortHook = func() (int, error) { return 10800, nil }
	router.AddressGoneHook = func(addr netip.Addr) bool { return addr.String() != IP && !addr.IsLoopback() }
	handlers.SSHPortHook = func() string { return "22" }
	handlers.DialSSHHook = func(string) (net.Conn, error) { return nil, errOffline }
	updater.ReleasesHook = func(string, int) (_, _ *binman.GitHubRelease, err error) { return nil, nil, errOffline }
	updater.SelfUpdateHook = func(string) error { return errOffline }
	binary.DownloadHook = func(binary.BinaryType, string) error { return errOffline }
	restoreDelay := handlers.SetHealthCheckDelay(0)
	t.Cleanup(func() {
		restoreDelay()
		binary.DownloadHook = nil
		updater.SelfUpdateHook, updater.ReleasesHook = nil, nil
		handlers.DialSSHHook, handlers.SSHPortHook = nil, nil
		router.AddressGoneHook = nil
		proxy.FindPortHook = nil
		config.PortFreeHook = nil
		network.CheckUDPPortHook, network.IsUplinkHook, network.ExternalIPHook = nil, nil, nil
		fsutil.OwnerHook, fsutil.ChownHook = nil, nil
		syscmd.GeteuidHook, syscmd.LookupGroupHook, syscmd.LookupUserHook = nil, nil, nil
		syscmd.LookPathHook, syscmd.CommandHook = nil, nil
		seams.SetRoot("/")
	})

	for _, dir := range []string{service.UnitDir, filepath.Dir(config.LockPath), binary.DefaultInstallDir} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	s.LinkDnstm()
	for _, def := range binary.ServerBinaries() {
		t.Setenv(def.EnvVar, "") // would replace the server's own
		s.AddBinary(string(def.Type))
	}
	return s
}

// errOffline is the answer to everything that needs a network, unless the
// test sets that hook.
var errOffline = errors.New("the test server has no network")

// LinkDnstm makes the running test the installed dnstm, as handlers that run
// upgrade steps check. A test of a fresh install removes binary.DnstmPath
// first, and calls this before the commands that follow.
func (s *Server) LinkDnstm() {
	s.t.Helper()
	exe, err := os.Executable()
	if err != nil {
		s.t.Fatal(err)
	}
	_ = os.Remove(binary.DnstmPath)
	if err := os.Symlink(exe, binary.DnstmPath); err != nil {
		s.t.Fatal(err)
	}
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

// ownerAttr holds a file's pretended owner. Being on the file, it follows a
// rename and ends with the file.
const ownerAttr = "user.dnstm-test-owner"

// own is chown for one file; -1 keeps the owner or group.
func (s *Server) own(path string, uid, gid int) error {
	if fi, err := os.Lstat(path); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		return err // links cannot have the attribute
	}
	o := s.owner(path)
	if uid != -1 {
		o.UID = uid
	}
	if gid != -1 {
		o.GID = gid
	}
	if err := syscall.Setxattr(path, ownerAttr, fmt.Appendf(nil, "%d:%d", o.UID, o.GID), 0); err != nil {
		return fmt.Errorf("the test server cannot record who owns %s: %w", path, err)
	}
	return nil
}

func (s *Server) owner(path string) (o User) {
	buf := make([]byte, 64)
	if fi, err := os.Lstat(path); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		return o
	}
	if n, err := syscall.Getxattr(path, ownerAttr, buf); err == nil {
		_, _ = fmt.Sscanf(string(buf[:n]), "%d:%d", &o.UID, &o.GID)
	}
	return o
}

// Owner returns who owns the server's file path: root, unless it was given to
// someone else.
func (s *Server) Owner(path string) User {
	s.t.Helper()
	if _, err := os.Lstat(s.Path(path)); err != nil {
		s.t.Fatal(err)
	}
	return s.owner(s.Path(path))
}

// chown knows "-R user:group path", with names or numbers.
func (s *Server) chown(args ...string) (string, int) {
	if len(args) != 3 || args[0] != "-R" {
		return s.unknown("chown", args)
	}
	name, group, _ := strings.Cut(args[1], ":")
	uid, err1 := strconv.Atoi(name)
	if u, ok := s.Users[name]; ok {
		uid, err1 = u.UID, nil
	}
	gid, err2 := strconv.Atoi(group)
	if g, ok := s.Groups[group]; ok {
		gid, err2 = g, nil
	}
	if err1 != nil || err2 != nil {
		return "chown: invalid user: " + args[1], 1
	}
	err := filepath.WalkDir(args[2], func(path string, _ fs.DirEntry, err error) error {
		return errors.Join(err, s.own(path, uid, gid))
	})
	if err != nil {
		return err.Error(), 1
	}
	return "", 0
}

// unknown fails the test for arguments a command does not know.
func (s *Server) unknown(name string, args []string) (string, int) {
	s.t.Errorf("the test server's %s does not know %q", name, args)
	return "", 1
}

// chmod knows "mode path", for a path on this server.
func (s *Server) chmod(args ...string) (string, int) {
	if len(args) != 2 || !strings.HasPrefix(args[1], s.Root+"/") {
		return s.unknown("chmod", args)
	}
	mode, err := strconv.ParseUint(args[0], 8, 32)
	if err != nil {
		return s.unknown("chmod", args)
	}
	if err := os.Chmod(args[1], os.FileMode(mode)); err != nil {
		return err.Error(), 1
	}
	return "", 0
}

// getent knows "group NAME".
func (s *Server) getent(args ...string) (string, int) {
	if len(args) != 2 || args[0] != "group" {
		return s.unknown("getent", args)
	}
	gid, ok := s.Groups[args[1]]
	if !ok {
		return "", 2
	}
	return fmt.Sprintf("%s:x:%d:\n", args[1], gid), 0
}

// useradd knows --user-group and --gid=GROUP.
func (s *Server) useradd(args ...string) (string, int) {
	name, group := args[len(args)-1], ""
	for _, a := range args {
		if a == "--user-group" {
			s.groupadd(name)
			group = name
		} else if g, ok := strings.CutPrefix(a, "--gid="); ok {
			group = g
		}
	}
	gid, ok := s.Groups[group]
	if !ok {
		return s.unknown("useradd", args)
	}
	s.Users[name] = User{UID: 900 + len(s.Users), GID: gid}
	return "", 0
}

// userdel also removes the user's own group, as it does by default.
func (s *Server) userdel(args ...string) (string, int) {
	name := args[len(args)-1]
	if u, ok := s.Users[name]; ok && s.Groups[name] == u.GID {
		delete(s.Groups, name)
	}
	delete(s.Users, name)
	return "", 0
}

// usermod knows "-g GROUP USER".
func (s *Server) usermod(args ...string) (string, int) {
	if len(args) != 3 || args[0] != "-g" {
		return s.unknown("usermod", args)
	}
	u, ok1 := s.Users[args[2]]
	gid, ok2 := s.Groups[args[1]]
	if !ok1 || !ok2 {
		return "usermod: no such user or group", 6
	}
	u.GID = gid
	s.Users[args[2]] = u
	return "", 0
}

func (s *Server) groupadd(args ...string) (string, int) {
	name := args[len(args)-1]
	if _, ok := s.Groups[name]; !ok {
		s.Groups[name] = 900 + len(s.Groups)
	}
	return "", 0
}

func (s *Server) groupdel(args ...string) (string, int) {
	delete(s.Groups, args[len(args)-1])
	return "", 0
}

func (s *Server) lookupUser(name string) (*user.User, error) {
	u, ok := s.Users[name]
	if !ok {
		return nil, user.UnknownUserError(name)
	}
	return &user.User{Username: name, Uid: strconv.Itoa(u.UID), Gid: strconv.Itoa(u.GID)}, nil
}

func (s *Server) lookupGroup(name string) (*user.Group, error) {
	gid, ok := s.Groups[name]
	if !ok {
		return nil, user.UnknownGroupError(name)
	}
	return &user.Group{Name: name, Gid: strconv.Itoa(gid)}, nil
}
