package handlers

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/net2share/dnstm/internal/actions"
	"github.com/net2share/dnstm/internal/updater"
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

// --self with --binaries is refused before anything is checked.
func TestHandleUpdate_SelfAndBinaries(t *testing.T) {
	ctx := &actions.Context{
		Values: map[string]interface{}{"self": true, "binaries": true},
		Output: NewTUIOutput(),
	}
	err := HandleUpdate(ctx)
	if err == nil || !strings.Contains(err.Error(), "cannot be used together") {
		t.Fatalf("got %v", err)
	}
}

func TestUpdateSummaryNamesRestarts(t *testing.T) {
	report := &updater.UpdateReport{BinaryUpdates: []updater.BinaryUpdate{
		{Binary: "one", CurrentVersion: "v1", LatestVersion: "v2", AffectedServices: []string{"dnstm-a", "dnstm-b"}},
		{Binary: "two", LatestVersion: "v2", AffectedServices: []string{"dnstm-b"}},
	}}
	if got, want := formatUpdateSummary(report), "for a moment: a, b"; !strings.HasSuffix(got, want) {
		t.Errorf("got %q, want %q at the end", got, want)
	}
	report.BinaryUpdates = []updater.BinaryUpdate{{Binary: "one", CurrentVersion: "v1", LatestVersion: "v2"}}
	if got := formatUpdateSummary(report); got != "one: v1 → v2" {
		t.Errorf("without a restart: %q", got)
	}
	report.BinaryUpdates[0].Undone = true
	out := &updateOutput{}
	displayUpdateReport(&actions.Context{Output: out}, report)
	for _, got := range []string{formatUpdateSummary(report), strings.Join(out.lines, "\n")} {
		if !strings.Contains(got, "tried before: a tunnel did not work with v2") {
			t.Errorf("tried in vain: %q", got)
		}
	}
	report.DnstmUpdate = &updater.VersionInfo{Current: "v1", Latest: "v2"}
	if got := formatUpdateSummary(report); !strings.Contains(got, "Clients of any tunnel") {
		t.Errorf("an update of dnstm: %q", got)
	}
}

type updateOutput struct{ installOutput }

func (o *updateOutput) Info(msg string) { o.lines = append(o.lines, "info: "+msg) }
func (*updateOutput) Println(...any)    {}
