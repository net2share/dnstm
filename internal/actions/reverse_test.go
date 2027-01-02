package actions

import (
	"encoding/base64"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/router"
)

var hexKey = strings.Repeat("0a", 32)

func TestParseReverseLink(t *testing.T) {
	good := "dnst://R.example.com/vaydns/reverse?pubkey=" + hexKey + "&secret=" + hexKey
	exit, err := ParseReverseLink(good + "&record-type=cname&idle-timeout=20s&keepalive=3s#My_Tag")
	want := config.ExitConfig{Tag: "My_Tag", Domain: "R.example.com", PubKey: hexKey, Secret: hexKey, RecordType: "cname", IdleTimeout: "20s", KeepAlive: "3s"}
	if err != nil || exit.Tag != want.Tag || exit.Domain != want.Domain || exit.PubKey != want.PubKey || exit.Secret != want.Secret ||
		exit.RecordType != want.RecordType || exit.IdleTimeout != want.IdleTimeout || exit.KeepAlive != want.KeepAlive || exit.Resolvers != nil {
		t.Errorf("%+v, %v", exit, err)
	}
	if _, err := ParseReverseLink(good); err != nil {
		t.Errorf("without a tag: %v", err)
	}
	for link, want := range map[string]string{
		"dnst://t.example.com/vaydns/socks?pubkey=" + hexKey:                     "for clients of a tunnel with the backend socks, not",
		"dnst://t.example.com/vaydns/other?pubkey=" + hexKey:                     "for clients of a tunnel, not",
		strings.Replace(good, "vaydns", "dnstt", 1):                              "needs a newer dnstm: it does not know reverse tunnels over 'dnstt'",
		"dnst://r.example.com/vaydns/reverse?pubkey=" + hexKey:                   "damaged or incomplete",
		"dnst://r.example.com/vaydns/reverse?secret=" + hexKey:                   "pubkey must be 64 hex digits",
		"dnst://localhost/vaydns/reverse?pubkey=" + hexKey + "&secret=" + hexKey: "invalid domain",
		good + "&record-type=soa":                                                "record_type must be",
		good + "&idle-timeout=now":                                               "invalid idle_timeout",
		"way-out":                                                                "not a dnst:// link",
	} {
		if _, err := ParseReverseLink(link); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", link, err, want)
		}
	}
}

// People paste what 'reverse add' printed, or a part of it.
func TestParseReverseLinkInText(t *testing.T) {
	link := "dnst://r.example.com/vaydns/reverse?pubkey=" + hexKey + "&secret=" + hexKey + "#way-out"
	for _, text := range []string{" " + link + "\n", "'" + link + "'", `"` + link + `"`, "`" + link + "`", "echo '" + link + "' | sudo dnstm reverse join -", "sudo dnstm reverse join " + link + " -t home", "Private link:\r\n" + link + "\r\n\r\nOn",
		link[:60] + "\n" + link[60:130] + "\r\n" + link[130:] + "\n\nSeveral servers", "sudo dnstm reverse join '" + link[:80] + "\n" + link[80:] + "'"} {
		if exit, err := ParseReverseLink(text); err != nil || exit.Tag != "way-out" || exit.Secret != hexKey {
			t.Errorf("%q: %+v, %v", text, exit, err)
		}
	}
}

// What a link holds is not for the terminal as it is.
func TestParseReverseLinkControlCharacters(t *testing.T) {
	fields := map[string]string{"pubkey": hexKey, "secret": hexKey, "domain": "r.example.com", "transport": "vaydns", "backend": "reverse", "record": "txt", "idle": "10s", "alive": "2s"}
	parse := func(f map[string]string) error {
		_, err := ParseReverseLink("dnst://" + base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil,
			`{"transport":{"type":"%s","domain":"%s","pubkey":"%s","record_type":"%s","idle_timeout":"%s","keepalive":"%s"},"backend":{"type":"%s","secret":"%s"}}`,
			f["transport"], f["domain"], f["pubkey"], f["record"], f["idle"], f["alive"], f["backend"], f["secret"])))
		return err
	}
	if err := parse(fields); err != nil {
		t.Fatal(err)
	}
	for name := range fields {
		f := maps.Clone(fields)
		f[name] = `x\u001b[2J\u009b`
		if err := parse(f); err == nil || strings.ContainsFunc(err.Error(), func(r rune) bool { return r != '\n' && unicode.IsControl(r) }) {
			t.Errorf("%s: %q", name, err)
		}
	}
}

func TestReverseTags(t *testing.T) {
	long, odd := strings.Repeat("b", 63), strings.Repeat("a", 60)+"-aa"
	cfg := &config.Config{
		Backends: []config.BackendConfig{{Tag: "socks", Type: config.BackendSOCKS}, {Tag: "own", Type: config.BackendReverse}},
		Tunnels:  []config.TunnelConfig{{Tag: "way-out", Backend: "own"}, {Tag: "plain", Backend: "socks"}},
		Exits:    []config.ExitConfig{{Tag: "way-out-2", Domain: "h.example.com"}, {Tag: long}, {Tag: odd}},
	}
	for want, tag := range map[string]string{"free": "free", "Way_Out": "way-out-3", "plain": "plain-2", "own": "own-2"} {
		if got := FreeReverseTag(cfg, want); got != tag {
			t.Errorf("%s: %s, want %s", want, got, tag)
		}
	}
	// What a link says can be anything.
	for _, want := range []string{"", "x", "all", "a/../b", "\x1b[2J", strings.Repeat("a", 64), long, odd} {
		if got := FreeReverseTag(cfg, want); router.ValidateTag(got) != nil || cfg.ReverseTagTaken(got) != "" {
			t.Errorf("%q: %q", want, got)
		}
	}
	for tag, want := range map[string]string{"free": "", "way-out": "in use", "way-out-2": "in use", "plain": "in use", "own": "in use", "socks": "reserved", "ab": "at least 3"} {
		if err := CheckNewReverseTag(cfg, tag); want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v, want %q", tag, err, want)
		}
	}
	if err := CheckNewExit(cfg, &config.ExitConfig{Domain: "H.example.com"}); err == nil || !strings.Contains(err.Error(), "'dnstm reverse remove -t way-out-2 --force'") {
		t.Errorf("a second exit for one domain: %v", err)
	}
	if err := CheckNewExit(cfg, &config.ExitConfig{Domain: "i.example.com"}); err != nil {
		t.Error(err)
	}
}

// The same link again is no update, also if the config names the defaults, which
// a link leaves out. One with another domain or setting is.
func TestExitToUpdate(t *testing.T) {
	cfg := &config.Config{Exits: []config.ExitConfig{{Tag: "home", Domain: "h.example.com", PubKey: "0a", Secret: "0b", RecordType: "txt", IdleTimeout: "10s", KeepAlive: "2s"}}}
	for name, tt := range map[string]struct {
		link    config.ExitConfig
		updates bool
	}{
		"the same":       {config.ExitConfig{Domain: "H.example.com"}, false},
		"other spelling": {config.ExitConfig{Domain: "h.example.com", RecordType: "txt", IdleTimeout: "10000ms"}, false},
		"domain":         {config.ExitConfig{Domain: "h.example.com", Domains: []string{"h.example.net"}}, true},
		"record type":    {config.ExitConfig{Domain: "h.example.com", RecordType: "cname"}, true},
		"idle timeout":   {config.ExitConfig{Domain: "h.example.com", IdleTimeout: "20s"}, true},
		"keepalive":      {config.ExitConfig{Domain: "h.example.com", KeepAlive: "3s"}, true},
	} {
		tt.link.PubKey, tt.link.Secret = "0A", "0B"
		if got := ExitToUpdate(cfg, &tt.link); (got != nil) != tt.updates {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestParseResolvers(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "8.8.8.8, 1.1.1.1": "", "8.8.8.8,1.1.1.1": "", // the default ones are not stored
		"1.1.1.1,8.8.8.8": "1.1.1.1 8.8.8.8", " 9.9.9.9 ": "9.9.9.9",
		"tls://1.1.1.1 https://dns.example/query":           "tls://1.1.1.1 https://dns.example/query",
		"192.0.2.1,192.0.2.2,192.0.2.3 192.0.2.4,192.0.2.5": "192.0.2.1 192.0.2.2 192.0.2.3 192.0.2.4 192.0.2.5",
	} {
		if got, err := ParseResolvers(in); err != nil || strings.Join(got, " ") != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
	if _, err := ParseResolvers("8.8.8.8,x://y"); err == nil {
		t.Error("an unknown kind of resolver")
	}
	if _, err := ParseResolvers("8.8.8.8,https://dns.example:0/q"); err == nil || err.Error() != "resolver 'https://dns.example:0/q': its port must be a number between 1 and 65535" {
		t.Errorf("a port that cannot exist: %v", err)
	}
	if _, err := ParseResolvers("192.0.2.1,192.0.2.2,192.0.2.3 192.0.2.4,192.0.2.5,192.0.2.6"); err == nil || err.Error() != "6 resolvers are too many: use at most 5" {
		t.Errorf("one too many: %v", err)
	}
}

// A reverse backend comes with its tunnel, so nothing offers it.
func TestReverseBackendIsNotOffered(t *testing.T) {
	for _, o := range BackendTypeOptions() {
		if o.Value == string(config.BackendReverse) {
			t.Error("backend add offers it")
		}
	}
	if slices.Contains(config.GetBackendTypes(), config.BackendReverse) {
		t.Error("backend available lists it")
	}
}
