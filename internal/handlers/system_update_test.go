package handlers

import (
	"io"
	"strings"
	"testing"
	"time"
)

// A line longer than any buffer must neither stop the stream nor leave the
// writer blocked on a full pipe.
func TestStreamLinesLongLine(t *testing.T) {
	r, w := io.Pipe()
	long := strings.Repeat("x", 1<<20)
	go func() {
		io.WriteString(w, "first\r\n"+long+"\n\nlast")
		w.Close()
	}()
	var got []string
	done := make(chan struct{})
	go func() {
		streamLines(r, func(l string) { got = append(got, l) })
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("streamLines did not finish")
	}
	if len(got) != 3 || got[0] != "first" || got[1] != long || got[2] != "last" {
		t.Errorf("got %d lines, want first, the long one, last", len(got))
	}
}
