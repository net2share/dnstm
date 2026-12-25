package network

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/net2share/dnstm/internal/golden"
)

// fakeIptables keeps one rule per line in $FAKE_DIR/<name>.rules. It uses
// only shell builtins, because PATH holds nothing but the fakes.
// FAKE_FAIL_<name>_<op> makes an operation (S, C, I, D) exit with that code
// without doing anything (so FAKE_FAIL_iptables_C=1 is a -C that never
// finds a rule), printing FAKE_FAIL_MSG if set.
const fakeIptables = `#!/bin/sh
name=${0##*/}
printf '%s\n' "$name $*" >> "$FAKE_DIR/calls"
if [ "$1" = "-w" ]; then shift; case $1 in [0-9]*) shift ;; esac; fi
op=$1; shift
eval "code=\${FAKE_FAIL_${name}_${op#-}:-}"
if [ -n "$code" ]; then printf '%s\n' "${FAKE_FAIL_MSG:-$name: $op failed}" >&2; exit "$code"; fi
state="$FAKE_DIR/$name.rules"
[ -f "$state" ] || : > "$state"
rule="$*"
case $op in
-S) while IFS= read -r l; do printf '%s\n' "-A $l"; done < "$state" ;;
-C) while IFS= read -r l; do [ "$l" = "$rule" ] && exit 0; done < "$state"; exit 1 ;;
-I) { printf '%s\n' "$rule"; while IFS= read -r l; do printf '%s\n' "$l"; done < "$state"; } > "$state.new"
    while IFS= read -r l; do printf '%s\n' "$l"; done < "$state.new" > "$state" ;;
-D) found=; : > "$state.new"
    while IFS= read -r l; do
      if [ -z "$found" ] && [ "$l" = "$rule" ]; then found=1; else printf '%s\n' "$l" >> "$state.new"; fi
    done < "$state"
    [ -n "$found" ] || exit 1
    while IFS= read -r l; do printf '%s\n' "$l"; done < "$state.new" > "$state" ;;
esac
`

// fakeUFW reports $FAKE_UFW as its status, in English only when the locale
// variables ask for it. It keeps its rules in $FAKE_DIR/ufw.rules, as 'ufw
// show added' prints them.
const fakeUFW = `#!/bin/sh
printf '%s\n' "ufw $*" >> "$FAKE_DIR/calls"
state="$FAKE_DIR/ufw.rules"
[ -f "$state" ] || : > "$state"
case $1 in
status) if [ -n "$LANGUAGE" ] || [ "$LC_ALL" != C ]; then echo "Status: aktiv"; else echo "Status: $FAKE_UFW"; fi ;;
show) echo "Added user rules (see 'ufw status' for running firewall):"; while IFS= read -r l; do printf '%s\n' "$l"; done < "$state" ;;
allow) echo "ufw allow $2${4:+ comment '$4'}" >> "$state" ;;
delete) out=; while IFS= read -r l; do case $l in "ufw allow $3"|"ufw allow $3 "*) ;; *) out="$out$l
" ;; esac; done < "$state"; printf '%s' "$out" > "$state" ;;
esac
`

// fakeFirewalld keeps its permanent ports in $FAKE_DIR/firewalld.ports.
const fakeFirewalld = `#!/bin/sh
printf '%s\n' "firewall-cmd $*" >> "$FAKE_DIR/calls"
case "$*" in --permanent*) ;; *--query-port*) exit 1 ;; *) exit 0 ;; esac
state="$FAKE_DIR/firewalld.ports"
[ -f "$state" ] || : > "$state"
shift
for a; do
  p=${a#*=}; has=; rest=
  while IFS= read -r l; do if [ "$l" = "$p" ]; then has=1; else rest="$rest$l
"; fi; done < "$state"
  case $a in
  --query-port=*) [ -n "$has" ] || exit 1 ;;
  --add-port=*) [ -n "$has" ] || echo "$p" >> "$state" ;;
  --remove-port=*) printf '%s' "$rest" > "$state" ;;
  esac
done
`

const fakeLogger = `#!/bin/sh
printf '%s\n' "${0##*/} $*" >> "$FAKE_DIR/calls"
`

const fakeSave = `#!/bin/sh
printf '%s\n' "${0##*/} $*" >> "$FAKE_DIR/calls"
echo "saved by ${0##*/}"
`

// fakeHost puts the given fake commands alone on PATH.
func fakeHost(t *testing.T, cmds map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("FAKE_DIR", dir)
	for name, script := range cmds {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
	}
	prev, prevMarks := sysconfigDir, firewalldMarks
	sysconfigDir, firewalldMarks = filepath.Join(dir, "sysconfig"), filepath.Join(dir, "firewalld-ports")
	t.Cleanup(func() { sysconfigDir, firewalldMarks = prev, prevMarks })
	return dir
}

func iptablesHost(t *testing.T) string {
	return fakeHost(t, map[string]string{
		"iptables": fakeIptables, "ip6tables": fakeIptables, "netfilter-persistent": fakeLogger,
	})
}

func lines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func rules(t *testing.T, dir, bin string) []string {
	var out []string
	for _, l := range lines(t, filepath.Join(dir, bin+".rules")) {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

func countCalls(t *testing.T, dir, prefix string) int {
	n := 0
	for _, l := range lines(t, filepath.Join(dir, "calls")) {
		if strings.HasPrefix(l, prefix) {
			n++
		}
	}
	return n
}

func wantPort53Rules(t *testing.T, dir, bin string) {
	t.Helper()
	got := rules(t, dir, bin)
	if len(got) != 1 || got[0] != strings.Join(port53Rules[0], " ") {
		t.Errorf("%s rules = %q, want the udp rule once", bin, got)
	}
}

func TestAllowPort53Iptables(t *testing.T) {
	dir := iptablesHost(t)
	for i := 0; i < 3; i++ {
		if err := AllowPort53(); err != nil {
			t.Fatalf("AllowPort53 #%d: %v", i+1, err)
		}
	}
	wantPort53Rules(t, dir, "iptables")
	wantPort53Rules(t, dir, "ip6tables")
	if n := countCalls(t, dir, "netfilter-persistent save"); n != 1 {
		t.Errorf("saved %d times, want once (only when rules change)", n)
	}
}

func TestAllowPort53WithoutIPv6(t *testing.T) {
	dir := iptablesHost(t)
	t.Setenv("FAKE_FAIL_ip6tables_S", "3") // ipv6.disable=1
	if err := AllowPort53(); err != nil {
		t.Fatalf("AllowPort53: %v", err)
	}
	wantPort53Rules(t, dir, "iptables")
	if got := rules(t, dir, "ip6tables"); len(got) != 0 {
		t.Errorf("ip6tables rules = %q, want none", got)
	}
	if n := countCalls(t, dir, "netfilter-persistent save"); n != 1 {
		t.Errorf("saved %d times, want 1", n)
	}
}

func TestAllowPort53IPv6FailureStillSavesIPv4(t *testing.T) {
	dir := iptablesHost(t)
	t.Setenv("FAKE_FAIL_ip6tables_I", "2")
	if err := AllowPort53(); err == nil {
		t.Fatal("AllowPort53 succeeded, want the ip6tables error")
	}
	wantPort53Rules(t, dir, "iptables")
	if n := countCalls(t, dir, "netfilter-persistent save"); n != 1 {
		t.Errorf("saved %d times, want 1: the IPv4 rules must persist", n)
	}
}

func TestAllowPort53CheckErrorIsNotMissing(t *testing.T) {
	dir := iptablesHost(t)
	t.Setenv("FAKE_FAIL_iptables_C", "4") // xtables lock held
	if err := AllowPort53(); err == nil {
		t.Fatal("AllowPort53 succeeded, want the iptables -C error")
	}
	if n := countCalls(t, dir, "iptables -w 5 -I"); n != 0 {
		t.Errorf("inserted %d iptables rules after a failed check, want 0", n)
	}
	wantPort53Rules(t, dir, "ip6tables")
}

// within fails the test if f does not return in time: the add and remove
// loops must end even when iptables misbehaves.
func within(t *testing.T, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("did not return")
	}
}

func TestAddEndsWhenCheckNeverFindsTheRule(t *testing.T) {
	dir := iptablesHost(t)
	t.Setenv("FAKE_FAIL_iptables_C", "1")
	within(t, func() { AllowPort53() })
	if n := countCalls(t, dir, "iptables -w 5 -I"); n != 1 {
		t.Errorf("inserted %d times, want once", n)
	}
}

func TestRemoveEndsWhenRulesNeverGo(t *testing.T) {
	dir := iptablesHost(t)
	t.Setenv("FAKE_FAIL_iptables_C", "0") // always "present"
	t.Setenv("FAKE_FAIL_iptables_D", "0") // and every delete "succeeds"
	var err error
	within(t, func() { _, err = RemovePort53Rules() })
	if n := countCalls(t, dir, "iptables -w 5 -D"); n != 2*maxCopies {
		t.Errorf("deleted %d times, want %d", n, 2*maxCopies)
	}
	if err == nil {
		t.Error("rules that never go away were not reported")
	}
}

func TestSaveFailureIsReported(t *testing.T) {
	dir := fakeHost(t, map[string]string{"iptables": fakeIptables, "netfilter-persistent": "#!/bin/sh\nexit 1\n"})
	err := AllowPort53()
	if err == nil || !strings.Contains(err.Error(), "not saved") {
		t.Errorf("AllowPort53 = %v, want a not-saved error", err)
	}
	wantPort53Rules(t, dir, "iptables")
}

func TestIPv6CheckErrorKeepsIPv4(t *testing.T) {
	dir := iptablesHost(t)
	t.Setenv("FAKE_FAIL_ip6tables_C", "4")
	if err := AllowPort53(); err == nil {
		t.Fatal("AllowPort53 succeeded, want the ip6tables error")
	}
	wantPort53Rules(t, dir, "iptables")
	if n := countCalls(t, dir, "netfilter-persistent save"); n != 1 {
		t.Errorf("saved %d times, want 1", n)
	}
}

func TestRemovePort53Rules(t *testing.T) {
	dir := iptablesHost(t)
	udp := strings.Join(port53Rules[0], " ")
	other := "INPUT -p tcp --dport 22 -j ACCEPT"
	if err := os.WriteFile(filepath.Join(dir, "iptables.rules"), []byte(udp+"\n"+other+"\n"+udp+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := RemovePort53Rules(); err != nil {
		t.Fatal(err)
	}
	if got := rules(t, dir, "iptables"); len(got) != 1 || got[0] != other {
		t.Errorf("iptables rules = %q, want only %q", got, other)
	}
	if _, err := RemovePort53Rules(); err != nil {
		t.Fatal(err)
	}
	if n := countCalls(t, dir, "netfilter-persistent save"); n != 1 {
		t.Errorf("saved %d times, want once", n)
	}
}

func TestUFW(t *testing.T) {
	t.Setenv("LANGUAGE", "de_DE:de") // must not hide that ufw is active
	t.Setenv("FAKE_UFW", "active")
	dir := fakeHost(t, map[string]string{"ufw": fakeUFW, "iptables": fakeIptables})
	if got := DetectFirewall(); got != FirewallUFW {
		t.Fatalf("DetectFirewall = %v, want ufw", got)
	}
	if err := AllowPort53(); err != nil {
		t.Fatal(err)
	}
	if countCalls(t, dir, "ufw allow 53/udp comment dnstm") != 1 || countCalls(t, dir, "ufw allow") != 1 {
		t.Error("want ufw allow 53/udp alone")
	}
	if got := rules(t, dir, "iptables"); len(got) != 0 {
		t.Errorf("iptables rules = %q, want none under active ufw", got)
	}
}

func TestInactiveUFW(t *testing.T) {
	t.Setenv("FAKE_UFW", "inactive")
	dir := fakeHost(t, map[string]string{"ufw": fakeUFW, "iptables": fakeIptables})
	if got := DetectFirewall(); got != FirewallIptables {
		t.Fatalf("DetectFirewall = %v, want iptables", got)
	}
	if err := AllowPort53(); err != nil {
		t.Fatal(err)
	}
	wantPort53Rules(t, dir, "iptables")
	if countCalls(t, dir, "ufw allow 53/udp") != 1 {
		t.Error("inactive ufw did not get the rule for when it is enabled")
	}
	if _, err := RemovePort53Rules(); err != nil {
		t.Fatal(err)
	}
	if countCalls(t, dir, "ufw delete allow 53/udp") != 1 {
		t.Error("ufw rule not removed")
	}
}

func TestFirewalld(t *testing.T) {
	dir := fakeHost(t, map[string]string{"firewall-cmd": fakeFirewalld, "systemctl": fakeLogger, "iptables": fakeIptables})
	if got := DetectFirewall(); got != FirewallFirewalld {
		t.Fatalf("DetectFirewall = %v, want firewalld", got)
	}
	if err := AllowPort53(); err != nil {
		t.Fatal(err)
	}
	if got := lines(t, filepath.Join(dir, "calls")); !slices.Contains(got, "firewall-cmd --add-port=53/udp") ||
		!slices.Contains(got, "firewall-cmd --permanent --add-port=53/udp") {
		t.Errorf("calls = %q, want 53/udp alone added, runtime and permanent", got)
	}
	if countCalls(t, dir, "firewall-cmd --reload") != 0 {
		t.Error("firewalld reloaded")
	}
}

func TestSaveToSysconfig(t *testing.T) {
	fakeHost(t, map[string]string{"iptables": fakeIptables, "iptables-save": fakeSave, "ip6tables-save": fakeSave})
	if err := os.MkdirAll(sysconfigDir, 0755); err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(sysconfigDir, "iptables")
	if err := os.WriteFile(saved, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := AllowPort53(); err != nil {
		t.Fatal(err)
	}
	if got := lines(t, saved); len(got) != 1 || got[0] != "saved by iptables-save" {
		t.Errorf("%s = %q, want the iptables-save output", saved, got)
	}
	if _, err := os.Stat(filepath.Join(sysconfigDir, "ip6tables")); !os.IsNotExist(err) {
		t.Error("created /etc/sysconfig/ip6tables, which the host did not have")
	}
}

// Where iptables cannot read its chains (an unprivileged container), install
// could not have added a rule, so removing finds nothing to fail on.
func TestRemovePort53RulesWhereIptablesIsUnusable(t *testing.T) {
	iptablesHost(t)
	t.Setenv("FAKE_FAIL_iptables_S", "3")
	t.Setenv("FAKE_FAIL_iptables_C", "3")
	t.Setenv("FAKE_FAIL_ip6tables_S", "3")
	if _, err := RemovePort53Rules(); err != nil {
		t.Fatalf("RemovePort53Rules: %v", err)
	}
}

func TestRemovePort53RulesReportsCheckFailure(t *testing.T) {
	iptablesHost(t)
	t.Setenv("FAKE_FAIL_iptables_C", "3")
	if _, err := RemovePort53Rules(); err == nil {
		t.Fatal("RemovePort53Rules succeeded, want the iptables -C error")
	}
}

// A held xtables lock is not an unusable iptables: the rules may be there.
func TestRemovePort53RulesReportsHeldLock(t *testing.T) {
	dir := iptablesHost(t)
	if err := AllowPort53(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_FAIL_iptables_S", "4")
	t.Setenv("FAKE_FAIL_MSG", "Another app is currently holding the xtables lock. Stopped waiting after 5s.")
	_, err := RemovePort53Rules()
	if err == nil || !strings.Contains(err.Error(), "xtables lock") {
		t.Fatalf("RemovePort53Rules = %v, want the lock error", err)
	}
	wantPort53Rules(t, dir, "iptables")
}

func TestRemoveKeepsUnmarkedRules(t *testing.T) {
	t.Setenv("FAKE_UFW", "active")
	read := func(dir, name string) string {
		data, _ := os.ReadFile(filepath.Join(dir, name))
		return string(data)
	}
	write := func(dir, name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		name, tool, script, file, before, after string
		kept                                    []string
	}{
		{"ufw, ours", "ufw", fakeUFW, "ufw.rules", "ufw allow 22/tcp\n", "ufw allow 22/tcp\n", nil},
		{"ufw, admin's", "ufw", fakeUFW, "ufw.rules", "ufw allow 53/udp comment 'bind9'\n", "ufw allow 53/udp comment 'bind9'\n", []string{"ufw delete allow 53/udp"}},
		{"ufw, admin's limit", "ufw", fakeUFW, "ufw.rules", "ufw limit 53/udp\n", "ufw limit 53/udp\n", []string{"ufw delete limit 53/udp"}},
		{"ufw, no comment", "ufw", fakeUFW, "ufw.rules", "ufw allow 53/tcp\n", "ufw allow 53/tcp\n", []string{"ufw delete allow 53/tcp"}},
		{"firewalld, ours", "firewall-cmd", fakeFirewalld, "firewalld.ports", "22/tcp\n", "22/tcp\n", nil},
		{"firewalld, admin's", "firewall-cmd", fakeFirewalld, "firewalld.ports", "53/udp\n", "53/udp\n", []string{"firewall-cmd --remove-port=53/udp", "firewall-cmd --permanent --remove-port=53/udp"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := fakeHost(t, map[string]string{tt.tool: tt.script, "systemctl": fakeLogger, "iptables": fakeIptables})
			write(dir, tt.file, tt.before)
			for range 2 { // the second time, dnstm's own rules are there
				if err := AllowPort53(); err != nil {
					t.Fatal(err)
				}
			}
			if got := read(dir, tt.file); strings.Count(got, "53/udp") != 1 {
				t.Errorf("rules after two adds:\n%s", got)
			}
			kept, err := RemovePort53Rules()
			if err != nil || !slices.Equal(kept, tt.kept) {
				t.Errorf("kept %q, %v; want %q", kept, err, tt.kept)
			}
			if got := read(dir, tt.file); got != tt.after {
				t.Errorf("rules afterwards:\n%s", got)
			}
		})
	}

	dir := iptablesHost(t)
	write(dir, "iptables.rules", "INPUT -p udp -m udp --dport 53 -j ACCEPT\nINPUT -p tcp -m tcp --dport 53 -j ACCEPT\nINPUT -p udp -m udp --dport 53 -j ACCEPT\nINPUT -s 10.0.0.1 -p udp --dport 53 -j ACCEPT\n")
	if kept, err := RemovePort53Rules(); err != nil || !slices.Equal(kept, []string{"iptables -D INPUT -p udp --dport 53 -j ACCEPT", "iptables -D INPUT -p tcp --dport 53 -j ACCEPT", "iptables -D INPUT -p udp --dport 53 -j ACCEPT", "netfilter-persistent save"}) {
		t.Errorf("iptables: kept %q, %v", kept, err)
	}
}

// Versions up to 0.8.0 opened TCP too: that rule stays, does not come back
// once the admin removes it, and goes with uninstall.
func TestOldTCPRule(t *testing.T) {
	t.Setenv("FAKE_UFW", "active")
	tcp := strings.Join(port53Rules[1], " ")
	for _, tt := range []struct{ name, tool, script, file, old string }{
		{"iptables", "iptables", fakeIptables, "iptables.rules", tcp + "\n" + strings.Join(port53Rules[0], " ") + "\n"},
		{"ufw", "ufw", fakeUFW, "ufw.rules", "ufw allow 53/udp comment 'dnstm'\nufw allow 53/tcp comment 'dnstm'\n"},
		{"firewalld", "firewall-cmd", fakeFirewalld, "firewalld.ports", "53/udp\n53/tcp\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := fakeHost(t, map[string]string{tt.tool: tt.script, "systemctl": fakeLogger})
			state := filepath.Join(dir, tt.file)
			for path, data := range map[string]string{state: tt.old, firewalldMarks: "53/udp\n53/tcp\n"} {
				if err := os.WriteFile(path, []byte(data), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if err := AllowPort53(); err != nil {
				t.Fatal(err)
			}
			if got, _ := os.ReadFile(state); string(got) != tt.old {
				t.Errorf("rules changed to:\n%s", got)
			}
			if kept, err := RemovePort53Rules(); err != nil || len(kept) != 0 {
				t.Errorf("RemovePort53Rules = %q, %v", kept, err)
			}
			if got, _ := os.ReadFile(state); len(got) != 0 {
				t.Errorf("left after uninstall:\n%s", got)
			}
			if err := AllowPort53(); err != nil {
				t.Fatal(err)
			}
			if got, _ := os.ReadFile(state); strings.Contains(string(got), "tcp") {
				t.Errorf("the TCP rule came back:\n%s", got)
			}
		})
	}
}

// A TCP port the admin closed and later opened again is theirs.
func TestFirewalldForgetsClosedPort(t *testing.T) {
	dir := fakeHost(t, map[string]string{"firewall-cmd": fakeFirewalld, "systemctl": fakeLogger})
	state := filepath.Join(dir, "firewalld.ports")
	write := func(path, data string) {
		if err := os.WriteFile(path, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(state, "53/udp\n") // 53/tcp closed by hand
	write(firewalldMarks, "53/udp\n53/tcp\n")
	if err := AllowPort53(); err != nil {
		t.Fatal(err)
	}
	if got := markedFirewalld(); !slices.Equal(got, []string{"53/udp"}) {
		t.Errorf("marks = %q, want 53/udp alone", got)
	}
	write(state, "53/udp\n53/tcp\n")
	if err := AllowPort53(); err != nil {
		t.Fatal(err)
	}
	if kept, err := RemovePort53Rules(); err != nil || len(kept) != 2 {
		t.Errorf("RemovePort53Rules = %q, %v; want the commands for 53/tcp", kept, err)
	}
	if got, _ := os.ReadFile(state); string(got) != "53/tcp\n" {
		t.Errorf("ports after uninstall: %q, want 53/tcp kept", got)
	}
}

// Uninstall finds the rules and ports an older version added by these.
func TestFirewallMarkNames(t *testing.T) {
	golden.Check(t, "firewall-marks.txt", "rule comment: "+ruleComment+"\nfirewalld ports: "+firewalldMarks+"\n")
}
