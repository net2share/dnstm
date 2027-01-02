package cmd

import (
	"io"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/spf13/cobra"
)

// testRoot builds the command tree with every handler replaced by one that
// records which command ran.
func testRoot() (*cobra.Command, *string) {
	root := &cobra.Command{Use: "dnstm", SilenceErrors: true, SilenceUsage: true}
	RegisterActionsWithRoot(root)
	root.SetHelpCommand(newHelpCommand())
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
		{[]string{"tunnel", "help", "status", "-t", "x"}, "", ""},
		{[]string{"tunnel", "help", "status", "--bogus"}, "", "unknown flag: --bogus"},
		{[]string{"tunnel", "help", "help", "list"}, "", `unexpected argument "help" for "dnstm tunnel help"`},
		{[]string{"tunnel", "--bogus"}, "", "unknown flag: --bogus"},
		{[]string{"tunnel", "-h"}, "", ""},
		{[]string{"help", "tunnel", "--bogus"}, "", "unknown flag: --bogus"},
		{[]string{"tunnel", "help", "--bogus"}, "", "unknown flag: --bogus"},
		{[]string{"help", "tunnel", "-h", "status"}, "", `unexpected argument "status"`},
		{[]string{"help", "help"}, "", ""},
		{[]string{"help", "tunnel", "help"}, "", ""},
		{[]string{"tunnel", "help", "help", "-h"}, "", ""},
		{[]string{"help", "tunnel", "help", "list"}, "", `unexpected argument "help"`},
		{[]string{"help", "help", "x"}, "", `unexpected argument "x"`},
		{[]string{"help", "update", "--force", "true"}, "", ""},
		{[]string{"tunnel", "help", "remove", "-t", "x", "-f", "false"}, "", ""},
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
		{[]string{"reverse", "join", "dnst://x", "-t", "home"}, "dnstm reverse join", ""},
		{[]string{"reverse", "join", "-"}, "dnstm reverse join", ""},
		{[]string{"reverse", "join"}, "dnstm reverse join", ""}, // the handler reports the missing link
		{[]string{"reverse", "join", "dnst://x", "y"}, "", `unexpected argument "y"`},
		{[]string{"reverse", "add", "r.example.com"}, "", "(give the domain with --domain/-d)"},
		{[]string{"reverse", "ad"}, "", "Did you mean this?\n\tadd"},
		{[]string{"install", "now"}, "", `unexpected argument "now"`},
		{[]string{"update", "--force", "true"}, "dnstm update", ""},
		{[]string{"update", "--force", "yes"}, "", `unexpected argument "yes"`},
		{[]string{"update", "--", "--force", "true"}, "", `unexpected argument "--force"`},
		{[]string{"help", "tunnel", "status"}, "", ""},
		{[]string{"help", "tunnel", "status", "-t", "x"}, "", ""},
		{[]string{"help", "tunnel", "status", "--bogus"}, "", "unknown flag: --bogus"},
		{[]string{"help", "bogus"}, "", `unknown command "bogus" for "dnstm"`},
		{[]string{"help", "tunnel", "lst"}, "", "Did you mean this?\n\tlist"},
		{[]string{"help", "tunnel", "help", "list"}, "", `unexpected argument "help"`},
		{[]string{"help", "tunnel", "list", "x"}, "", `unexpected argument "x"`},
		{[]string{"ssh-users", "x"}, "", `unexpected argument "x"`},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			root, ran := testRoot()
			root.SetArgs(joinBoolValues(root, tt.args))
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

// A boolean flag takes "true" or "false" as its own word; nothing else
// changes, including another flag's value that looks like one.
func TestJoinBoolValues(t *testing.T) {
	tests := []struct{ in, want string }{
		{"update --force true", "update --force=true"},
		{"update --force FALSE --binaries", "update --force=false --binaries"},
		{"update -f false", "update -f=false"},
		{"update --force", "update --force"},
		{"update --force yes", "update --force yes"},
		{"update --force=true", "update --force=true"},
		{"update -- --force true", "update -- --force true"},
		{"tunnel remove -t true -f false", "tunnel remove -t true -f=false"},
		{"tunnel remove -t --force true", "tunnel remove -t --force true"},
		{"tunnel remove -ft x", "tunnel remove -ft x"},
		{"tunnel share -t x --no-cert TRUE --readable false", "tunnel share -t x --no-cert=true --readable=false"},
		{"tunnel status -t x true", "tunnel status -t x true"},
		{"install --force false --mode multi", "install --force=false --mode multi"},
		{"__complete update --force true", "__complete update --force true"},
		{"bogus --force true", "bogus --force true"},
	}
	for _, tt := range tests {
		root, _ := testRoot()
		if got := strings.Join(joinBoolValues(root, strings.Fields(tt.in)), " "); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.in, got, tt.want)
		}
	}

	// The joined value is what the command sees.
	for in, want := range map[string]bool{"update --force true": true, "update --force false": false, "update -f false": false, "update -f": true} {
		root, _ := testRoot()
		var got bool
		upd, _, _ := root.Find([]string{"update"})
		upd.RunE = func(c *cobra.Command, _ []string) error { got, _ = c.Flags().GetBool("force"); return nil }
		root.SetArgs(joinBoolValues(root, strings.Fields(in)))
		if err := root.Execute(); err != nil || got != want {
			t.Errorf("%s: force=%v, err=%v; want %v", in, got, err, want)
		}
	}
}

// The real root uses dnstm's help command, and its help lists --version.
func TestRootHelpCommand(t *testing.T) {
	rootCmd.InitDefaultHelpCmd()
	var help *cobra.Command
	for _, c := range rootCmd.Commands() {
		if c.Name() == "help" {
			help = c
		}
	}
	if help == nil || !help.DisableFlagParsing {
		t.Fatal("the root does not use dnstm's help command")
	}

	root, _ := testRoot()
	var out strings.Builder
	root.SetOut(&out)
	root.Version = "test"
	root.SetArgs([]string{"help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "--version") {
		t.Errorf("dnstm help lacks --version:\n%s", out.String())
	}
}

// The service's command is there, but not shown to users.
// The commands for the domains of a tunnel are one level deeper than the others.
func TestThirdLevel(t *testing.T) {
	root := &cobra.Command{Use: "dnstm"}
	RegisterActionsWithRoot(root)
	for _, name := range []string{"add", "remove"} {
		cmd, rest, err := root.Find([]string{"tunnel", "domain", name, "-t", "a", "-d", "b.example.com"})
		if err != nil || cmd.CommandPath() != "dnstm tunnel domain "+name || len(rest) != 4 || cmd.Flags().ShorthandLookup("t") == nil || cmd.Flags().ShorthandLookup("d") == nil {
			t.Errorf("%s: %v, %q, %v", name, cmd.CommandPath(), rest, err)
		}
		if add := name == "add"; (cmd.Flags().Lookup("first") != nil) != add || (cmd.Flags().Lookup("force") != nil) == add {
			t.Errorf("%s: %s", name, cmd.Flags().FlagUsages())
		}
		tunnel, _, _ := root.Find([]string{"tunnel"})
		if help, err := submenuHelpTarget(tunnel, []string{"help", "domain", name}); err != nil || help != cmd {
			t.Errorf("help for %s: %v, %v", name, help, err)
		}
	}
}

func TestReverseServeCommand(t *testing.T) {
	c, args, err := rootCmd.Find([]string{"reverse", "serve", "home"})
	if err != nil || c != reverseServeCmd || !c.Hidden || len(args) != 1 {
		t.Errorf("got %s %v, %v", c.CommandPath(), args, err)
	}
}

// A second flag must not silently replace the first.
func TestListFlag(t *testing.T) {
	cmd := BuildCobraCommand(actions.Get(actions.ActionReverseJoin))
	if err := cmd.ParseFlags([]string{"--resolver", "8.8.8.8,1.1.1.1", "--resolver", "tls://9.9.9.9"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := cmd.Flags().GetStringSlice("resolver"); strings.Join(got, " ") != "8.8.8.8 1.1.1.1 tls://9.9.9.9" {
		t.Errorf("resolvers %q", got)
	}
}
