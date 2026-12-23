package cmd

import (
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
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
		got, err := readPassword(strings.NewReader(in))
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
