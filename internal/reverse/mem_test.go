package reverse

import (
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"time"
)

// memConn is a connection in memory that works with the clock of synctest,
// which also finds goroutines that are left. As with a socket, a write waits
// for the reader only if the buffer is full, and closing ends both.
type memConn struct {
	net.Conn     // nil: not for addresses
	in           <-chan []byte
	out          chan<- []byte
	mine, theirs chan struct{} // closed when this or the other end is
	close        func()

	rest []byte

	mu       sync.Mutex
	deadline time.Time
	moved    chan struct{} // closed when the deadline changes
}

func memPipe() (a, b *memConn) { return memPipeOf(1000) }

// memPipeOf returns two ends with a buffer for n writes.
func memPipeOf(n int) (a, b *memConn) {
	ab, ba := make(chan []byte, n), make(chan []byte, n)
	aEnd, bEnd := make(chan struct{}), make(chan struct{})
	return &memConn{in: ba, out: ab, mine: aEnd, theirs: bEnd, close: sync.OnceFunc(func() { close(aEnd) })},
		&memConn{in: ab, out: ba, mine: bEnd, theirs: aEnd, close: sync.OnceFunc(func() { close(bEnd) })}
}

func (c *memConn) Read(p []byte) (n int, err error) {
	for len(c.rest) == 0 {
		c.mu.Lock()
		deadline := c.deadline
		if c.moved == nil {
			c.moved = make(chan struct{})
		}
		moved := c.moved
		c.mu.Unlock()
		var late <-chan time.Time
		if !deadline.IsZero() {
			late = time.After(time.Until(deadline))
		}
		select {
		case <-c.mine:
			return 0, net.ErrClosed
		default:
		}
		select {
		case c.rest = <-c.in:
		case <-c.mine:
			return 0, net.ErrClosed
		case <-moved:
		case <-late:
			return 0, os.ErrDeadlineExceeded
		case <-c.theirs:
			select {
			case c.rest = <-c.in:
			default:
				return 0, io.EOF
			}
		}
	}
	n = copy(p, c.rest)
	c.rest = c.rest[n:]
	return n, nil
}

func (c *memConn) Write(p []byte) (int, error) {
	select { // of several cases that are ready, select takes any
	case <-c.mine:
		return 0, net.ErrClosed
	case <-c.theirs:
		return 0, io.ErrClosedPipe
	default:
	}
	select {
	case <-c.mine:
		return 0, net.ErrClosed
	case <-c.theirs:
		return 0, io.ErrClosedPipe
	case c.out <- append([]byte(nil), p...):
		return len(p), nil
	}
}

func (c *memConn) Close() error { c.close(); return nil }

func (c *memConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadline = t
	if c.moved != nil {
		close(c.moved)
		c.moved = nil
	}
	return nil
}
func (c *memConn) SetWriteDeadline(time.Time) error { return nil }
func (c *memConn) SetDeadline(t time.Time) error    { return c.SetReadDeadline(t) }

// reads fills b, which may take a long time, but not forever.
func reads(c net.Conn, b []byte) bool {
	c.SetReadDeadline(time.Now().Add(time.Hour))
	defer c.SetReadDeadline(time.Time{})
	_, err := io.ReadFull(c, b)
	return err == nil
}

func wantByte(t *testing.T, c net.Conn, what string, want byte) {
	t.Helper()
	if b := make([]byte, 1); !reads(c, b) || b[0] != want {
		t.Errorf("%s: got %d, want %d", what, b[0], want)
	}
}

// closed reports whether the other side has closed c.
func closed(c net.Conn) bool {
	c.SetReadDeadline(time.Now().Add(time.Millisecond))
	_, err := c.Read(make([]byte, 1))
	c.SetReadDeadline(time.Time{})
	return err == io.EOF
}
