package reverse

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/net2share/dnstm/internal/socks"
)

func TestDial(t *testing.T) {
	testInside(t, func(t *testing.T, in *insideTest) {
		old, c := in.open(t, 1, helloFirst), in.open(t, 1, helloMore)
		in.check(t, "two streams", "1*")

		d := in.dialHost("a.example")
		wantTarget(t, c, "a.example") // the newer one
		c.Write([]byte{replyYes})
		conn := wantDialed(t, d)
		c.Write([]byte{0, 2, 'h', 'i'})
		if b := make([]byte, 2); !reads(conn, b) || string(b) != "hi" {
			t.Errorf("got %q", b)
		}
		conn.Close()
		if !closed(c) {
			t.Error("a connection that has ended still has its stream")
		}

		d = in.dialHost("b.example")
		wantTarget(t, old, "b.example")
		old.Write([]byte{5})
		var code socks.ReplyError
		if err := (<-d).err; !errors.As(err, &code) || code != 5 {
			t.Errorf("refused: %v", err)
		}
		in.check(t, "no stream is left", "")

		// Waiting for a stream.
		d = in.dialHost("c.example")
		time.Sleep(noStream - time.Second)
		c = in.open(t, 1, helloFirst)
		wantTarget(t, c, "c.example")
		in.check(t, "it came in time", "1*")
		if d := <-d; d.err != context.DeadlineExceeded || d.took != DialTimeout || !closed(c) {
			t.Errorf("no answer: %v after %v, want the stream closed and %v", d.err, d.took, context.DeadlineExceeded)
		}
		in.check(t, "and is gone", "")
		if d := <-in.dialHost("d.example"); d.err != errNoOutside || d.took != noStream {
			t.Errorf("without a stream: %v after %v", d.err, d.took)
		}
		in.check(t, "no stream came", "none")
	})
}

func TestDialRefusesNonsense(t *testing.T) {
	for _, host := range []string{"", string(bytes.Repeat([]byte("a"), 256))} {
		if _, err := new(Inside).Dial(t.Context(), host, "80"); err == nil {
			t.Errorf("host of %d bytes accepted", len(host))
		}
	}
}

// A stream that breaks before the answer costs a connection nothing.
func TestDialTriesAgain(t *testing.T) {
	testInside(t, func(t *testing.T, in *insideTest) {
		second, first := in.open(t, 1, helloFirst), in.open(t, 1, helloMore)
		d := in.dialHost("a.example")
		wantTarget(t, first, "a.example")
		first.Close()
		wantTarget(t, second, "a.example")
		second.Write([]byte{replyYes})
		wantDialed(t, d).Close()
	})
}

func TestAnswerWithoutQuestion(t *testing.T) {
	testInside(t, func(t *testing.T, in *insideTest) {
		in.open(t, 1, helloFirst).Write([]byte{replyYes})
		in.check(t, "an answer to nothing", "1*", "")
	})
}
