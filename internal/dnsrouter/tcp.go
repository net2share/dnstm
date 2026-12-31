package dnsrouter

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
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

	// maxUpstreams is the most connections to tunnels at once: each of those
	// from resolvers can have one to every tunnel.
	maxUpstreams = 1024

	// streamIdleTimeout closes a connection without a query for this long.
	streamIdleTimeout = 30 * time.Second

	// streamWriteTimeout closes a connection whose other end does not read,
	// or takes less than about 8 KB/s.
	streamWriteTimeout = 10 * time.Second

	// streamSendBuffer is what the kernel may hold of a connection's answers.
	// It reports room only once a third is free, which with its larger
	// default takes a slow path longer than streamWriteTimeout.
	streamSendBuffer = 128 << 10

	// streamQueue is the most answers waiting to be sent on a connection.
	// More are lost, as they would be over UDP.
	streamQueue = 128

	// upstreamTimeout is how long connecting and writing to a tunnel on this
	// host may take.
	upstreamTimeout = 2 * time.Second

	// tcpRetryDelay is how long a tunnel that did not accept TCP is asked
	// over UDP before TCP is tried again.
	tcpRetryDelay = time.Second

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
	from      netip.Prefix  // the resolver: its address, or its /64
	accepted  time.Duration // since the router's epoch
	lastQuery atomic.Int64  // since the router's epoch; 0 before the first
	done      chan struct{}

	mu        sync.Mutex
	closed    bool
	answers   chan []byte           // with their length prefix; nil once closed
	upstreams map[*backend]net.Conn // connections to tunnels that speak TCP
}

func (s *stream) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	// Queries still pending refer to s: let go of what is large.
	s.answers = nil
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
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return true
	}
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
		if c, ok := conn.(*net.TCPConn); ok {
			c.SetWriteBuffer(streamSendBuffer)
		}
		answers := make(chan []byte, streamQueue)
		s := &stream{
			conn:      conn,
			from:      resolverOf(conn.RemoteAddr()),
			accepted:  time.Since(r.epoch),
			answers:   answers,
			done:      make(chan struct{}),
			upstreams: make(map[*backend]net.Conn),
		}
		if !r.addStream(s) {
			conn.Close()
			return
		}
		r.wg.Add(2)
		go r.readStream(s)
		go r.writeStream(s, answers)
	}
}

// resolverOf returns what counts as one resolver: an IPv4 address or an IPv6
// /64.
func resolverOf(addr net.Addr) netip.Prefix {
	return prefixOf(addr, 32, 64)
}

// prefixOf returns the network of a resolver, of bits4 for IPv4 or bits6 for
// IPv6.
func prefixOf(addr net.Addr, bits4, bits6 int) netip.Prefix {
	a, ok := addr.(interface{ AddrPort() netip.AddrPort })
	if !ok {
		return netip.Prefix{}
	}
	ip, bits := a.AddrPort().Addr().Unmap().WithZone(""), bits6
	if ip.Is4() {
		bits = bits4
	}
	prefix, _ := ip.Prefix(bits)
	return prefix
}

// addStream registers s, or returns false if the router is stopping. At
// maxStreams it closes another one first, from the resolver that has the
// most, so that no single one can push the others out: one that never sent a
// query for a tunnel, else the one whose last query is the oldest.
func (r *Router) addStream(s *stream) bool {
	r.streamsMu.Lock()
	defer r.streamsMu.Unlock()
	if r.stopping() {
		return false
	}
	if len(r.streams) >= maxStreams {
		var victim *stream
		for other := range r.streams {
			switch {
			case victim == nil,
				r.streamsFrom[other.from] > r.streamsFrom[victim.from],
				r.streamsFrom[other.from] == r.streamsFrom[victim.from] && other.idler(victim):
				victim = other
			}
		}
		victim.close()
		r.forgetStream(victim)
		r.logs.Printf("streams", "[dnsrouter] %d TCP connections open; closing an idle one", maxStreams)
	}
	r.streams[s] = struct{}{}
	r.streamsFrom[s.from]++
	return true
}

// forgetStream takes s off the list. The caller holds streamsMu.
func (r *Router) forgetStream(s *stream) {
	if _, ok := r.streams[s]; !ok {
		return
	}
	delete(r.streams, s)
	if r.streamsFrom[s.from]--; r.streamsFrom[s.from] == 0 {
		delete(r.streamsFrom, s.from)
	}
}

// sendOwn queues an answer of the router itself, given with its length prefix.
// It waits for room, and so holds up only the resolver that asks.
func (s *stream) sendOwn(answer []byte) {
	s.mu.Lock()
	answers := s.answers
	s.mu.Unlock()
	select {
	case answers <- answer:
	case <-s.done:
	}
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
	r.forgetStream(s)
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
		s.conn.SetReadDeadline(time.Now().Add(r.streamIdle))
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
		b, question, own := r.route(buf[2 : 2+n])
		if own != drop {
			if a := own.to(buf[2 : 2+n]); a != nil {
				s.sendOwn(append(binary.BigEndian.AppendUint16(make([]byte, 0, 2+len(a)), uint16(len(a))), a...))
			}
		}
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

// deadlineWriter gives each write to a connection its own deadline, so that
// a long burst of answers does not run into it.
type deadlineWriter struct {
	conn    net.Conn
	timeout time.Duration
}

func (w deadlineWriter) Write(p []byte) (int, error) {
	w.conn.SetWriteDeadline(time.Now().Add(w.timeout))
	return w.conn.Write(p)
}

// writeStream sends the answers. What waits is sent together.
func (r *Router) writeStream(s *stream, answers <-chan []byte) {
	defer r.wg.Done()
	defer s.close()
	out := bufio.NewWriterSize(deadlineWriter{s.conn, r.streamWrite}, 2+MaxPacketSize)
	for {
		select {
		case <-s.done:
			return
		case answer := <-answers:
			_, err := out.Write(answer)
			for more := true; more && err == nil; {
				select {
				case answer = <-answers:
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
	from := r.sourceFor(b, s.conn.RemoteAddr()) // also if up is there: the address stays in use
	if up != nil {
		if (b.sources == nil || resolverOf(up.LocalAddr()).Addr() == from) && writeUpstream(up, query) {
			return true
		}
		up.Close() // it is from another address, which may not work any more, or got half of the query
	}
	if time.Since(r.epoch) < time.Duration(b.tcpAfter.Load()) {
		return false
	}
	if r.upstreams.Add(1) > r.maxUpstreams {
		r.closeBusiest()
	}
	// None yet, or the tunnel closed it: it was idle, or the tunnel restarted.
	up, err := dialFrom(from, b.addr, upstreamTimeout)
	if err != nil {
		r.upstreams.Add(-1)
		b.tcpAfter.Store(int64(time.Since(r.epoch) + tcpRetryDelay))
		return false
	}
	b.closedSince.Store(0)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		up.Close()
		r.upstreams.Add(-1)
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

// closeBusiest closes a connection of the resolver that has the most
// connections to tunnels, so that a single one cannot take TCP away from the
// others: some need it, as their answers over UDP are cut.
func (r *Router) closeBusiest() {
	r.streamsMu.Lock()
	defer r.streamsMu.Unlock()
	from, of, total := make(map[netip.Prefix]int), make(map[*stream]int), 0
	for s := range r.streams {
		s.mu.Lock()
		n := len(s.upstreams)
		s.mu.Unlock()
		of[s] = n
		from[s.from] += n
		total += n
	}
	if int64(total) < r.maxUpstreams {
		return // enough of them are ending already
	}
	var victim *stream
	for s := range r.streams {
		if victim == nil || from[s.from] > from[victim.from] || s.from == victim.from && of[s] > of[victim] {
			victim = s
		}
	}
	victim.close()
	r.forgetStream(victim)
	r.logs.Printf("upstreams", "[dnsrouter] %d TCP connections to tunnels open; closing some of the resolver with the most", total)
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
		r.upstreams.Add(-1)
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
	if i := findOPT(query); i >= 0 && binary.BigEndian.Uint16(query[i+2:]) < tcpUDPSize {
		binary.BigEndian.PutUint16(query[i+2:], tcpUDPSize)
	}
}

// findOPT returns where the fields of a query's OPT record start (type, size
// and so on), or -1 if there is none.
func findOPT(query []byte) int {
	count := func(i int) int { return int(binary.BigEndian.Uint16(query[i:])) }
	_, end, err := parseName(query, dnsHeaderSize)
	if err != nil || count(4) != 1 {
		return -1
	}
	end += 4 // type and class
	for range count(6) + count(8) + count(10) {
		_, fixed, err := parseName(query, end)
		if err != nil || fixed+10 > len(query) {
			return -1
		}
		if count(fixed) == typeOPT {
			return fixed
		}
		end = fixed + 10 + count(fixed+8)
	}
	return -1
}
