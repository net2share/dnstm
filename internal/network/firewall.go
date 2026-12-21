package network

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"
)

type FirewallType int

const (
	FirewallNone FirewallType = iota
	FirewallFirewalld
	FirewallUFW
	FirewallIptables
)

func DetectFirewall() FirewallType {
	if _, err := exec.LookPath("firewall-cmd"); err == nil {
		cmd := exec.Command("systemctl", "is-active", "firewalld")
		if err := cmd.Run(); err == nil {
			return FirewallFirewalld
		}
	}

	if _, err := exec.LookPath("ufw"); err == nil {
		cmd := exec.Command("ufw", "status")
		cmd.Env = append(os.Environ(), "LC_ALL=C")
		output, err := cmd.Output()
		if err == nil && strings.Contains(string(output), "Status: active") {
			return FirewallUFW
		}
	}

	if _, err := exec.LookPath("iptables"); err == nil {
		return FirewallIptables
	}

	return FirewallNone
}

// ruleComment marks the iptables rules dnstm adds, so they can be found again.
const ruleComment = "dnstm"

// port53Rules are the INPUT rules that accept DNS traffic.
var port53Rules = [][]string{
	{"INPUT", "-p", "udp", "--dport", "53", "-m", "comment", "--comment", ruleComment, "-j", "ACCEPT"},
	{"INPUT", "-p", "tcp", "--dport", "53", "-m", "comment", "--comment", ruleComment, "-j", "ACCEPT"},
}

// AllowPort53 opens port 53 (UDP and TCP, IPv4 and IPv6) in the active
// firewall. It is idempotent and touches nothing else: no NAT, no reloads.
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
		for _, rule := range []string{"53/udp", "53/tcp"} {
			if err := run("ufw", "allow", rule); err != nil {
				return err
			}
		}
	case FirewallIptables:
		for _, bin := range iptablesBinaries() {
			for _, rule := range port53Rules {
				if exec.Command(bin, append([]string{"-C"}, rule...)...).Run() == nil {
					continue
				}
				if err := run(bin, append([]string{"-I"}, rule...)...); err != nil {
					return err
				}
			}
		}
		saveIptablesRules()
	}
	return nil
}

// RemovePort53Rules removes what AllowPort53 added.
func RemovePort53Rules() {
	switch DetectFirewall() {
	case FirewallFirewalld:
		ports := []string{"--remove-port=53/udp", "--remove-port=53/tcp"}
		_ = run("firewall-cmd", ports...)
		_ = run("firewall-cmd", append([]string{"--permanent"}, ports...)...)
	case FirewallUFW:
		for _, rule := range []string{"53/udp", "53/tcp"} {
			_ = run("ufw", "delete", "allow", rule)
		}
	case FirewallIptables:
		for _, bin := range iptablesBinaries() {
			for _, rule := range port53Rules {
				for exec.Command(bin, append([]string{"-C"}, rule...)...).Run() == nil {
					if run(bin, append([]string{"-D"}, rule...)...) != nil {
						break
					}
				}
			}
		}
		saveIptablesRules()
	}
}

// iptablesBinaries returns the iptables commands available (IPv4, IPv6).
func iptablesBinaries() []string {
	var bins []string
	for _, bin := range []string{"iptables", "ip6tables"} {
		if _, err := exec.LookPath(bin); err == nil {
			bins = append(bins, bin)
		}
	}
	return bins
}

// saveIptablesRules persists the current rules where the host already
// persists them (netfilter-persistent or iptables-services); otherwise it
// does nothing.
func saveIptablesRules() {
	if _, err := exec.LookPath("netfilter-persistent"); err == nil {
		_ = exec.Command("netfilter-persistent", "save").Run()
		return
	}
	for bin, path := range map[string]string{
		"iptables-save":  "/etc/sysconfig/iptables",
		"ip6tables-save": "/etc/sysconfig/ip6tables",
	} {
		if _, err := os.Stat(path); err != nil {
			continue
		}
		if out, err := exec.Command(bin).Output(); err == nil {
			_ = os.WriteFile(path, out, 0600)
		}
	}
}

// run runs a command and includes its output in the error.
func run(name string, args ...string) error {
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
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

// GetExternalIP returns the external (non-loopback, non-private) IP address.
// Falls back to the first non-loopback IP if no external IP is found.
func GetExternalIP() (string, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "", fmt.Errorf("failed to get interfaces: %w", err)
	}

	var fallbackIP string

	for _, iface := range ifaces {
		// Skip loopback and down interfaces
		if iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagUp == 0 {
			continue
		}

		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}

		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}

			// Skip loopback and IPv6 for now
			if ip == nil || ip.IsLoopback() || ip.To4() == nil {
				continue
			}

			// Check if it's a private IP
			if isPrivateIP(ip) {
				// Use as fallback if we don't find an external IP
				if fallbackIP == "" {
					fallbackIP = ip.String()
				}
				continue
			}

			// Found an external IP
			return ip.String(), nil
		}
	}

	// If no external IP found, use the fallback (first non-loopback IP)
	if fallbackIP != "" {
		return fallbackIP, nil
	}

	return "", fmt.Errorf("no suitable IP address found")
}

// isPrivateIP checks if an IP is in a private range.
func isPrivateIP(ip net.IP) bool {
	privateRanges := []string{
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"169.254.0.0/16", // Link-local
	}

	for _, cidr := range privateRanges {
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			continue
		}
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

// IsUDPPortAvailable checks if a UDP port is available for binding on the external IP.
func IsUDPPortAvailable(port int) bool {
	// Try to bind on external IP first (for single mode)
	externalIP, err := GetExternalIP()
	if err == nil {
		addr := fmt.Sprintf("%s:%d", externalIP, port)
		conn, err := net.ListenPacket("udp", addr)
		if err != nil {
			return false
		}
		conn.Close()
		return true
	}

	// Fall back to checking 0.0.0.0
	addr := fmt.Sprintf(":%d", port)
	conn, err := net.ListenPacket("udp", addr)
	if err != nil {
		return false
	}
	conn.Close()
	return true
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

// KillProcessOnPort kills any process using the specified port.
// Returns nil if the port becomes available after killing, error otherwise.
func KillProcessOnPort(port int) error {
	// Use fuser to kill processes on the port
	exec.Command("fuser", "-k", fmt.Sprintf("%d/udp", port)).Run()
	exec.Command("fuser", "-k", fmt.Sprintf("%d/tcp", port)).Run()

	// Wait for processes to terminate
	time.Sleep(500 * time.Millisecond)

	// Check if port is now available
	if !IsUDPPortAvailable(port) {
		return fmt.Errorf("port %d still in use after killing processes", port)
	}
	return nil
}
