// Package reverse gives a server a way out through a tunnel that is opened
// from outside. The inside server runs a tunnel server and a SOCKS proxy for
// its own programs; the outside server runs a client of that tunnel, and
// connects to the destinations. Several outside servers can do that for one
// inside server: one is the main server, the others stand by.
//
// The outside server opens streams through the tunnel before they are needed.
// In each, integers are big-endian:
//
//	hello, outside → inside: version (1), kind (1 = more, 2 = first: this
//	server has no other stream, so its earlier ones are dead), secret (32),
//	server number (8, new for each start of the program)
//	answer, inside → outside: 0 = refused, or the version to use, which is
//	not higher than the one of the hello
//	request, inside → outside: 0 = are you there, or 1 = connect, and then a
//	connection number (8), where the answer goes (0 = to this stream), length
//	of the host (1), host, port (2)
//	reply, outside → inside: 0 = yes or connected, 1 to 8 = a SOCKS reply
//	code, 254 = no reply yet, but still there, 255 = goodbye: this server ends
//	after "connected", both ways: frames of a length (2) and as many bytes. A
//	length of 0 is the end of that direction.
//
// Reserved for a second tunnel in the other direction, and refused by this
// version: version 2 and kind 3 in the hello, the requests 2 (an answer on
// another stream than its request) and 3, and 1 for where the answer goes.
//
// After "are you there", the stream waits for the next request. 254 and 255
// need no request, and 255 is for all streams of the server.
//
// The tunnel encrypts the streams and proves to the outside server that it
// reaches the right one; the secret proves the opposite. The tunnel ends both
// directions of a stream at once, and in the same way if it breaks. Frames let
// one direction end first, and tell the end of the data from a cut.
//
// What programs inside download travels outside → inside, in the names of DNS
// queries. That is the slow direction, so the protocol is short there.
package reverse

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"sync/atomic"
	"time"

	"github.com/net2share/dnstm/internal/socks"
)

const (
	// SecretSize is the length of the secret in bytes.
	SecretSize = 32

	version   = 1
	helloMore = 1
	// helloFirst is the kind of a server's first stream.
	helloFirst = 2
	helloSize  = 1 + 1 + SecretSize + 8

	refused = 0

	askThere     = 0
	askConnect   = 1
	onThisStream = 0

	replyYes     = 0
	replyAlive   = 254
	replyGoodbye = 255
)

const (
	maxFrame = 1<<16 - 1
	// writeStall ends a stream that takes no data for this long, as the
	// SOCKS proxy does.
	writeStall = 10 * time.Minute
	// writeWait is how long a write takes at least if it had to wait for the
	// tunnel to take earlier data.
	writeWait = 100 * time.Millisecond
)

// moment is the time of the last of many events.
type moment struct{ at atomic.Pointer[time.Time] }

func (m *moment) set() {
	now := time.Now()
	m.at.Store(&now)
}

func (m *moment) get() time.Time {
	if t := m.at.Load(); t != nil {
		return *t
	}
	return time.Time{}
}

// traffic is what all streams from or to one server have in common.
type traffic struct {
	heard moment // the last sign of life from it
	sent  moment // when something was last sent to it
}

// stream is one through the tunnel.
type stream struct {
	net.Conn
	*traffic
}

func (s *stream) Read(p []byte) (int, error) {
	n, err := s.Conn.Read(p)
	if n > 0 {
		s.heard.set()
	}
	return n, err
}

func (s *stream) Write(p []byte) (int, error) {
	s.sent.set()
	return s.Conn.Write(p)
}

func (s *stream) readByte() (byte, error) {
	var b [1]byte
	_, err := io.ReadFull(s, b[:])
	return b[0], err
}

// goodbye tells the other server that this one ends, and waits until it has
// closed the stream.
func (s *stream) goodbye() {
	s.Write([]byte{replyGoodbye})
	io.Copy(io.Discard, s.Conn)
}

// connection is one program's connection to one destination. It reads from
// one stream and writes to another, or to the same one.
type connection struct {
	*stream // to write
	from    *stream
	done    func()

	header  [2]byte
	got     int // bytes of the header
	left    int // bytes of the frame
	readEOF bool
}

// Read returns io.EOF once the other side has sent everything, and
// socks.ErrCut if the stream broke before.
func (c *connection) Read(p []byte) (int, error) {
	for c.left == 0 {
		if c.readEOF {
			return 0, io.EOF
		}
		// The header may come in parts, with a deadline in between.
		n, err := c.from.Read(c.header[c.got:])
		if c.got += n; c.got == len(c.header) {
			c.got, c.left = 0, int(binary.BigEndian.Uint16(c.header[:]))
			c.readEOF = c.left == 0
		} else if err != nil {
			return 0, cut(err)
		}
	}
	n, err := c.from.Read(p[:min(len(p), c.left)])
	c.left -= n
	if err != nil {
		err = cut(err)
	}
	return n, err
}

func cut(err error) error {
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return err
	}
	return socks.ErrCut
}

// Write sends p in frames. After an error, which can come in the middle of a
// frame, the stream is of no use.
func (c *connection) Write(p []byte) (n int, err error) {
	for n < len(p) {
		part := p[n:min(len(p), n+maxFrame)]
		if err := c.writeFrame(part); err != nil {
			return n, err
		}
		n += len(part)
	}
	return n, nil
}

// writeFrame goes on after a deadline as long as the stream takes data: the
// other side needs whole frames.
func (c *connection) writeFrame(p []byte) error {
	var header [2]byte
	binary.BigEndian.PutUint16(header[:], uint16(len(p)))
	buffers := net.Buffers{header[:], p}
	begin := time.Now()
	c.sent.set()
	for {
		c.SetWriteDeadline(time.Now().Add(writeStall))
		n, err := buffers.WriteTo(c.Conn)
		// The buffers were full, and the other server has made room.
		if n > 0 && time.Since(begin) >= writeWait {
			c.heard.set()
		}
		if err == nil {
			return nil
		}
		if n == 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
			return socks.ErrCut
		}
	}
}

// CloseWrite tells the other side that nothing more comes.
func (c *connection) CloseWrite() error {
	return c.writeFrame(nil)
}

func (c *connection) SetReadDeadline(t time.Time) error { return c.from.SetReadDeadline(t) }

func (c *connection) SetDeadline(t time.Time) error {
	return errors.Join(c.SetReadDeadline(t), c.SetWriteDeadline(t))
}

func (c *connection) Close() error {
	c.done()
	return nil
}
