package handlers

import (
	"strings"
	"testing"
	"time"

	"github.com/net2share/dnstm/internal/config"
)

// sshdDefaults is what 'sshd -T' prints about logins where root may use a
// password.
const sshdDefaults = `port 22
listenaddress [::]:22
listenaddress 0.0.0.0:22
usepam yes
permitrootlogin yes
passwordauthentication yes
kbdinteractiveauthentication no
authenticationmethods any
`

func TestRootMayUsePassword(t *testing.T) {
	for name, tt := range map[string]struct {
		change string // "OLD => NEW"; without OLD, NEW is added
		want   bool
	}{
		"defaults of AlmaLinux":     {"", true},
		"defaults of Debian":        {"permitrootlogin yes => permitrootlogin without-password", false},
		"defaults of Ubuntu 26.04":  {"permitrootlogin yes => permitrootlogin prohibit-password", false},
		"root not at all":           {"permitrootlogin yes => permitrootlogin no", false},
		"passwords off":             {"passwordauthentication yes => passwordauthentication no", false},
		"asked by PAM":              {"passwordauthentication yes\nkbdinteractiveauthentication no => passwordauthentication no\nkbdinteractiveauthentication yes", true},
		"asked by PAM, without PAM": {"usepam yes\npermitrootlogin yes\npasswordauthentication yes\nkbdinteractiveauthentication no => usepam no\npermitrootlogin yes\npasswordauthentication no\nkbdinteractiveauthentication yes", false},
		"another port":              {"0.0.0.0:22 => 0.0.0.0:2222", true}, // [::] still has 22
		"only another port":         {"listenaddress [::]:22\nlistenaddress 0.0.0.0:22 => listenaddress 127.0.0.1:2222", false},
		"needs a key too":           {"methods any => methods publickey,password", false},
		"list of users":             {" => allowusers root", false},
		"list of groups":            {" => allowgroups root", false},
		"list of refused users":     {" => denyusers root@127.0.0.1", false},
		"list of refused groups":    {" => denygroups staff", false},
	} {
		t.Run(name, func(t *testing.T) {
			settings := sshdDefaults
			if old, change, _ := strings.Cut(tt.change, " => "); old != "" {
				if !strings.Contains(settings, old) {
					t.Fatalf("%q is not in the settings", old)
				}
				settings = strings.Replace(settings, old, change, 1)
			} else if change != "" {
				settings += change + "\n"
			}
			if got := rootMayUsePassword(settings, "22"); got != tt.want {
				t.Errorf("got %v with\n%s", got, settings)
			}
		})
	}
	if rootMayUsePassword("", "22") {
		t.Error("true for an sshd that cannot be asked")
	}
}

func TestRootKeyNote(t *testing.T) {
	defer func(f func(string, ...string) string) { systemOutput = f }(systemOutput)
	ssh := func(address string) config.BackendConfig {
		return config.BackendConfig{Tag: "ssh", Type: config.BackendSSH, Address: address}
	}
	const set = "root P 2026-01-01 0 99999 7 -1\n"
	for name, tt := range map[string]struct {
		backend config.BackendConfig
		passwd  string
		login   string // what sshd is asked about, if it is
		note    bool
	}{
		"password":                  {ssh("127.0.0.1:22"), set, "user=root,host=127.0.0.1,addr=127.0.0.1,laddr=127.0.0.1,lport=22", true},
		"password, AlmaLinux 9":     {ssh("127.0.0.1:22"), "root PS 2026-01-01 0 99999 7 -1 (Password set, SHA512 crypt.)\n", "user=root,host=127.0.0.1,addr=127.0.0.1,laddr=127.0.0.1,lport=22", true},
		"by name":                   {ssh("localhost:22"), set, "user=root,host=127.0.0.1,addr=127.0.0.1,laddr=127.0.0.1,lport=22", true},
		"IPv6":                      {ssh("[::1]:22"), set, "user=root,host=::1,addr=::1,laddr=::1,lport=22", true},
		"locked":                    {ssh("127.0.0.1:22"), "root L 2026-01-01 0 99999 7 -1\n", "user=root,host=127.0.0.1,addr=127.0.0.1,laddr=127.0.0.1,lport=22", false},
		"none":                      {ssh("127.0.0.1:22"), "root NP 2026-01-01 0 99999 7 -1\n", "user=root,host=127.0.0.1,addr=127.0.0.1,laddr=127.0.0.1,lport=22", false},
		"not known":                 {ssh("127.0.0.1:22"), "", "user=root,host=127.0.0.1,addr=127.0.0.1,laddr=127.0.0.1,lport=22", false},
		"sshd listens elsewhere":    {ssh("127.0.0.1:2222"), set, "user=root,host=127.0.0.1,addr=127.0.0.1,laddr=127.0.0.1,lport=2222", false},
		"another server":            {ssh("192.0.2.1:22"), set, "", false},
		"another server, by name":   {ssh("example.com:22"), set, "", false},
		"no SSH":                    {config.BackendConfig{Type: config.BackendCustom, Address: "127.0.0.1:22"}, set, "", false},
		"no address, which is odd":  {ssh(""), set, "", false},
		"SOCKS, the usual backends": {config.BackendConfig{Tag: "socks", Type: config.BackendSOCKS, Address: "127.0.0.1:1080"}, set, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			asked := ""
			systemOutput = func(name string, args ...string) string {
				if name == "passwd" {
					return tt.passwd
				}
				if !strings.HasSuffix(name, "sshd") || len(args) != 3 || args[0] != "-T" || args[1] != "-C" {
					t.Errorf("ran %s %q", name, args)
				}
				asked = args[len(args)-1]
				return sshdDefaults
			}
			note := rootKeyNote(&tt.backend)
			if (note != "") != tt.note || asked != tt.login {
				t.Errorf("note %q, asked about %q", note, asked)
			}
		})
	}
}

func TestSystemOutput(t *testing.T) {
	defer func(d time.Duration) { systemWait = d }(systemWait)
	for command, want := range map[string]string{"echo yes": "yes\n", "echo yes; exit 1": "", "no-such-command": ""} {
		if got := systemOutput("sh", "-c", command); got != want {
			t.Errorf("%s: %q", command, got)
		}
	}
	if got := systemOutput("/no/such/program"); got != "" {
		t.Errorf("%q", got)
	}
	systemWait = 50 * time.Millisecond
	start := time.Now()
	if got := systemOutput("sh", "-c", "echo yes; sleep 30; echo no"); got != "" || time.Since(start) > 20*time.Second {
		t.Errorf("%q after %v", got, time.Since(start))
	}
}
