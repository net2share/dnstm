package cmd

import (
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// joinBoolValues joins a boolean flag and a following "true" or "false"
// (any case) into one word, so "--force false" means --force=false. pflag
// reads a boolean flag without a value, which would leave "false" as an
// argument. Only the flags of the command the arguments name count, and the
// value of any other flag is passed over, so a value such as "-t true"
// stays a value. Words after "--" and completion requests are left alone.
func joinBoolValues(root *cobra.Command, args []string) []string {
	if len(args) > 0 && (args[0] == cobra.ShellCompRequestCmd || args[0] == cobra.ShellCompNoDescRequestCmd) {
		return args
	}
	cmd, _, err := root.Find(args)
	if err != nil || cmd == nil {
		return args
	}
	return joinBoolValuesFor(cmd, args)
}

// joinBoolValuesFor does what joinBoolValues does, with the flags of cmd.
func joinBoolValuesFor(cmd *cobra.Command, args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		w := args[i]
		if w == "--" {
			return append(out, args[i:]...)
		}
		f, takesNext := flagWord(cmd, w)
		if f != nil && i+1 < len(args) {
			if next := strings.ToLower(args[i+1]); f.Value.Type() == "bool" && (next == "true" || next == "false") {
				out = append(out, w+"="+next)
				i++
				continue
			}
			if takesNext {
				out = append(out, w, args[i+1])
				i++
				continue
			}
		}
		out = append(out, w)
	}
	return out
}

// flagWord returns the flag a word ends with, when a following word may
// belong to it: "--name" or "-x" without "=value", or a group of short
// flags ("-ab") whose last one takes a value. takesNext reports whether
// pflag reads the next word as the flag's value.
func flagWord(cmd *cobra.Command, w string) (f *pflag.Flag, takesNext bool) {
	if strings.Contains(w, "=") || len(w) < 2 || w[0] != '-' {
		return nil, false
	}
	if strings.HasPrefix(w, "--") {
		f = lookupFlag(cmd, w[2:], "")
	} else {
		// In "-abc" each letter is a short flag until one takes a value,
		// which is then the rest of the word or, at its end, the next word.
		for j := 1; j < len(w); j++ {
			if f = lookupFlag(cmd, "", w[j:j+1]); f == nil {
				return nil, false
			}
			if f.NoOptDefVal == "" {
				if j < len(w)-1 {
					return nil, false
				}
				break
			}
		}
		if len(w) > 2 && f.NoOptDefVal != "" {
			return nil, false // only a lone "-f" takes "true" or "false"
		}
	}
	if f == nil {
		return nil, false
	}
	return f, f.NoOptDefVal == ""
}

func lookupFlag(cmd *cobra.Command, name, short string) *pflag.Flag {
	for _, fs := range []*pflag.FlagSet{cmd.Flags(), cmd.InheritedFlags()} {
		if name != "" {
			if f := fs.Lookup(name); f != nil {
				return f
			}
		} else if f := fs.ShorthandLookup(short); f != nil {
			return f
		}
	}
	return nil
}
