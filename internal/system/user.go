package system

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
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

	_, err := user.LookupGroup(username)
	cmd := syscmd.Command("useradd", useraddArgs(username, err == nil)...)

	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("failed to create user: %s: %w", string(output), err)
	}

	return nil
}

// useraddArgs returns the useradd arguments for a system user with no home
// and no login shell. The units run with Group=<username>, so the user's
// primary group must be that group, whatever USERGROUPS_ENAB says. A group
// that already exists (left by a userdel that keeps it) is reused, since
// --user-group refuses one.
func useraddArgs(username string, groupExists bool) []string {
	group := "--user-group"
	if groupExists {
		group = "--gid=" + username
	}
	return []string{"--system", "--no-create-home", "--shell", "/usr/sbin/nologin", group, username}
}

// RepairDnstmGroup makes the dnstm group the dnstm user's primary group,
// creating the group if it is missing. Older versions created the user
// without it where USERGROUPS_ENAB is no, so its services, which run with
// Group=dnstm, never started. First the files under root that the user owns
// with its old primary group move to the dnstm group, so a retry after a
// failure walks them again. It reports whether the group had to be created,
// and false, false if there was nothing to do: no dnstm user, or the group
// is its primary group already.
func RepairDnstmGroup(root string) (repaired, created bool, err error) {
	u, err := user.Lookup(DnstmUser)
	if err != nil {
		return false, false, nil
	}
	gid, err := groupID(DnstmUser)
	if err != nil {
		return false, false, err
	}
	if gid == u.Gid {
		return false, false, nil
	}
	if gid == "" {
		// -f: it may have been created since getent looked.
		if err := run("groupadd", "-f", "--system", DnstmUser); err != nil {
			return false, false, err
		}
		if gid, err = groupID(DnstmUser); err != nil {
			return false, false, err
		}
		if gid == "" {
			return false, false, fmt.Errorf("group %s not found after groupadd", DnstmUser)
		}
		created = true
	}
	uid, _ := strconv.Atoi(u.Uid)
	oldGid, _ := strconv.Atoi(u.Gid)
	newGid, _ := strconv.Atoi(gid)
	if err := regroup(root, uid, oldGid, newGid, os.Lchown); err != nil {
		return false, false, err
	}
	if err := run("usermod", "-g", DnstmUser, DnstmUser); err != nil {
		return false, false, err
	}
	return true, created, nil
}

// groupID returns the id of group name through NSS (getent), or "" if there
// is no such group.
func groupID(name string) (string, error) {
	out, err := syscmd.Command("getent", "group", name).Output()
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok && exitErr.ExitCode() == 2 {
		return "", nil // not found
	}
	if err != nil {
		return "", fmt.Errorf("getent group %s: %w", name, err)
	}
	fields := strings.Split(strings.TrimSpace(string(out)), ":")
	if len(fields) < 3 {
		return "", fmt.Errorf("getent group %s: unexpected output %q", name, out)
	}
	return fields[2], nil
}

// regroup gives newGid to the files under root owned by uid and oldGid,
// without following symlinks below root. Files removed meanwhile are skipped.
func regroup(root string, uid, oldGid, newGid int, chown func(string, int, int) error) error {
	root, err := filepath.EvalSymlinks(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // nothing there yet, as on a new install
	}
	if err != nil {
		return err
	}
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		info, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || int(st.Uid) != uid || int(st.Gid) != oldGid {
			return nil
		}
		if err := chown(path, -1, newGid); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	})
}

// UserExists checks if a system user exists.
func UserExists(username string) bool {
	_, err := user.Lookup(username)
	return err == nil
}

// RemoveSystemUser removes a system user, if it exists, and then its own
// group: the group of the same name that was its primary group, unless that
// group has other members or is another user's primary group. userdel does
// the same only when USERGROUPS_ENAB is yes.
func RemoveSystemUser(username string) error {
	u, err := user.Lookup(username)
	if err != nil {
		return nil
	}
	g, err := user.LookupGroup(username)
	ownGroup := err == nil && g.Gid == u.Gid
	if err := run("userdel", username); err != nil {
		return err
	}
	if !ownGroup {
		return nil
	}
	// The user is gone now, so a rerun would not retry the group.
	if err := removeOwnGroup(username); err != nil {
		return fmt.Errorf("user removed, but not its group (remove it with 'groupdel %s'): %w", username, err)
	}
	return nil
}

// removeOwnGroup removes the group name if it is still there and has no
// members.
func removeOwnGroup(name string) error {
	out, err := syscmd.Command("getent", "group", name).Output()
	if err != nil {
		return nil // gone (userdel removed it), or it cannot be read
	}
	if fields := strings.Split(strings.TrimSpace(string(out)), ":"); len(fields) == 4 && fields[3] != "" {
		return nil
	}
	err = run("groupdel", name)
	// Exit 8: another user's primary group.
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok && exitErr.ExitCode() == 8 {
		return nil
	}
	return err
}

// run runs a command, returning its output as the error if it fails.
func run(name string, args ...string) error {
	out, err := syscmd.Command(name, args...).CombinedOutput()
	switch msg := strings.TrimSpace(string(out)); {
	case err == nil:
		return nil
	case msg != "":
		return fmt.Errorf("%s (%w)", msg, err)
	case errors.Is(err, exec.ErrNotFound):
		return err // it names the command
	}
	return fmt.Errorf("%s: %w", name, err)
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
