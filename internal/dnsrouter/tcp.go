package dnsrouter

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// Resolvers ask over TCP when an answer over UDP is late or truncated, and
// some (Knot Resolver) give a server up for an hour or more if it does not
// answer there either.
const (
	// maxStreams is the most connections from resolvers at once.
	maxStreams = 512

	// streamIdleTimeout closes a connection without a query for this long.
	streamIdleTimeout = 30 * time.Second

	// streamWriteTimeout closes a connection whose other end does not read.
	streamWriteTimeout = 10 * time.Second

	// streamQueue is the most answers waiting to be sent on a connection.
	// More are lost, as they would be over UDP.
	streamQueue = 128

	// upstreamTimeout is how long connecting and writing to a tunnel on this
	// host may take.
	upstreamTimeout = 2 * time.Second

	// tcpUDPSize is the answer size announced to a backend that is asked
	// over UDP for a query that came over TCP, where the resolver's own
	// limit does not count.
	tcpUDPSize = MaxPacketSize
)

// stream is a TCP connection from a resolver. It carries many queries at
// once, for any tunnel, and their answers in any order. The connection stays
// open when a tunnel restarts.
type stream struct {
	conn      net.Conn
	accepted  time.Duration // since the router's epoch
	lastQuery atomic.Int64  // since the router's epoch; 0 before the first
	answers   chan []byte   // with their length prefix
	done      chan struct{}

	mu        sync.Mutex
	closed    bool
	upstreams map[*backend]net.Conn // connections to tunnels that speak TCP
}

func (s *stream) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	close(s.done)
	s.conn.Close()
	for _, up := range s.upstreams {
		up.Close()
	}
}

// send queues an answer, given with its length prefix. It never blocks, so
// one slow resolver does not hold up the others. It reports whether there
// was room.
func (s *stream) send(answer []byte) bool {
	select {
	case s.answers <- answer:
		return true
	default:
		return false
	}
}

// serveTCP accepts connections from resolvers.
func (r *Router) serveTCP() {
	defer r.wg.Done()
	for {
		conn, err := r.tcp.Accept()
		if err != nil {
			if r.stopping() {
				return
			}
			r.logs.Printf("accept", "[dnsrouter] TCP accept error: %v", err)
			select { // such as too many open files: do not spin
			case <-r.done:
			case <-time.After(100 * time.Millisecond):
			}
			continue
		}
		s := &stream{
			conn:      conn,
			accepted:  time.Since(r.epoch),
			answers:   make(chan []byte, streamQueue),
			done:      make(chan struct{}),
			upstreams: make(map[*backend]net.Conn),
		}
		if !r.addStream(s) {
			conn.Close()
			return
		}
		r.wg.Add(2)
		go r.readStream(s)
		go r.writeStream(s)
	}
}

// addStream registers s, or returns false if the router is stopping. At
// maxStreams it closes another one first: one that never sent a query for a
// tunnel, else the one whose last query is the oldest.
func (r *Router) addStream(s *stream) bool {
	r.streamsMu.Lock()
	defer r.streamsMu.Unlock()
	if r.stopping() {
		return false
	}
	if len(r.streams) >= maxStreams {
		var victim *stream
		for other := range r.streams {
			if victim == nil || other.idler(victim) {
				victim = other
			}
		}
		victim.close()
		delete(r.streams, victim)
		r.logs.Printf("streams", "[dnsrouter] %d TCP connections open; closing an idle one", maxStreams)
	}
	r.streams[s] = struct{}{}
	return true
}

func (s *stream) idler(other *stream) bool {
	a, b := s.lastQuery.Load(), other.lastQuery.Load()
	if a == b {
		return s.accepted < other.accepted
	}
	return a < b
}

func (r *Router) dropStream(s *stream) {
	s.close()
	r.streamsMu.Lock()
	delete(r.streams, s)
	r.streamsMu.Unlock()
}

func (r *Router) closeStreams() {
	r.streamsMu.Lock()
	defer r.streamsMu.Unlock()
	for s := range r.streams {
		s.close()
	}
}

// readStream reads a resolver's queries and forwards them.
func (r *Router) readStream(s *stream) {
	defer r.wg.Done()
	defer r.dropStream(s)
	in := bufio.NewReaderSize(s.conn, 2+MaxPacketSize)
	buf := make([]byte, 2+MaxPacketSize)
	for {
		s.conn.SetReadDeadline(time.Now().Add(streamIdleTimeout))
		if _, err := io.ReadFull(in, buf[:2]); err != nil {
			return
		}
		n := int(binary.BigEndian.Uint16(buf))
		if n > MaxPacketSize {
			r.errorsTotal.Add(1)
			r.logs.Printf("parse", "[dnsrouter] Closing a TCP connection: query of %d bytes", n)
			return
		}
		if _, err := io.ReadFull(in, buf[2:2+n]); err != nil {
			return
		}
		r.queriesTotal.Add(1)
		b, question := r.route(buf[2 : 2+n])
		if b == nil {
			continue
		}
		s.lastQuery.Store(int64(time.Since(r.epoch)))
		if b.tcp && r.passOn(s, b, buf[:2+n]) {
			continue
		}
		raiseUDPSize(buf[2 : 2+n])
		r.ask(b, buf[2:2+n], pendingQuery{stream: s, question: question})
	}
}

// writeStream sends the answers. What waits is sent together.
func (r *Router) writeStream(s *stream) {
	defer r.wg.Done()
	defer s.close()
	out := bufio.NewWriterSize(s.conn, 2+MaxPacketSize)
	for {
		select {
		case <-s.done:
			return
		case answer := <-s.answers:
			s.conn.SetWriteDeadline(time.Now().Add(streamWriteTimeout))
			_, err := out.Write(answer)
			for more := true; more && err == nil; {
				select {
				case answer = <-s.answers:
					_, err = out.Write(answer)
				default:
					more = false
				}
			}
			if err != nil || out.Flush() != nil {
				return
			}
		}
	}
}

// answer sends an answer, given with its length prefix, to the resolver.
func (r *Router) answer(s *stream, answer []byte) {
	if !s.send(answer) {
		r.errorsTotal.Add(1)
		r.logs.Printf("slow", "[dnsrouter] A resolver reads its answers over TCP too slowly; dropping some")
	}
}

// passOn sends a query, given with its length prefix, to a tunnel over TCP.
// It returns false if the tunnel does not accept TCP: it is down, or an older
// version. Each resolver's connection has its own to the tunnel, as the
// tunnel learns from its queries whether TCP reaches it.
func (r *Router) passOn(s *stream, b *backend, query []byte) bool {
	s.mu.Lock()
	up := s.upstreams[b]
	s.mu.Unlock()
	if up != nil && writeUpstream(up, query) {
		return true
	}
	// None yet, or the tunnel closed it: it was idle, or the tunnel restarted.
	up, err := net.DialTimeout("tcp", b.addr, upstreamTimeout)
	if err != nil {
		return false
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		up.Close()
		return true
	}
	if old := s.upstreams[b]; old != nil {
		old.Close()
	}
	s.upstreams[b] = up
	s.mu.Unlock()
	r.wg.Add(1)
	go r.readUpstream(s, b, up)
	return writeUpstream(up, query)
}

func writeUpstream(up net.Conn, query []byte) bool {
	up.SetWriteDeadline(time.Now().Add(upstreamTimeout))
	_, err := up.Write(query)
	return err == nil
}

// readUpstream relays a tunnel's answers to the resolver until either end
// closes.
func (r *Router) readUpstream(s *stream, b *backend, up net.Conn) {
	defer r.wg.Done()
	defer func() {
		up.Close()
		s.mu.Lock()
		if s.upstreams[b] == up {
			delete(s.upstreams, b)
		}
		s.mu.Unlock()
	}()
	in := bufio.NewReaderSize(up, 2+MaxPacketSize)
	for {
		size, err := in.Peek(2)
		if err != nil {
			return
		}
		answer := make([]byte, 2+int(binary.BigEndian.Uint16(size)))
		if _, err := io.ReadFull(in, answer); err != nil {
			return
		}
		r.answer(s, answer)
	}
}

// raiseUDPSize sets the answer size that a query announces to at least
// tcpUDPSize. A query without EDNS stays as it is.
func raiseUDPSize(query []byte) {
	count := func(i int) int { return int(binary.BigEndian.Uint16(query[i:])) }
	_, end, err := parseName(query, dnsHeaderSize)
	if err != nil || count(4) != 1 {
		return
	}
	end += 4 // type and class
	for range count(6) + count(8) + count(10) {
		_, fixed, err := parseName(query, end)
		if err != nil || fixed+10 > len(query) {
			return
		}
		if count(fixed) == typeOPT {
			if count(fixed+2) < tcpUDPSize {
				binary.BigEndian.PutUint16(query[fixed+2:], tcpUDPSize)
			}
			return
		}
		end = fixed + 10 + count(fixed+8)
	}
}
