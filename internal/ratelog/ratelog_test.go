package ratelog

import (
	"slices"
	"testing"
	"time"
)

func TestLimitsPerKind(t *testing.T) {
	var lines []string
	l := &Logger{Interval: 50 * time.Millisecond, output: func(s string) { lines = append(lines, s) }}
	for i := 0; i < 5; i++ {
		l.Printf("a", "a %d", i)
	}
	l.Printf("b", "b")
	time.Sleep(60 * time.Millisecond)
	l.Printf("a", "a again")
	want := []string{"a 0", "b", "a again (4 similar since the last report)"}
	if !slices.Equal(lines, want) {
		t.Errorf("lines = %q, want %q", lines, want)
	}
}
