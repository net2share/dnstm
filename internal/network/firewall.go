package network

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/net2share/dnstm/internal/syscmd"
)

type FirewallType int

const (
	FirewallNone FirewallType = iota
	FirewallFirewalld
	FirewallUFW
	FirewallIptables
)

func DetectFirewall() FirewallType {
	if firewalldActive() {
		return FirewallFirewalld
	}
	if ufwActive() {
		return FirewallUFW
	}
	if _, err := exec.LookPath("iptables"); err == nil {
		return FirewallIptables
	}
	return FirewallNone
}

func firewalldActive() bool {
	if _, err := exec.LookPath("firewall-cmd"); err != nil {
		return false
	}
	return syscmd.Command("systemctl", "is-active", "--quiet", "firewalld").Run() == nil
}

func ufwInstalled() bool {
	_, err := exec.LookPath("ufw")
	return err == nil
}

func ufwActive() bool {
	if !ufwInstalled() {
		return false
	}
	cmd := syscmd.Command("ufw", "status")
	// ufw is Python: gettext reads LANGUAGE before LC_ALL, so clear it too to
	// get the English status line.
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANGUAGE=")
	out, err := cmd.Output()
	return err == nil && strings.Contains(string(out), "Status: active")
}

// ruleComment marks the iptables rules dnstm adds, so they can be found again.
const ruleComment = "dnstm"

// port53Rules are the INPUT rules that accept DNS traffic.
var port53Rules = [][]string{
	{"INPUT", "-p", "udp", "--dport", "53", "-m", "comment", "--comment", ruleComment, "-j", "ACCEPT"},
	{"INPUT", "-p", "tcp", "--dport", "53", "-m", "comment", "--comment", ruleComment, "-j", "ACCEPT"},
}

// AllowPort53 opens port 53 (UDP and TCP) in the active firewall. It is
// idempotent and touches nothing else: no NAT, no reloads.
func AllowPort53() error {
	switch DetectFirewall() {
	case FirewallFirewalld:
		ports := []string{"--add-port=53/udp", "--add-port=53/tcp"}
		// Runtime and permanent, so no reload (which would drop other
		// runtime rules) is needed.
		if err := run("firewall-cmd", ports...); err != nil {
			return err
		}
		return run("firewall-cmd", append([]string{"--permanent"}, ports...)...)
	case FirewallUFW:
		return ufwPort53("allow")
	case FirewallIptables:
		// An installed but inactive ufw gets the rules too, so enabling it
		// later does not close port 53.
		if ufwInstalled() {
			_ = ufwPort53("allow")
		}
		return iptablesPort53(true)
	}
	return nil
}

// RemovePort53Rules removes what AllowPort53 added, from every firewall
// that may hold it. Only iptables failures are returned: firewalld and ufw
// also fail when the rule is not there, which is the usual case for all but
// one of them.
func RemovePort53Rules() error {
	if firewalldActive() {
		ports := []string{"--remove-port=53/udp", "--remove-port=53/tcp"}
		_ = run("firewall-cmd", ports...)
		_ = run("firewall-cmd", append([]string{"--permanent"}, ports...)...)
	}
	if ufwInstalled() {
		_ = ufwPort53("delete")
	}
	return iptablesPort53(false)
}

// ufwPort53 runs "ufw allow" or "ufw delete allow" for port 53, for both
// protocols even if one fails.
func ufwPort53(verb string) error {
	args := []string{"allow"}
	if verb == "delete" {
		args = []string{"delete", "allow"}
	}
	var errs []error
	for _, rule := range []string{"53/udp", "53/tcp"} {
		errs = append(errs, run("ufw", append(args, rule)...))
	}
	return errors.Join(errs...)
}

// lockWait is how long iptables waits for the xtables lock ("-w 5").
// Without a timeout, -w waits forever behind a stuck holder.
var lockWait = []string{"-w", "5"}

// maxCopies bounds how many copies of a rule removal deletes, so a broken
// iptables cannot loop forever.
const maxCopies = 100

// chainReadable reports whether bin can list the INPUT chain. A held xtables
// lock is an error: the chain is there, but busy.
func chainReadable(bin string) (bool, error) {
	out, err := syscmd.Command(bin, append(lockWait, "-S", "INPUT")...).CombinedOutput()
	if err == nil {
		return true, nil
	}
	if msg := strings.TrimSpace(string(out)); strings.Contains(msg, "xtables lock") {
		return false, fmt.Errorf("%s: %s", bin, msg)
	}
	return false, nil
}

// iptablesPort53 adds the port-53 rules once, or removes every copy, for
// IPv4 and (when the host has it) IPv6. It carries on past a failure so one
// family cannot block the other, and saves only if something changed.
func iptablesPort53(add bool) error {
	var errs []error
	changed := false
	for _, bin := range []string{"iptables", "ip6tables"} {
		if _, err := exec.LookPath(bin); err != nil {
			continue
		}
		// IPv6 may be disabled (ipv6.disable=1) or unsupported in a
		// container; then there is nothing to open. Likewise nothing can
		// have been added where the chain cannot be read (an unprivileged
		// container), so there is nothing to remove.
		if bin == "ip6tables" || !add {
			usable, err := chainReadable(bin)
			if err != nil {
				errs = append(errs, err)
			}
			if !usable {
				continue
			}
		}
		for _, rule := range port53Rules {
			if add {
				present, err := hasRule(bin, rule)
				if err == nil && !present {
					err = run(bin, append(append(lockWait, "-I"), rule...)...)
					changed = changed || err == nil
				}
				if err != nil {
					errs = append(errs, err)
				}
				continue
			}
			// Remove every copy: delete until iptables finds none.
			for i := 0; ; i++ {
				present, err := hasRule(bin, rule)
				if err != nil {
					errs = append(errs, err)
					break
				}
				if !present {
					break
				}
				if i == maxCopies {
					errs = append(errs, fmt.Errorf("%s: %q is still there after %d deletions", bin, strings.Join(rule, " "), maxCopies))
					break
				}
				if err := run(bin, append(append(lockWait, "-D"), rule...)...); err != nil {
					errs = append(errs, err)
					break
				}
				changed = true
			}
		}
	}
	if changed {
		if err := saveIptablesRules(); err != nil {
			errs = append(errs, fmt.Errorf("rules are active but were not saved: %w", err))
		}
	}
	return errors.Join(errs...)
}

// hasRule reports whether rule is in the chain. iptables -C exits 1 when
// the rule is missing; anything else (the xtables lock still held after
// lockWait, a missing match module) is an error, not "missing".
func hasRule(bin string, rule []string) (bool, error) {
	out, err := syscmd.Command(bin, append(append(lockWait, "-C"), rule...)...).CombinedOutput()
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return false, fmt.Errorf("%s -C %s: %w: %s", bin, strings.Join(rule, " "), err, strings.TrimSpace(string(out)))
}

// sysconfigDir is where iptables-services keeps its saved rules.
var sysconfigDir = "/etc/sysconfig"

// saveIptablesRules persists the current rules where the host already
// persists them (netfilter-persistent or iptables-services); otherwise it
// does nothing.
func saveIptablesRules() error {
	if _, err := exec.LookPath("netfilter-persistent"); err == nil {
		return run("netfilter-persistent", "save")
	}
	var errs []error
	for bin, name := range map[string]string{"iptables-save": "iptables", "ip6tables-save": "ip6tables"} {
		path := filepath.Join(sysconfigDir, name)
		if _, err := os.Stat(path); err != nil {
			continue
		}
		out, err := syscmd.Command(bin).Output()
		if err == nil {
			err = writeAtomic(path, out)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
		}
	}
	return errors.Join(errs...)
}

// writeAtomic replaces path with data through a temp file and a rename, so
// a crash cannot leave a truncated rules file for the boot to load.
func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Chmod(0600)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// run runs a command and includes its output in the error.
func run(name string, args ...string) error {
	if out, err := syscmd.Command(name, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// ResolveListenAddress resolves a listen address, replacing 0.0.0.0 with external IP.
func ResolveListenAddress(addr string) string {
	if len(addr) < 8 || addr[:8] != "0.0.0.0:" {
		return addr
	}
	port := addr[8:]
	externalIP, err := GetExternalIP()
	if err != nil {
		return addr
	}
	return fmt.Sprintf("%s:%s", externalIP, port)
}

// GetExternalIP returns the server's external IPv4 address, chosen by
// pickExternalIP from the addresses of the interfaces that are up. A cloud
// server behind 1:1 NAT has only private ones.
func GetExternalIP() (string, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "", fmt.Errorf("failed to get interfaces: %w", err)
	}
	var addrs []ifaceAddr
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagUp == 0 {
			continue
		}
		list, err := iface.Addrs()
		if err != nil {
			continue
		}
		public := false
		for _, addr := range list {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			addrs = append(addrs, ifaceAddr{iface.Name, ip})
			public = public || isPublicIPv4(ip)
		}
		if public {
			break // the rest cannot change the choice
		}
	}
	if ip := pickExternalIP(addrs, defaultRouteIface()); ip != nil {
		return ip.String(), nil
	}
	return "", fmt.Errorf("no suitable IP address found")
}

// ifaceAddr is an address and the interface that has it.
type ifaceAddr struct {
	iface string
	ip    net.IP
}

// cgnat is the shared address space of RFC 6598.
var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0).To4(), Mask: net.CIDRMask(10, 32)}

// isPublicIPv4 reports whether ip is an IPv4 address that is not loopback,
// private (RFC 1918), link-local or CGNAT (RFC 6598, which Tailscale also
// uses).
func isPublicIPv4(ip net.IP) bool {
	ip4 := ip.To4()
	return ip4 != nil && !ip4.IsLoopback() && !ip4.IsPrivate() && !ip4.IsLinkLocalUnicast() && !cgnat.Contains(ip4)
}

// pickExternalIP returns the first public IPv4 address, or else the first
// private one. When a CGNAT address is among them (a Tailscale interface
// next to a cloud server's private uplink, or a CGNAT uplink next to a
// bridge), the first on the default route's interface wins, as listing
// order is not creation order; without one, the first CGNAT address does.
// IPv6 and loopback addresses are skipped.
func pickExternalIP(addrs []ifaceAddr, defaultIface string) net.IP {
	var first, shared, onDefault net.IP
	for _, a := range addrs {
		ip4 := a.ip.To4()
		switch {
		case ip4 == nil || ip4.IsLoopback():
		case isPublicIPv4(ip4):
			return ip4
		default:
			if first == nil {
				first = ip4
			}
			if shared == nil && cgnat.Contains(ip4) {
				shared = ip4
			}
			if onDefault == nil && a.iface == defaultIface && defaultIface != "" {
				onDefault = ip4
			}
		}
	}
	switch {
	case shared == nil:
		return first
	case onDefault != nil:
		return onDefault
	default:
		return shared
	}
}

// ExternalIPIsUplink reports whether the address GetExternalIP returns is
// public or belongs to the default route's interface, unless that is a tunnel,
// which has no hardware address. Otherwise it may be a VPN's, or a bridge's
// such as Docker's, while the server waits for its own address.
func ExternalIPIsUplink() bool {
	s, err := GetExternalIP()
	if err != nil {
		return false
	}
	ip := net.ParseIP(s)
	if isPublicIPv4(ip) {
		return true
	}
	iface, err := net.InterfaceByName(defaultRouteIface())
	if err != nil || len(iface.HardwareAddr) == 0 {
		return false
	}
	addrs, _ := iface.Addrs()
	return slices.ContainsFunc(addrs, func(a net.Addr) bool {
		n, ok := a.(*net.IPNet)
		return ok && n.IP.Equal(ip)
	})
}

// defaultRouteIface returns the interface of the main routing table's IPv4
// default route with the lowest metric, or "" if there is none (or it is a
// reject or blackhole route).
func defaultRouteIface() string {
	data, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return ""
	}
	return parseDefaultRoute(string(data))
}

// parseDefaultRoute reads /proc/net/route: Iface, Destination, Gateway,
// Flags, RefCnt, Use, Metric, Mask, ... with addresses in hex. A reject or
// blackhole route has the interface "*".
func parseDefaultRoute(table string) string {
	best, bestMetric := "", uint64(0)
	for _, line := range strings.Split(table, "\n")[1:] {
		f := strings.Fields(line)
		if len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		metric, err := strconv.ParseUint(f[6], 10, 32)
		if err != nil {
			continue
		}
		if best == "" || metric < bestMetric {
			best, bestMetric = f[0], metric
		}
	}
	if best == "*" {
		return ""
	}
	return best
}

// IsUDPPortAvailable checks if a UDP port is available for binding on the external IP.
func IsUDPPortAvailable(port int) bool {
	return CheckUDPPort(port) == nil
}

// CheckUDPPort binds the UDP port on the external IP (on all addresses if
// there is none) and returns the bind error, if any.
func CheckUDPPort(port int) error {
	addr := fmt.Sprintf(":%d", port)
	if externalIP, err := GetExternalIP(); err == nil {
		addr = net.JoinHostPort(externalIP, fmt.Sprint(port))
	}
	conn, err := net.ListenPacket("udp", addr)
	if err != nil {
		return err
	}
	return conn.Close()
}

// WaitForPortAvailable waits for a UDP port to become available.
// Returns true if port becomes available within timeout, false otherwise.
func WaitForPortAvailable(port int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if IsUDPPortAvailable(port) {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

// PortHolders describes the sockets listening on UDP port that conflict with
// binding ip (sockets on ip itself or on a wildcard address) and their
// processes, for error messages. dnstm never kills them: whatever holds the
// port may be unrelated to dnstm.
func PortHolders(port int, ip string) string {
	out, err := syscmd.Command("ss", "-Hlunp", fmt.Sprintf("sport = :%d", port)).Output()
	if err != nil {
		return ""
	}
	return parseHolders(string(out), ip)
}

// parseHolders picks the sockets in ss -Hlunp output that block binding ip,
// as "address (process names)".
func parseHolders(out, ip string) string {
	var holders []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		if !conflicts(f[3], ip) {
			continue
		}
		holder := f[3]
		if len(f) > 5 {
			holder += " " + processNames(strings.Join(f[5:], " "))
		}
		holders = append(holders, holder)
	}
	return strings.Join(holders, ", ")
}

// conflicts reports whether a listening address from ss (such as
// 0.0.0.0:53, *:53, [::]:53 or 127.0.0.53%lo:53) blocks binding ip. ss
// prints a dual-stack wildcard as "*" and an IPv6-only one as "[::]", which
// does not block an IPv4 address; a v4-mapped address blocks its IPv4 one.
func conflicts(local, ip string) bool {
	host := local
	if i := strings.LastIndex(local, ":"); i >= 0 {
		host = local[:i]
	}
	host, _, _ = strings.Cut(strings.Trim(host, "[]"), "%")
	host = strings.TrimPrefix(host, "::ffff:")
	target := net.ParseIP(ip)
	v4 := target != nil && target.To4() != nil
	switch host {
	case "*":
		return true
	case "0.0.0.0":
		return ip == "" || v4
	case "::":
		return ip == "" || !v4
	}
	return ip == "" || host == ip
}

// processNames extracts the program names from an ss "users:" column, such
// as users:(("systemd-resolve",pid=581,fd=14)).
func processNames(users string) string {
	var names []string
	seen := make(map[string]bool)
	for _, part := range strings.Split(users, "((")[1:] {
		for _, p := range strings.Split(part, "),(") {
			if name, _, ok := strings.Cut(strings.TrimPrefix(p, "\""), "\""); ok && name != "" && !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
	}
	if len(names) == 0 {
		return ""
	}
	return "(" + strings.Join(names, ", ") + ")"
}
