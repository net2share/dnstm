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

// Logger is a rate-limited logger. The zero value is ready to use.
type Logger struct {
	Interval time.Duration
	// output is where lines go; nil means the standard logger.
	output func(string)

	mu         sync.Mutex
	last       map[string]time.Time
	suppressed map[string]int
}

// Printf logs the message unless one of the same kind was logged less than
// Interval ago, in which case it is counted and reported with the next one.
func (l *Logger) Printf(kind, format string, args ...any) {
	interval := l.Interval
	if interval <= 0 {
		interval = DefaultInterval
	}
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
	if l.output != nil {
		l.output(msg)
	} else {
		log.Print(msg)
	}
}
