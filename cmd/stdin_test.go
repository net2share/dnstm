package cmd

import (
	"strings"
	"testing"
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
		strings.Repeat("x", maxStdinPassword-1) + "\n": strings.Repeat("x", maxStdinPassword-1),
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
