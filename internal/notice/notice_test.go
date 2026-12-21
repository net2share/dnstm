package notice

import "testing"

func TestSetWarner(t *testing.T) {
	var got []string
	restore := SetWarner(func(msg string) { got = append(got, msg) })
	Warnf("port %d", 53)
	restore()
	Warnf("not captured")
	if len(got) != 1 || got[0] != "port 53" {
		t.Fatalf("got %q, want [\"port 53\"]", got)
	}
}
