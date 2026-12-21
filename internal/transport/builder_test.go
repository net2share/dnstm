package transport

import "testing"

func TestSIP003Options(t *testing.T) {
	got := SIP003Options([][2]string{
		{"domain", "t.example.com"},
		{"cert", `/opt/a;b=c\d.pem`},
	})
	want := `domain=t.example.com;cert=/opt/a\;b\=c\\d.pem`
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
