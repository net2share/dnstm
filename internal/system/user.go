package system

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/net2share/dnstm/internal/syscmd"
)

const (
	// DnstmUser is the shared system user for all dnstm services.
	DnstmUser = "dnstm"
)

// CreateSystemUser creates a system user with no home directory and nologin shell.
func CreateSystemUser(username string) error {
	if _, err := user.Lookup(username); err == nil {
		return nil
	}

	cmd := syscmd.Command("useradd",
		"--system",
		"--no-create-home",
		"--shell", "/usr/sbin/nologin",
		username,
	)

	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("failed to create user: %s: %w", string(output), err)
	}

	return nil
}

// UserExists checks if a system user exists.
func UserExists(username string) bool {
	_, err := user.Lookup(username)
	return err == nil
}

// RemoveSystemUser removes a system user.
func RemoveSystemUser(username string) {
	if _, err := user.Lookup(username); err != nil {
		return
	}

	syscmd.Command("userdel", username).Run()
}

// CreateDnstmUser creates the shared dnstm system user.
func CreateDnstmUser() error {
	return CreateSystemUser(DnstmUser)
}

// RemoveDnstmUser removes the dnstm user unconditionally.
func RemoveDnstmUser() {
	RemoveSystemUser(DnstmUser)
}

// ChownToDnstm changes ownership of a file or directory to the dnstm user.
func ChownToDnstm(path string) error {
	u, err := user.Lookup(DnstmUser)
	if err != nil {
		return fmt.Errorf("user %s not found: %w", DnstmUser, err)
	}

	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return fmt.Errorf("invalid uid: %w", err)
	}

	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return fmt.Errorf("invalid gid: %w", err)
	}

	return os.Chown(path, uid, gid)
}

// ChownDirToDnstm recursively changes ownership of a directory to the dnstm user.
func ChownDirToDnstm(path string) error {
	u, err := user.Lookup(DnstmUser)
	if err != nil {
		return fmt.Errorf("user %s not found: %w", DnstmUser, err)
	}

	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return fmt.Errorf("invalid uid: %w", err)
	}

	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return fmt.Errorf("invalid gid: %w", err)
	}

	// Use chown -R for recursive ownership change
	cmd := syscmd.Command("chown", "-R", fmt.Sprintf("%d:%d", uid, gid), path)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("chown failed: %s: %w", string(output), err)
	}

	return nil
}

// serviceHiddenDirs are directories dnstm's services cannot see: the units set
// ProtectHome=yes (/home, /root, /run/user) and PrivateTmp=yes (their own /tmp
// and /var/tmp).
var serviceHiddenDirs = []string{"/home", "/root", "/run/user", "/tmp", "/var/tmp"}

// CheckDnstmUserCanRead returns why a dnstm service could not read path, or
// nil if it can: the file must be readable by the dnstm user, every directory
// above it searchable, and none of them hidden from the services.
func CheckDnstmUserCanRead(path string) error {
	u, err := user.Lookup(DnstmUser)
	if err != nil {
		return fmt.Errorf("user %s not found: %w", DnstmUser, err)
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return fmt.Errorf("invalid uid: %w", err)
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return fmt.Errorf("invalid gid: %w", err)
	}
	return checkReadableBy(path, uid, gid, serviceHiddenDirs)
}

func checkReadableBy(path string, uid, gid int, hidden []string) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if real, err = filepath.Abs(real); err != nil {
		return err
	}
	for _, d := range hidden {
		if real == d || strings.HasPrefix(real, d+"/") {
			return fmt.Errorf("%s is under %s, which dnstm's services cannot see", path, d)
		}
	}
	info, err := os.Stat(real)
	if err != nil {
		return err
	}
	if !permits(info, uid, gid, 04) {
		return fmt.Errorf("the %s user cannot read %s", DnstmUser, real)
	}
	for dir := filepath.Dir(real); ; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if !permits(info, uid, gid, 01) {
			return fmt.Errorf("the %s user cannot enter %s", DnstmUser, dir)
		}
		if dir == "/" {
			return nil
		}
	}
}

// permits reports whether uid/gid has the permission bit (04 read, 01
// execute) on a file, by its owner, group and other bits.
func permits(info os.FileInfo, uid, gid int, bit os.FileMode) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	mode := info.Mode().Perm()
	switch {
	case int(st.Uid) == uid:
		return mode&(bit<<6) != 0
	case int(st.Gid) == gid:
		return mode&(bit<<3) != 0
	}
	return mode&bit != 0
}
