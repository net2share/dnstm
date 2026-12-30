package dnsrouter

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// ednsQuery is a query that announces an answer size.
func ednsQuery(id uint16, name string, size uint16) []byte {
	q := query(id, name)
	q[11] = 1 // ARCOUNT
	q = append(q, 0, 0, typeOPT)
	q = binary.BigEndian.AppendUint16(q, size)
	return append(q, 0, 0, 0x80, 0, 0, 0)
}

func framed(msgs ...[]byte) []byte {
	var out []byte
	for _, m := range msgs {
		out = append(binary.BigEndian.AppendUint16(out, uint16(len(m))), m...)
	}
	return out
}

func readFramed(conn net.Conn) ([]byte, error) {
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	return readMessage(conn)
}

func readMessage(conn net.Conn) ([]byte, error) {
	var size [2]byte
	if _, err := io.ReadFull(conn, size[:]); err != nil {
		return nil, err
	}
	msg := make([]byte, binary.BigEndian.Uint16(size[:]))
	_, err := io.ReadFull(conn, msg)
	return msg, err
}

func tcpClient(t *testing.T, r *Router) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", r.tcp.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func askTCP(t *testing.T, c net.Conn, q []byte) []byte {
	t.Helper()
	if _, err := c.Write(framed(q)); err != nil {
		t.Fatal(err)
	}
	answer, err := readFramed(c)
	if err != nil {
		t.Fatalf("no answer: %v", err)
	}
	return answer
}

func wantClosed(t *testing.T, c net.Conn) {
	t.Helper()
	if _, err := readFramed(c); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("read = %v, want a closed connection", err)
	}
}

// tcpBackend answers each query over TCP with its tag appended.
type tcpBackend struct {
	ln    net.Listener
	conns atomic.Int32 // accepted so far
	open  atomic.Int32
}

// startBoth starts a backend that answers over UDP and TCP on one port.
func startBoth(t *testing.T) (*testBackend, *tcpBackend) {
	t.Helper()
	for range 20 {
		udp := startBackend(t, "udp", false)
		if ln, err := net.Listen("tcp", udp.addr()); err == nil {
			return udp, serveTCPBackend(t, ln, "tcp")
		}
	}
	t.Fatal("no port free for UDP and TCP")
	return nil, nil
}

func serveTCPBackend(t *testing.T, ln net.Listener, tag string) *tcpBackend {
	b := &tcpBackend{ln: ln}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			b.conns.Add(1)
			b.open.Add(1)
			go func() {
				defer b.open.Add(-1)
				defer conn.Close()
				for {
					q, err := readMessage(conn)
					if err != nil {
						return
					}
					conn.Write(framed(append(q, tag...)))
					if strings.Contains(string(q), "bye") {
						return
					}
				}
			}()
		}
	}()
	return b
}

// A resolver sends its waiting queries in one burst; a tunnel without TCP is
// asked over UDP and told that a large answer fits.
func TestTCPToUDPBackend(t *testing.T) {
	b := startBackend(t, "udp", false)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: b.addr()}})
	c := tcpClient(t, r)

	var burst []byte
	want := map[uint16]string{}
	for i := range uint16(40) {
		name := fmt.Sprintf("q%d.t.example.com", i)
		want[i+1] = string(ednsQuery(i+1, name, tcpUDPSize)) + "udp"
		burst = append(burst, framed(ednsQuery(i+1, name, 1232))...)
	}
	// The end of the burst comes late, in the middle of a query.
	c.Write(burst[:len(burst)-20])
	time.Sleep(20 * time.Millisecond)
	c.Write(burst[len(burst)-20:])
	for len(want) > 0 {
		answer, err := readFramed(c)
		if err != nil {
			t.Fatalf("%d answers missing: %v", len(want), err)
		}
		id := binary.BigEndian.Uint16(answer)
		if want[id] != string(answer) {
			t.Fatalf("ID %d: got %q, want %q", id, answer, want[id])
		}
		delete(want, id)
	}
	if queries, errs := r.Stats(); queries != 40 || errs != 0 {
		t.Errorf("Stats = %d, %d, want 40, 0", queries, errs)
	}
}

// A tunnel that speaks TCP gets the queries as they are, over a connection
// for each resolver.
func TestTCPToTCPBackend(t *testing.T) {
	udp, tcp := startBoth(t)
	other := startBackend(t, "other", false)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: udp.addr(), TCP: true}, {Domain: "u.example.com", Backend: other.addr()}})

	c1, c2 := tcpClient(t, r), tcpClient(t, r)
	for _, c := range []net.Conn{c1, c2, c1} {
		q := ednsQuery(7, "a.t.example.com", 1232)
		if got := askTCP(t, c, q); string(got) != string(q)+"tcp" {
			t.Errorf("got %q, want the query unchanged and tcp", got)
		}
	}
	if n := tcp.conns.Load(); n != 2 {
		t.Errorf("tunnel saw %d connections, want 2", n)
	}
	// The same connection also carries queries for another tunnel.
	if got := askTCP(t, c1, query(8, "a.u.example.com")); !strings.HasSuffix(string(got), "other") {
		t.Errorf("got %q, want an answer of the other tunnel", got)
	}
	if got := ask(t, client(t, r), 9, "a.t.example.com"); !strings.HasSuffix(string(got), "udp") {
		t.Errorf("got %q, want UDP queries to stay on UDP", got)
	}
}

// The resolver's connection outlives the tunnel's, and queries go over UDP
// while the tunnel does not accept TCP.
func TestTCPTunnelRestart(t *testing.T) {
	udp, tcp := startBoth(t)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: udp.addr(), TCP: true}})
	c := tcpClient(t, r)
	steps := func(name, want string) {
		t.Helper()
		if got := askTCP(t, c, query(1, name+".t.example.com")); !strings.HasSuffix(string(got), want) {
			t.Fatalf("got %q, want an answer over %s", got, want)
		}
	}
	steps("bye", "tcp") // the tunnel closes the connection after this answer
	waitFor(t, "the tunnel's connection to go", func() bool { return upstreams(r) == 0 })
	steps("a", "tcp")
	tcp.ln.Close()
	steps("bye", "tcp")
	waitFor(t, "the tunnel's connection to go", func() bool { return upstreams(r) == 0 })
	steps("b", "udp")
	ln, err := net.Listen("tcp", udp.addr())
	if err != nil {
		t.Skip("the port was taken meanwhile:", err)
	}
	serveTCPBackend(t, ln, "tcp")
	if r.backends[udp.addr()].tcpAfter.Load() == 0 {
		t.Error("every query tries TCP on a tunnel that does not accept it")
	}
	waitFor(t, "queries over TCP again", func() bool {
		return strings.HasSuffix(string(askTCP(t, c, query(1, "c.t.example.com"))), "tcp")
	})
}

// One stranger can open many connections and ask for every tunnel on each. Then
// the router closes theirs, and not those of other resolvers.
func TestUpstreamLimit(t *testing.T) {
	udp, tcp := startBoth(t)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: udp.addr(), TCP: true}}, func(r *Router) { r.maxUpstreams = 4 })
	b := r.backends[udp.addr()]
	add := func(from string) *stream {
		s := addTestStream(t, r, from, 1, 1)
		if !r.passOn(s, b, framed(query(1, "a.t.example.com"))) {
			t.Fatal("the tunnel was not asked over TCP")
		}
		return s
	}
	open := func(s *stream) bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return !s.closed
	}
	other := add("192.0.2.2/32")
	var stranger []*stream
	for range 20 {
		stranger = append(stranger, add("192.0.2.1/32"))
		waitFor(t, "at most 4 connections to the tunnel", func() bool { return r.upstreams.Load() <= 4 })
	}
	late := add("192.0.2.3/32")
	waitFor(t, "at most 4 connections to the tunnel", func() bool { return r.upstreams.Load() <= 4 })
	if !open(other) || !open(late) {
		t.Error("a resolver with one connection lost it")
	}
	left := 0
	for _, s := range stranger {
		if open(s) {
			left++
		}
	}
	if left != 2 {
		t.Errorf("the stranger has %d connections, want 2", left)
	}
	for _, s := range append(stranger, other, late) {
		r.dropStream(s)
	}
	waitFor(t, "the end of all", func() bool { return r.upstreams.Load() == 0 && tcp.open.Load() == 0 })
}

// While those that are too many are ending, no more are closed: a burst would
// end everybody's.
func TestUpstreamLimitInBurst(t *testing.T) {
	udp, _ := startBoth(t)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: udp.addr(), TCP: true}}, func(r *Router) { r.maxUpstreams = 2 })
	s := addTestStream(t, r, "192.0.2.1/32", 1, 1)
	r.upstreams.Add(5) // still counted
	for range 5 {
		r.closeBusiest()
	}
	r.upstreams.Add(-5)
	if s.closed {
		t.Error("a connection was closed, although few are open")
	}
}

// The count of connections to tunnels stays right also if a resolver's
// connection ends while the tunnel is being connected, or if that fails.
func TestUpstreamCount(t *testing.T) {
	udp, tcp := startBoth(t)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: udp.addr(), TCP: true}})
	b := r.backends[udp.addr()]
	q := framed(query(1, "a.t.example.com"))
	for i := range 200 {
		s := addTestStream(t, r, "192.0.2.1/32", 1, 1)
		if i%2 == 0 {
			r.dropStream(s)
		} else {
			go r.dropStream(s)
		}
		r.passOn(s, b, q)
	}
	waitFor(t, "the end of all", func() bool { return r.upstreams.Load() == 0 && tcp.open.Load() == 0 })
	tcp.ln.Close()
	if r.passOn(addTestStream(t, r, "192.0.2.1/32", 1, 1), b, q) || r.upstreams.Load() != 0 {
		t.Errorf("a tunnel without TCP: %d counted", r.upstreams.Load())
	}
}

func upstreams(r *Router) (n int) {
	r.streamsMu.Lock()
	defer r.streamsMu.Unlock()
	for s := range r.streams {
		s.mu.Lock()
		n += len(s.upstreams)
		s.mu.Unlock()
	}
	return n
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 1000 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestTCPDropsWhatUDPDrops(t *testing.T) {
	b := startBackend(t, "x", false)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: b.addr()}})
	c := tcpClient(t, r)
	response := query(1, "a.t.example.com")
	response[2] |= 0x80
	c.Write(framed(nil, []byte("short"), response))
	waitFor(t, "the errors", func() bool { _, errs := r.Stats(); return errs == 3 })
	// None of them got an answer, and the connection still works.
	if got := askTCP(t, c, query(3, "a.t.example.com")); binary.BigEndian.Uint16(got) != 3 {
		t.Errorf("got %q, want the answer to query 3 alone", got)
	}
	if _, errs := r.Stats(); errs != 3 {
		t.Errorf("%d errors, want 3", errs)
	}
	c.Write(framed(make([]byte, MaxPacketSize+1)))
	wantClosed(t, c)
}

// flood sends queries with large answers until stop is closed.
func flood(c net.Conn, stop <-chan struct{}) {
	q := framed(query(1, "a.t.example.com"))
	for {
		select {
		case <-stop:
			return
		default:
			if _, err := c.Write(q); err != nil {
				return
			}
		}
	}
}

// A resolver that does not read its answers loses some, and holds up nobody.
func TestTCPSlowReader(t *testing.T) {
	big := startBackend(t, strings.Repeat("x", 3000), false)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: big.addr()}})
	slow := tcpClient(t, r)
	slow.(*net.TCPConn).SetReadBuffer(4096)
	stop := make(chan struct{})
	go flood(slow, stop)
	waitFor(t, "answers to be dropped", func() bool { _, errs := r.Stats(); return errs > 0 })
	close(stop)
	// What is left of the flood may crowd its query out on the way to the
	// tunnel, so another resolver asks again, as it does over UDP.
	other := tcpClient(t, r)
	go func() {
		for range 50 {
			other.Write(framed(query(2, "b.t.example.com")))
			time.Sleep(50 * time.Millisecond)
		}
	}()
	if _, err := readFramed(other); err != nil {
		t.Errorf("another resolver got no answer: %v", err)
	}
}

// Only a resolver that takes nothing at all is disconnected, not one that is
// slower than its answers.
func TestTCPWriteTimeout(t *testing.T) {
	big := startBackend(t, strings.Repeat("x", 3000), false)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: big.addr()}}, func(r *Router) { r.streamWrite = 500 * time.Millisecond })
	stop := make(chan struct{})
	defer close(stop)
	c := tcpClient(t, r)
	c.(*net.TCPConn).SetReadBuffer(64 << 10)
	go flood(c, stop)
	buf := make([]byte, 32<<10)
	for start := time.Now(); time.Since(start) < 1500*time.Millisecond; time.Sleep(10 * time.Millisecond) {
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		if _, err := c.Read(buf); err != nil {
			t.Fatalf("closed while reading, after %v: %v", time.Since(start), err)
		}
	}
	if _, errs := r.Stats(); errs == 0 {
		t.Fatal("the reader was not slower than its answers")
	}
	waitFor(t, "the connection to be closed once nothing is read", func() bool { return streams(r) == 0 })
}

func TestTCPIdleTimeout(t *testing.T) {
	r := startRouter(t, nil, func(r *Router) { r.streamIdle = 50 * time.Millisecond })
	wantClosed(t, tcpClient(t, r))
}

func streams(r *Router) int {
	r.streamsMu.Lock()
	defer r.streamsMu.Unlock()
	return len(r.streams)
}

// Nothing is left of a connection that the resolver closes.
func TestTCPClientGone(t *testing.T) {
	udp, tcp := startBoth(t)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: udp.addr(), TCP: true}})
	c := tcpClient(t, r)
	askTCP(t, c, query(1, "a.t.example.com"))
	c.Close()
	waitFor(t, "the connections to go", func() bool { return streams(r) == 0 && tcp.open.Load() == 0 })
	if n := len(r.streamsFrom); n != 0 {
		t.Errorf("%d resolvers still counted", n)
	}
}

// A tunnel's connection that failed in the middle of a query is not used again.
func TestTCPHalfWrittenQuery(t *testing.T) {
	udp := startBackend(t, "udp", false)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: udp.addr(), TCP: true}})
	b := r.backends[udp.addr()]
	b.tcpAfter.Store(int64(time.Hour))
	up, tunnel := net.Pipe()
	defer tunnel.Close()
	up.Close()
	conn, _ := net.Pipe()
	s := &stream{conn: conn, done: make(chan struct{}), upstreams: map[*backend]net.Conn{b: &halfConn{Conn: up}}}
	if r.passOn(s, b, framed(query(1, "a.t.example.com"))) {
		t.Error("passed on over a broken connection")
	}
	if !s.upstreams[b].(*halfConn).closed {
		t.Error("the connection stays in use")
	}
}

type halfConn struct {
	net.Conn
	closed bool
}

func (c *halfConn) Close() error { c.closed = true; return c.Conn.Close() }

func TestTCPListensOnSameAddress(t *testing.T) {
	r := startRouter(t, nil)
	if udp, tcp := r.conn.LocalAddr().String(), r.tcp.Addr().String(); udp != tcp {
		t.Errorf("UDP on %s, TCP on %s", udp, tcp)
	}
}

func TestTCPPortTaken(t *testing.T) {
	b := startBackend(t, "udp", false)
	udp, _ := startBoth(t)
	udp.conn.Close() // leaves another program on the TCP port
	r := NewRouter(udp.addr(), []Route{{Domain: "t.example.com", Backend: b.addr()}}, "")
	if err := r.Start(); err != nil {
		t.Fatalf("Start = %v, want UDP alone", err)
	}
	defer r.Stop()
	ask(t, client(t, r), 1, "a.t.example.com")
}

func TestStopClosesStreams(t *testing.T) {
	udp, _ := startBoth(t)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: udp.addr(), TCP: true}})
	c := tcpClient(t, r)
	askTCP(t, c, query(1, "a.t.example.com"))
	idle := tcpClient(t, r)
	waitFor(t, "both connections", func() bool { return streams(r) == 2 })
	stopped := make(chan struct{})
	go func() { r.Stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop hangs")
	}
	wantClosed(t, c)
	wantClosed(t, idle)
}

func addTestStream(t *testing.T, r *Router, from string, accepted, lastQuery time.Duration) *stream {
	t.Helper()
	conn, _ := net.Pipe()
	s := &stream{conn: conn, from: netip.MustParsePrefix(from), accepted: accepted, answers: make(chan []byte, 1), done: make(chan struct{}), upstreams: make(map[*backend]net.Conn)}
	s.lastQuery.Store(int64(lastQuery))
	if !r.addStream(s) {
		t.Fatal("not added")
	}
	return s
}

// At the limit, connections without a query go first, then the one whose
// last query is the oldest.
func TestStreamLimit(t *testing.T) {
	r := startRouter(t, nil)
	add := func(accepted, lastQuery time.Duration) *stream {
		return addTestStream(t, r, "192.0.2.1/32", accepted, lastQuery)
	}
	oldest := add(1, 5)
	older := add(2, 4)
	for i := range time.Duration(maxStreams - 4) {
		add(10+i, 1000+i)
	}
	silentNew := add(6, 0)
	silentOld := add(3, 0)
	for i, want := range []*stream{silentOld, silentNew, older, oldest} {
		add(5000, 5000)
		if !want.closed {
			t.Errorf("connection %d still open", i)
		}
		if n := streams(r); n != maxStreams {
			t.Errorf("%d connections, want %d", n, maxStreams)
		}
	}
	// Late answers to a closed connection are dropped, without an error.
	if oldest.answers != nil || !oldest.send(nil) || !oldest.send(nil) {
		t.Error("a closed connection still collects answers")
	}
}

// Connections of one resolver do not push out those of others.
func TestStreamLimitPerResolver(t *testing.T) {
	b := startBackend(t, "x", false)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: b.addr()}})
	c := tcpClient(t, r)
	askTCP(t, c, query(1, "a.t.example.com"))
	quiet := addTestStream(t, r, "2001:db8::/64", 0, 0)
	first := addTestStream(t, r, "192.0.2.1/32", time.Hour, time.Hour)
	for i := range time.Duration(2 * maxStreams) {
		addTestStream(t, r, "192.0.2.1/32", time.Hour+1+i, time.Hour+1+i)
	}
	if quiet.closed {
		t.Error("a resolver with one connection lost it")
	}
	askTCP(t, c, query(2, "a.t.example.com"))
	// A closed connection's reader drops it a second time.
	r.dropStream(first)
	if n := r.streamsFrom[netip.MustParsePrefix("192.0.2.1/32")]; streams(r) != maxStreams || n != maxStreams-2 {
		t.Errorf("%d connections, %d of them of the busy resolver", streams(r), n)
	}
}

// Among resolvers with as many connections each, one in use stays.
func TestStreamLimitKeepsUsed(t *testing.T) {
	b := startBackend(t, "x", false)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: b.addr()}})
	c := tcpClient(t, r)
	askTCP(t, c, query(1, "a.t.example.com"))
	for i := range 2 * maxStreams {
		addTestStream(t, r, fmt.Sprintf("10.0.%d.%d/32", i/256, i%256), time.Hour, 0)
	}
	askTCP(t, c, query(2, "a.t.example.com"))
}

func TestResolverOf(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.7:53": "192.0.2.7/32", "[::ffff:192.0.2.7]:53": "192.0.2.7/32", "[2001:db8:1:2:3::4]:53": "2001:db8:1:2::/64", "[fe80::1%lo]:53": "fe80::/64",
	} {
		if got := resolverOf(net.TCPAddrFromAddrPort(netip.MustParseAddrPort(in))); got.String() != want {
			t.Errorf("%s: got %v, want %s", in, got, want)
		}
	}
}

func TestRaiseUDPSize(t *testing.T) {
	name := "a.t.example.com"
	record := []byte{1, 'x', 0, 0, 16, 0, 1, 0, 0, 0, 0, 0, 2, 1, 'y'}
	afterRecord := ednsQuery(1, name, 512)
	at := len(query(1, name))
	afterRecord = slices.Insert(afterRecord, at, record...)
	afterRecord[11] = 2
	raised := slices.Clone(afterRecord)
	binary.BigEndian.PutUint16(raised[at+len(record)+3:], tcpUDPSize)
	cut := ednsQuery(1, name, 512)
	cut = cut[:len(cut)-7]
	twoQuestions := ednsQuery(1, name, 512)
	twoQuestions[5] = 2

	for _, tt := range []struct {
		name     string
		in, want []byte
	}{
		{"small", ednsQuery(1, name, 512), ednsQuery(1, name, tcpUDPSize)},
		{"large enough", ednsQuery(1, name, 65535), ednsQuery(1, name, 65535)},
		{"no EDNS", query(1, name), query(1, name)},
		{"after another record", afterRecord, raised},
		{"cut off", cut, cut},
		{"two questions", twoQuestions, twoQuestions},
	} {
		got := slices.Clone(tt.in)
		raiseUDPSize(got)
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %x, want %x", tt.name, got, tt.want)
		}
	}
}

func FuzzRaiseUDPSize(f *testing.F) {
	f.Add(ednsQuery(1, "a.t.example.com", 512))
	f.Fuzz(func(t *testing.T, q []byte) {
		if _, _, err := questionKey(q); err == nil {
			raiseUDPSize(q)
		}
	})
}
