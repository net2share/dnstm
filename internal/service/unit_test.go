package service

import (
	"strings"
	"testing"
	"time"
)

func TestQuoteExecArg(t *testing.T) {
	cases := map[string]string{
		"plain":            `"plain"`,
		"two words":        `"two words"`,
		`pa$$w0rd$HOME`:    `"pa$$$$w0rd$$HOME"`,
		"S3cret%zz":        `"S3cret%%zz"`,
		`back\slash`:       `"back\\slash"`,
		`say "hi"`:         `"say \"hi\""`,
		"line\nExecStop=x": `"line\x0aExecStop=x"`,
		"tab\there":        `"tab\x09here"`,
		"":                 `""`,
		"ünïcode":          `"ünïcode"`,
		"p\xe4ss":          `"p\xe4ss"`,
		"\xff\xfe":         `"\xff\xfe"`,
	}
	for in, want := range cases {
		if got := QuoteExecArg(in); got != want {
			t.Errorf("QuoteExecArg(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestExecLine(t *testing.T) {
	got, err := ExecLine([]string{"/usr/local/bin/x", "-p", "a b"})
	if err != nil {
		t.Fatal(err)
	}
	if want := `"/usr/local/bin/x" "-p" "a b"`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if _, err := ExecLine(nil); err == nil {
		t.Error("empty argv accepted")
	}
	if _, err := ExecLine([]string{"relative/bin"}); err == nil {
		t.Error("relative executable accepted")
	}
	if _, err := ExecLine([]string{"/bin/x", "a\x00b"}); err == nil {
		t.Error("NUL accepted")
	}
}

func TestUnitEnvironment(t *testing.T) {
	cfg := &ServiceConfig{Name: "x", User: "u", Group: "g", Command: []string{"/bin/x"}, Environment: []string{"RUST_LOG=info,a::b=off"}}
	got, err := RenderUnit(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "\nEnvironment=RUST_LOG=info,a::b=off\nExecStart=") {
		t.Errorf("no Environment= line before ExecStart=:\n%s", got)
	}
	for _, bad := range []string{"", "A", "=x", "A=b c", "A=b\nExecStart=/x", "A=%h", `A="b"`, `A=\x`} {
		cfg.Environment = []string{bad}
		if _, err := RenderUnit(cfg); err == nil {
			t.Errorf("Environment %q accepted", bad)
		}
	}
}

func TestCheckUnitPath(t *testing.T) {
	ok := []string{"/etc/dnstm/tunnels/a/server.key", "/opt/k-1/key.pem", "/opt/100%/k", "/opt/ünï/k"}
	bad := []string{"relative/k", "/opt/../etc/k", "/opt//k", "/opt/k/", "/opt/my key", "/opt/k\n", `/opt/"k"`, `/opt/k\x`, "/opt/'k'", "/opt/\xe4/k", "/opt/\uFFFF/k"}
	for _, p := range ok {
		if err := CheckUnitPath(p); err != nil {
			t.Errorf("CheckUnitPath(%q) = %v, want nil", p, err)
		}
	}
	for _, p := range bad {
		if err := CheckUnitPath(p); err == nil {
			t.Errorf("CheckUnitPath(%q) accepted", p)
		}
	}
}

func TestRenderUnit_NoInjection(t *testing.T) {
	cfg := &ServiceConfig{
		Name:          "t",
		Description:   "100% test",
		User:          "dnstm",
		Group:         "dnstm",
		Command:       []string{"/bin/x", "127.0.0.1:22\nExecStartPre=+/bin/sh -c id"},
		ReadOnlyPaths: []string{"/opt/50%/k"},
	}
	unit, err := RenderUnit(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(unit, "\n") {
		if strings.HasPrefix(line, "ExecStartPre") {
			t.Fatalf("injected directive in unit:\n%s", unit)
		}
	}
	if !strings.Contains(unit, "\nAfter=network-online.target\nWants=network-online.target\n") {
		t.Errorf("dependencies:\n%s", unit)
	}
	cfg.InaccessiblePaths = []string{"/etc/dnstm/tunnels"}
	cfg.PartOf = []string{"dnstm-socks"}
	cfg.StartCheck = []string{"/bin/check", "50%"}
	unit, err = RenderUnit(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Description=100%% test\n", "ReadOnlyPaths=/opt/50%%/k\n", "InaccessiblePaths=-/etc/dnstm/tunnels\n", "After=network-online.target dnstm-socks.service\n", "Wants=network-online.target dnstm-socks.service\nPartOf=dnstm-socks.service\nStartLimitIntervalSec=0\n\n[Service]\n", "\nExecStartPre=\"/bin/check\" \"50%%\"\nExecStart="} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit missing %q:\n%s", want, unit)
		}
	}

	cfg = &ServiceConfig{Name: "t", User: "dnstm", Group: "dnstm", Command: []string{"/bin/x"},
		StopsWith: "dnstm-b", RuntimeDirectory: "dnstm-c", StopTimeout: 15 * time.Second}
	unit, err = RenderUnit(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"\nAfter=network-online.target\nWants=network-online.target\nPartOf=dnstm-b.service\nStartLimitIntervalSec=0\n\n[Service]\n",
		"\nRestartSec=5\nKillMode=mixed\nTimeoutStopSec=15\nRuntimeDirectory=dnstm-c\nStandardOutput="} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit missing %q:\n%s", want, unit)
		}
	}
	for _, change := range []func(){func() { cfg.StopsWith = "a\nb" }, func() { cfg.StopsWith, cfg.RuntimeDirectory = "", "a\nb" }} {
		change()
		if _, err := RenderUnit(cfg); err == nil {
			t.Error("a newline in the name of a service or directory accepted")
		}
	}
	cfg.RuntimeDirectory = ""

	cfg.Description = "evil\n[Service]"
	if _, err := RenderUnit(cfg); err == nil {
		t.Error("newline in Description accepted")
	}
	cfg.Description = "ok"
	cfg.ReadWritePaths = []string{"/var/lib/a b"}
	if _, err := RenderUnit(cfg); err == nil {
		t.Error("path with a space accepted")
	}
}
