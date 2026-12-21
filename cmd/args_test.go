package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestCommandArgs(t *testing.T) {
	root := &cobra.Command{Use: "dnstm"}
	RegisterActionsWithRoot(root)

	tests := []struct {
		args    []string
		wantErr string
	}{
		{[]string{"tunnel"}, ""},
		{[]string{"tunnel", "help"}, ""},
		{[]string{"tunnel", "lst"}, `unknown command "lst" for "dnstm tunnel"`},
		{[]string{"tunnel", "lst"}, "Did you mean this?\n\tlist"},
		{[]string{"tunnel", "list"}, ""},
		{[]string{"tunnel", "list", "extra"}, `unexpected argument "extra"`},
		{[]string{"tunnel", "add", "mytag"}, "--tag/-t"},
		{[]string{"tunnel", "status", "slip1"}, `unexpected argument "slip1" for "dnstm tunnel status"`},
		{[]string{"config", "validate", "c.json"}, ""},
		{[]string{"config", "validate", "c.json", "d.json"}, `unexpected argument "d.json"`},
		{[]string{"config", "load"}, ""}, // the handler reports the missing file
		{[]string{"router", "mode", "multi"}, ""},
		{[]string{"router", "mode", "multi", "x"}, `unexpected argument "x"`},
		{[]string{"install", "now"}, `unexpected argument "now"`},
		{[]string{"ssh-users", "x"}, `unexpected argument "x"`},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			cmd, rest, err := root.Find(tt.args)
			if err != nil {
				t.Fatal(err)
			}
			err = cmd.ValidateArgs(rest)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("unexpected error: %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("error = %v, want one containing %q", err, tt.wantErr)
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
