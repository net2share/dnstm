package ratelog

import (
	"slices"
	"sync"
	"testing"
	"testing/synctest"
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

// The log always ends with the present state, also after very many changes.
func TestChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var logged []string
		l := &Logger{output: func(s string) { mu.Lock(); logged = append(logged, s); mu.Unlock() }}
		since := func() []string { mu.Lock(); defer mu.Unlock(); lines := logged; logged = nil; return lines }
		for i := range maxChanges {
			l.Change("state %d", i)
		}
		if lines := since(); len(lines) != maxChanges || lines[1] != "state 1" {
			t.Errorf("a few changes: %q", lines)
		}
		for i := range 1000 {
			l.Change("many %d", i)
		}
		if lines := since(); lines != nil {
			t.Errorf("many: %q", lines)
		}
		time.Sleep(DefaultInterval)
		synctest.Wait()
		if lines := since(); !slices.Equal(lines, []string{"many 999 (after 1020 changes in a short time)"}) {
			t.Errorf("the last: %q", lines)
		}
		l.Change("later")
		time.Sleep(time.Hour)
		if lines := since(); !slices.Equal(lines, []string{"later"}) {
			t.Errorf("later: %q", lines)
		}
	})
}
