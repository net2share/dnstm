package system

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"runtime"
	"strconv"
	"strings"

	"github.com/net2share/dnstm/internal/syscmd"
	"golang.org/x/sys/unix"
)

// openAs opens path with the rights of u, and closes it. It starts no process
// as u for that: only the services run as this user.
func openAs(u *user.User, path string) error {
	if os.Geteuid() != 0 {
		return nil // only root can try it, and only root changes services
	}
	// u.GroupIds reads only /etc/group, and a group may come from elsewhere.
	out, err := syscmd.Command("id", "-G", u.Username).Output()
	if err != nil {
		return fmt.Errorf("id -G %s: %w", u.Username, err)
	}
	var groups []int
	for _, field := range strings.Fields(string(out)) {
		gid, err := strconv.Atoi(field)
		if err != nil {
			return err
		}
		groups = append(groups, gid)
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err := errors.Join(err1, err2); err != nil {
		return err
	}
	result := make(chan error)
	go func() {
		// These calls change only this thread, which ends with the goroutine, as
		// that never unlocks it.
		runtime.LockOSThread()
		err := errors.Join(unix.Setgroups(groups), unix.Setfsgid(gid), unix.Setfsuid(uid))
		if err == nil {
			var fd int
			if fd, err = unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC, 0); err == nil {
				unix.Close(fd)
			}
		}
		result <- err
	}()
	return <-result
}
