// Package ratelog logs each kind of message at most once per interval, so
// a flood of bad or stray traffic cannot flood the journal.
package ratelog

import (
	"fmt"
	"log"
	"sync"
	"time"
)

// DefaultInterval is used when Logger.Interval is zero.
const DefaultInterval = time.Minute

// maxChanges is how many changes of state are logged at once in an interval.
const maxChanges = 20

// Logger is a rate-limited logger. The zero value is ready to use.
type Logger struct {
	Interval time.Duration
	// output is where lines go; nil means the standard logger.
	output func(string)

	mu         sync.Mutex
	last       map[string]time.Time
	suppressed map[string]int

	begin   time.Time // of the interval in which changes are counted
	changes int
	latest  string // the last change that was not logged
}

// Printf logs the message unless one of the same kind was logged less than
// Interval ago, in which case it is counted and reported with the next one.
func (l *Logger) Printf(kind, format string, args ...any) {
	interval := l.interval()
	l.mu.Lock()
	if l.last == nil {
		l.last = make(map[string]time.Time)
		l.suppressed = make(map[string]int)
	}
	now := time.Now()
	if t, ok := l.last[kind]; ok && now.Sub(t) < interval {
		l.suppressed[kind]++
		l.mu.Unlock()
		return
	}
	n := l.suppressed[kind]
	l.suppressed[kind] = 0
	l.last[kind] = now
	l.mu.Unlock()

	msg := fmt.Sprintf(format, args...)
	if n > 0 {
		msg += fmt.Sprintf(" (%d similar since the last report)", n)
	}
	l.print(msg)
}

// Change logs a change of state. Of very many in one interval, it logs only
// the last at its end, so that the log always ends with the present state.
func (l *Logger) Change(format string, args ...any) {
	interval, msg := l.interval(), fmt.Sprintf(format, args...)
	l.mu.Lock()
	defer l.mu.Unlock()
	if now := time.Now(); now.Sub(l.begin) >= interval {
		l.begin, l.changes, l.latest = now, 0, ""
	}
	l.changes++
	if l.changes <= maxChanges {
		l.print(msg)
		return
	}
	if l.latest == "" {
		time.AfterFunc(time.Until(l.begin.Add(interval)), l.printLatest)
	}
	l.latest = msg
}

func (l *Logger) printLatest() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.latest != "" {
		l.print(fmt.Sprintf("%s (after %d changes in a short time)", l.latest, l.changes))
		l.latest = ""
	}
}

func (l *Logger) interval() time.Duration {
	if l.Interval <= 0 {
		return DefaultInterval
	}
	return l.Interval
}

func (l *Logger) print(msg string) {
	if l.output != nil {
		l.output(msg)
	} else {
		log.Print(msg)
	}
}
