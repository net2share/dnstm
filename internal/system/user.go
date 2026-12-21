package system

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"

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

// RemoveSystemUser removes a system user, if it exists.
func RemoveSystemUser(username string) error {
	if _, err := user.Lookup(username); err != nil {
		return nil
	}
	if out, err := syscmd.Command("userdel", username).CombinedOutput(); err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return fmt.Errorf("%s (%w)", msg, err)
		}
		return fmt.Errorf("userdel %s: %w", username, err)
	}
	return nil
}

// CreateDnstmUser creates the shared dnstm system user.
func CreateDnstmUser() error {
	return CreateSystemUser(DnstmUser)
}

// RemoveDnstmUser removes the dnstm user.
func RemoveDnstmUser() error {
	return RemoveSystemUser(DnstmUser)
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

// CheckDnstmUserCanRead returns why a dnstm service could not read path, or
// nil if it can. The path must not be under one of hidden, the directories
// the service cannot see, and the dnstm user must be able to open it. The
// kernel decides the latter, so supplementary groups and ACLs count. The
// caller must pass a regular file: opening a FIFO would block. Without
// runuser the second check is skipped: a service that cannot read its key
// still fails the start check.
func CheckDnstmUserCanRead(path string, hidden []string) error {
	if err := checkNotHidden(path, hidden); err != nil {
		return err
	}
	runuser, err := exec.LookPath("runuser")
	if err != nil {
		return nil
	}
	head, err := exec.LookPath("head")
	if err != nil {
		return nil
	}
	out, err := syscmd.Command(runuser, "-u", DnstmUser, "--", head, "-c", "0", "--", path).CombinedOutput()
	if err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		reason := strings.TrimSpace(lines[len(lines)-1])
		// head says "<head>: cannot open '<path>' for reading: <errno>",
		// naming itself as invoked: keep the errno. A runuser or PAM failure
		// is kept whole.
		if strings.HasPrefix(reason, head+":") {
			reason = reason[strings.LastIndex(reason, ": ")+2:]
		}
		if reason == "" {
			reason = err.Error()
		}
		return fmt.Errorf("the %s user cannot read %s: %s", DnstmUser, path, reason)
	}
	return nil
}

// checkNotHidden fails if path, as configured or with symlinks resolved, is
// in one of the hidden directories (each also taken with symlinks resolved).
func checkNotHidden(path string, hidden []string) error {
	paths := []string{filepath.Clean(path)}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		paths = append(paths, real)
	}
	for _, d := range hidden {
		dirs := []string{filepath.Clean(d)}
		if real, err := filepath.EvalSymlinks(d); err == nil {
			dirs = append(dirs, real)
		}
		for _, p := range paths {
			for _, dir := range dirs {
				if p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/") {
					return fmt.Errorf("%s is under %s, which dnstm's services cannot see", path, d)
				}
			}
		}
	}
	return nil
}
