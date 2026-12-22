package actions

import "testing"

// A -t naming a tunnel or backend must resolve it, or it would match
// exactly again: every tag argument with a picker declares a resolver.
func TestTagArgsResolve(t *testing.T) {
	for _, a := range registry {
		if a.Args != nil && a.Args.Name == "tag" && a.Args.PickerFunc != nil && a.Args.Resolve == nil {
			t.Errorf("%s: its tag argument has a picker but no Resolve", a.ID)
		}
	}
}
