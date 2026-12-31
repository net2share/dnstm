package handlers

import (
	"fmt"
	"net"
	"os/exec"
	"strings"
	"time"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/syscmd"
)

// Only tests change these.
var (
	// systemOutput runs a system command and returns what it prints, or "" if
	// it fails or takes longer than systemWait: sshd looks up names in its
	// settings.
	systemOutput = func(name string, args ...string) string {
		cmd := syscmd.Command(name, args...)
		var out strings.Builder
		cmd.Stdout = &out
		cmd.WaitDelay = time.Second // for a child that keeps the output open
		if cmd.Start() != nil {
			return ""
		}
		stop := time.AfterFunc(systemWait, func() { cmd.Process.Kill() })
		defer stop.Stop()
		if cmd.Wait() != nil {
			return ""
		}
		return out.String()
	}
	systemWait = 5 * time.Second
)

// rootKeyNote suggests a key for root if a tunnel to backend leads to this
// server's sshd and root can log in there with a password. Otherwise, or if
// that is not certain, it returns "".
func rootKeyNote(backend *config.BackendConfig) string {
	if backend.Type != config.BackendSSH {
		return ""
	}
	host, port, err := net.SplitHostPort(backend.Address)
	if err != nil {
		return ""
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	if !net.ParseIP(host).IsLoopback() {
		return ""
	}
	sshd, err := exec.LookPath("sshd")
	if err != nil {
		sshd = "/usr/sbin/sshd" // not in every PATH
	}
	// Match blocks can depend on where a login comes from.
	login := fmt.Sprintf("user=root,host=%[1]s,addr=%[1]s,laddr=%[1]s,lport=%[2]s", host, port)
	if !rootMayUsePassword(systemOutput(sshd, "-T", "-C", login), port) || !hasPassword(systemOutput("passwd", "-S", "root")) {
		return ""
	}
	return "This server lets root log in with a password, also through this tunnel. An SSH key is safer: once it works for root, set PermitRootLogin to prohibit-password (also in /etc/ssh/sshd_config.d) and reload sshd."
}

// rootMayUsePassword reports whether the sshd with these settings, as 'sshd -T'
// prints them, listens on port and accepts a password alone from root. It says
// no if there are lists of who may log in, or of the methods that are needed:
// whoever set them has thought about it, and only sshd knows what they mean.
func rootMayUsePassword(settings, port string) bool {
	on := map[string]bool{}
	listens := false
	for line := range strings.Lines(settings) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch key {
		case "permitrootlogin", "passwordauthentication", "kbdinteractiveauthentication", "usepam":
			on[key] = value == "yes"
		case "listenaddress":
			listens = listens || strings.HasSuffix(value, ":"+port)
		case "allowusers", "allowgroups", "denyusers", "denygroups":
			return false
		case "authenticationmethods":
			if value != "any" {
				return false
			}
		}
	}
	// PAM asks for the password in keyboard-interactive logins.
	password := on["passwordauthentication"] || on["kbdinteractiveauthentication"] && on["usepam"]
	return listens && on["permitrootlogin"] && password
}

// hasPassword reports whether 'passwd -S' names a usable password: P, or PS on
// older RHEL and its relatives, rather than locked or none.
func hasPassword(status string) bool {
	fields := strings.Fields(status)
	return len(fields) > 1 && strings.HasPrefix(fields[1], "P")
}
