package cmd

import (
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// testRoot builds the command tree with every handler replaced by one that
// records which command ran.
func testRoot() (*cobra.Command, *string) {
	root := &cobra.Command{Use: "dnstm", SilenceErrors: true, SilenceUsage: true}
	RegisterActionsWithRoot(root)
	ran := new(string)
	var stub func(*cobra.Command)
	stub = func(c *cobra.Command) {
		for _, sub := range c.Commands() {
			if sub.HasSubCommands() {
				stub(sub) // a submenu keeps its own RunE, which shows help
				continue
			}
			sub.Run = nil
			sub.RunE = func(cmd *cobra.Command, _ []string) error {
				*ran = cmd.CommandPath()
				return nil
			}
		}
	}
	stub(root)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	return root, ran
}

func TestCommandArgs(t *testing.T) {
	tests := []struct {
		args    []string
		wantRan string // "" when no command may run
		wantErr string
	}{
		{[]string{"tunnel"}, "", ""},
		{[]string{"tunnel", "help"}, "", ""},
		{[]string{"tunnel", "help", "list"}, "", ""},
		{[]string{"tunnel", "--help"}, "", ""},
		{[]string{"tunnel", "lst"}, "", `unknown command "lst" for "dnstm tunnel"`},
		{[]string{"tunnel", "lst"}, "", "Did you mean this?\n\tlist"},
		{[]string{"tunnel", "help", "lst"}, "", `unknown command "lst" for "dnstm tunnel"`},
		{[]string{"tunnel", "help", "list", "x"}, "", `unexpected argument "x"`},
		{[]string{"tunnel", "lst", "--help"}, "", ""},
		{[]string{"tunnel", "list"}, "dnstm tunnel list", ""},
		{[]string{"tunnel", "list", "extra"}, "", `unexpected argument "extra"`},
		{[]string{"tunnel", "status", "-t", "slip1"}, "dnstm tunnel status", ""},
		{[]string{"tunnel", "status", "slip1"}, "", `unexpected argument "slip1" for "dnstm tunnel status"`},
		{[]string{"tunnel", "add", "mytag", "--transport", "dnstt"}, "", "--tag/-t"},
		{[]string{"config", "validate", "c.json"}, "dnstm config validate", ""},
		{[]string{"config", "validate", "c.json", "d.json"}, "", `unexpected argument "d.json"`},
		{[]string{"config", "load"}, "dnstm config load", ""}, // the handler reports the missing file
		{[]string{"config", "export", "-o", "out.json"}, "dnstm config export", ""},
		{[]string{"router", "mode", "multi"}, "dnstm router mode", ""},
		{[]string{"router", "mode", "multi", "x"}, "", `unexpected argument "x"`},
		{[]string{"install", "now"}, "", `unexpected argument "now"`},
		{[]string{"update", "--force", "true"}, "", `unexpected argument "true"`},
		{[]string{"ssh-users", "x"}, "", `unexpected argument "x"`},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			root, ran := testRoot()
			root.SetArgs(tt.args)
			err := root.Execute()
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("unexpected error: %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("error = %v, want one containing %q", err, tt.wantErr)
			}
			if *ran != tt.wantRan {
				t.Errorf("ran %q, want %q", *ran, tt.wantRan)
			}
		})
	}
}

func TestSubmenuHelp(t *testing.T) {
	tests := []struct {
		args []string
		want []string
		not  []string
	}{
		{[]string{"tunnel", "--help"}, []string{"Usage:\n  dnstm tunnel\n  dnstm tunnel [command]"}, []string{"dnstm tunnel [flags]"}},
		{[]string{"tunnel"}, []string{"dnstm tunnel [command]", "Available Commands:"}, nil},
		{[]string{"tunnel", "help", "list"}, []string{"dnstm tunnel list [flags]", "-h, --help"}, []string{"Available Commands:"}},
		{[]string{"tunnel", "help", "status"}, []string{"-t, --tag", "-h, --help"}, nil},
		{[]string{"tunnel", "help", "help"}, []string{"dnstm tunnel [command]"}, nil},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			root, _ := testRoot()
			var out strings.Builder
			root.SetOut(&out)
			root.SetArgs(tt.args)
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
			for _, w := range tt.want {
				if !strings.Contains(out.String(), w) {
					t.Errorf("help lacks %q:\n%s", w, out.String())
				}
			}
			for _, n := range tt.not {
				if strings.Contains(out.String(), n) {
					t.Errorf("help has %q:\n%s", n, out.String())
				}
			}
		})
	}
}

func TestCompletion(t *testing.T) {
	tests := []struct {
		args []string
		want string // the completions, then the directive
	}{
		{[]string{"tunnel", "list", ""}, ":4"},
		{[]string{"tunnel", "status", "-t", "x", ""}, ":4"},
		{[]string{"config", "load", ""}, ":0"},
		{[]string{"config", "load", "c.json", ""}, ":4"},
		{[]string{"router", "mode", ""}, "single\nmulti\n:4"},
		{[]string{"router", "mode", "multi", ""}, ":4"},
		{[]string{"tunnel", "help", ""}, "add\n"},
		{[]string{"config", "export", "-o", ""}, ":0"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			root, _ := testRoot()
			var out strings.Builder
			root.SetOut(&out)
			root.SetArgs(append([]string{cobra.ShellCompRequestCmd}, tt.args...))
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), tt.want) {
				t.Errorf("completion = %q, want it to contain %q", out.String(), tt.want)
			}
		})
	}
}

func TestPositionalArgs(t *testing.T) {
	for use, want := range map[string][2]int{
		"list":                {0, 0},
		"load <file>":         {1, 1},
		"mode [single|multi]": {0, 1},
		"":                    {0, 0},
	} {
		r, n := positionalArgs(use)
		if r != want[0] || n != want[1] {
			t.Errorf("positionalArgs(%q) = %d, %d, want %d, %d", use, r, n, want[0], want[1])
		}
	}
}
