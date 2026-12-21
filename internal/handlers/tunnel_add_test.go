package handlers

import "testing"

func TestIntBetween(t *testing.T) {
	check := intBetween("MTU", 512, 1400)
	for _, v := range []string{"512", "1232", "1400"} {
		if err := check(v); err != nil {
			t.Errorf("%q rejected: %v", v, err)
		}
	}
	for _, v := range []string{"", "511", "1401", "abc", "12.5", " 600"} {
		if err := check(v); err == nil {
			t.Errorf("%q accepted", v)
		} else if want := "MTU must be a number between 512 and 1400"; err.Error() != want {
			t.Errorf("%q: error %q, want %q", v, err, want)
		}
	}
}
