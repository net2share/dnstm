package cmd

import (
	"os"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/service"
	"github.com/net2share/dnstm/internal/testutil"
)

func TestReadPassword(t *testing.T) {
	for in, want := range map[string]string{
		"secret":                                "secret",
		"secret\n":                              "secret",
		"secret\r\n":                            "secret",
		" a b \n":                               " a b ",
		"":                                      "",
		"\n":                                    "",
		"two\nlines\n":                          "",
		"x\n\n":                                 "",
		strings.Repeat("x", maxStdinPassword):   strings.Repeat("x", maxStdinPassword),
		strings.Repeat("x", maxStdinPassword+1): "",
		strings.Repeat("x", maxStdinPassword) + "\r\n": strings.Repeat("x", maxStdinPassword),
	} {
		got, err := readPassword(strings.NewReader(in), "password")
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%.20q: %.20q, %v", in, got, err)
		}
	}
}

func TestPasswordStdinFlag(t *testing.T) {
	for _, args := range [][]string{
		{"backend", "add"}, {"backend", "auth"}, {"tunnel", "share"},
	} {
		root, ran := testRoot()
		root.SetArgs(append(args, "--password-stdin"))
		if err := root.Execute(); err != nil || *ran == "" {
			t.Errorf("%v: ran %q, %v", args, *ran, err)
		}
		root, ran = testRoot()
		root.SetArgs(append(args, "--password-stdin", "--password", "x"))
		if err := root.Execute(); err == nil || *ran != "" {
			t.Errorf("%v accepted both flags", args)
		}
	}
}

func TestReadStdinLink(t *testing.T) {
	join, status := actions.Get(actions.ActionReverseJoin), actions.Get(actions.ActionReverseStatus)
	for _, tt := range []struct {
		action   *actions.Action
		arg, in  string
		want     string
		wantFail bool
	}{
		{join, "-", "dnst://x\n", "dnst://x", false},
		{join, "-", "", "", true},
		{join, "dnst://y", "dnst://x\n", "dnst://y", false},
		{status, "-", "dnst://x\n", "-", false},
	} {
		cmd := BuildCobraCommand(tt.action)
		cmd.SetIn(strings.NewReader(tt.in))
		args, err := readStdinLink(tt.action, cmd, []string{tt.arg})
		if (err != nil) != tt.wantFail || err == nil && args[0] != tt.want {
			t.Errorf("%s %s: %q, %v", tt.action.ID, tt.arg, args, err)
		}
		if err != nil && !strings.Contains(err.Error(), "no link on standard input") {
			t.Errorf("message: %v", err)
		}
	}
}

// 'reverse join -' hands the link from standard input to the handler.
func TestJoinReadsStdin(t *testing.T) {
	testutil.FakeServer(t, nil, nil)
	action := *actions.Get(actions.ActionReverseJoin)
	action.RequiresRoot, action.RequiresInstalled = false, false
	got := ""
	action.Handler = func(ctx *actions.Context) error {
		got = ctx.GetArg(0)
		return nil
	}
	for in, want := range map[string]string{"dnst://x\n": "dnst://x", "dnst://x\ny\n": "dnst://x\ny"} {
		cmd := BuildCobraCommand(&action)
		cmd.SetIn(strings.NewReader(in))
		cmd.SetArgs([]string{"-"})
		if err := cmd.Execute(); err != nil || got != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
}

// Without --force, remove says what it would delete.
func TestRemoveSaysWhatItDeletes(t *testing.T) {
	testutil.FakeServer(t, nil, nil)
	key := strings.Repeat("0a", 32)
	cfg := &config.Config{
		Backends: []config.BackendConfig{{Tag: "own", Type: config.BackendReverse, Address: "127.0.0.1:2000", Reverse: &config.ReverseConfig{Secret: key, Proxy: "127.0.0.1:2001"}},
			{Tag: "web", Type: config.BackendCustom, Address: "127.0.0.1:2002"}},
		Tunnels: []config.TunnelConfig{{Tag: "way-out", Transport: config.TransportVayDNS, Backend: "own", Domain: "r.example.com"},
			{Tag: "plain", Transport: config.TransportVayDNS, Backend: "web", Domain: "p.example.com"}},
		Exits: []config.ExitConfig{{Tag: "home", Domain: "h.example.com", PubKey: key, Secret: key}},
	}
	if err := cfg.SaveToPath(config.GetConfigPath()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(service.GetServicePath("dnstm-reverse@old"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	const link = "the link no longer works"
	for _, tt := range [][3]string{
		{actions.ActionReverseRemove, "way-out", link}, {actions.ActionTunnelRemove, "way-out", link}, {actions.ActionTunnelRemove, "plain", "key or certificate"},
		{actions.ActionReverseRemove, "home", "join again with the same link"}, {actions.ActionReverseRemove, "old", "all that is left"}, {actions.ActionReverseRemove, "plain", "not found"},
	} {
		action := *actions.Get(tt[0])
		action.RequiresRoot, action.RequiresInstalled = false, false
		cmd := BuildCobraCommand(&action)
		cmd.SetArgs([]string{"-t", tt[1]})
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), tt[2]) {
			t.Errorf("%s: %v, want %q", tt[:2], err, tt[2])
		}
	}
}

func TestReadStdinFlags(t *testing.T) {
	action := actions.Get(actions.ActionBackendAuth)
	for _, given := range []bool{true, false} {
		cmd := BuildCobraCommand(action)
		cmd.SetIn(strings.NewReader("secret\n"))
		want := ""
		if given {
			want = "secret"
			if err := cmd.Flags().Set("password-stdin", "true"); err != nil {
				t.Fatal(err)
			}
		}
		if err := readStdinFlags(action, cmd); err != nil {
			t.Fatal(err)
		}
		if got, _ := cmd.Flags().GetString("password"); got != want {
			t.Errorf("password %q, want %q", got, want)
		}
	}
}
