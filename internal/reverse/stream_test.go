package reverse

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/net2share/dnstm/internal/socks"
)

func newConnection(from, to net.Conn) *connection {
	return &connection{stream: &stream{to, new(traffic)}, from: &stream{from, new(traffic)}, done: func() {}}
}

func TestReadFrames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := memPipe()
		c := newConnection(a, nil)
		go func() {
			b.Write([]byte{0}) // the header in parts, with a deadline between them
			time.Sleep(2 * time.Second)
			b.Write([]byte{3, 'a', 'b'})
			b.Write([]byte{'c', 0, 1, 'd', 0, 0})
		}()
		buf := make([]byte, 10)
		c.SetReadDeadline(time.Now().Add(time.Second))
		if n, err := c.Read(buf); n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("a part of a header: %d, %v", n, err)
		}
		c.SetReadDeadline(time.Time{})
		if n, err := io.ReadFull(c, buf[:4]); err != nil || string(buf[:4]) != "abcd" {
			t.Errorf("%q, %v", buf[:n], err)
		}
		for range 2 {
			if n, err := c.Read(buf); n != 0 || err != io.EOF {
				t.Errorf("after the end: %d, %v", n, err)
			}
		}

		for _, sent := range [][]byte{nil, {0}, {0, 2, 'a'}} {
			a, b := memPipe()
			b.Write(sent)
			b.Close()
			if _, err := io.ReadAll(newConnection(a, nil)); err != socks.ErrCut {
				t.Errorf("broken after %v: %v", sent, err)
			}
		}
	})
}

// One direction can take another stream than the other.
func TestTwoStreams(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := memPipe()
		c, d := memPipe()
		conn := newConnection(a, c)
		conn.Write([]byte("up"))
		if got := make([]byte, 4); !reads(d, got) || string(got) != "\x00\x02up" {
			t.Errorf("sent %q", got)
		}
		b.Write([]byte("\x00\x04down"))
		if got := make([]byte, 4); !reads(conn, got) || string(got) != "down" {
			t.Errorf("read %q", got)
		}
		conn.SetDeadline(time.Now().Add(time.Second))
		if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("the deadline does not hold for reads: %v", err)
		}
	})
}

// stalling takes some bytes before each deadline, and then none.
type stalling struct {
	net.Conn
	takes []int
	got   []byte
}

func (s *stalling) SetWriteDeadline(time.Time) error { return nil }

func (s *stalling) Write(p []byte) (n int, err error) {
	if len(s.takes) > 0 {
		n, s.takes = min(s.takes[0], len(p)), s.takes[1:]
	}
	s.got = append(s.got, p[:n]...)
	if n < len(p) {
		err = os.ErrDeadlineExceeded
	}
	return n, err
}

func TestWriteFrames(t *testing.T) {
	data := random(maxFrame + 1000)
	var want []byte
	want = append(append(want, 0xff, 0xff), data[:maxFrame]...)
	want = append(append(want, 1000>>8, 1000&0xff), data[maxFrame:]...)
	want = append(want, 0, 0)
	s := &stalling{takes: []int{1, 1, 100, 5000, maxFrame, 2, 1000, 2, 0}}
	c := newConnection(nil, s)
	if n, err := c.Write(data); n != len(data) || err != nil {
		t.Errorf("%d, %v", n, err)
	}
	if err := c.CloseWrite(); err != nil {
		t.Error(err)
	}
	if !bytes.Equal(s.got, want) {
		t.Errorf("%d bytes, want %d", len(s.got), len(want))
	}
	// Not the error of a deadline, after which the relay would go on.
	if n, err := c.Write(data[:10]); n != 0 || err != socks.ErrCut {
		t.Errorf("nothing taken: %d, %v", n, err)
	}
}

// slow takes a time for each write.
type slow struct {
	net.Conn
	time.Duration
}

func (s slow) SetWriteDeadline(time.Time) error { return nil }
func (s slow) Write(p []byte) (int, error)      { time.Sleep(s.Duration); return len(p), nil }

// A write that had to wait shows that the tunnel takes data. One that did not
// only fills a buffer.
func TestSignsOfLife(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for d, want := range map[time.Duration]bool{0: false, writeWait: true} {
			c := newConnection(nil, slow{nil, d})
			c.Write([]byte("x"))
			if got := !c.heard.get().IsZero(); got != want {
				t.Errorf("a write that takes %v is a sign: %v", d, got)
			}
		}
		a, b := memPipe()
		s := &stream{a, new(traffic)}
		b.Write([]byte("x"))
		if s.Read(make([]byte, 1)); time.Since(s.heard.get()) != 0 {
			t.Error("data is no sign")
		}
	})
}

func random(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}
