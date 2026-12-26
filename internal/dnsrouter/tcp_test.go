package dnsrouter

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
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
	conns atomic.Int32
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
			go func() {
				defer conn.Close()
				for {
					q, err := readFramed(conn)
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
	steps("c", "tcp")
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
	for range 200 {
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
	c.Write(framed(nil, []byte("short"), response, query(2, "a.example.org")))
	// None of them got an answer, and the connection still works.
	if got := askTCP(t, c, query(3, "a.t.example.com")); binary.BigEndian.Uint16(got) != 3 {
		t.Errorf("got %q, want the answer to query 3 alone", got)
	}
	if _, errs := r.Stats(); errs != 4 {
		t.Errorf("%d errors, want 4", errs)
	}
	c.Write(framed(make([]byte, MaxPacketSize+1)))
	wantClosed(t, c)
}

// A resolver that does not read its answers loses some, and holds up nobody.
func TestTCPSlowReader(t *testing.T) {
	big := startBackend(t, strings.Repeat("x", 3000), false)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: big.addr()}})
	slow := tcpClient(t, r)
	slow.(*net.TCPConn).SetReadBuffer(4096)
	go func() {
		q := framed(query(1, "a.t.example.com"))
		for {
			if _, err := slow.Write(q); err != nil {
				return
			}
		}
	}()
	waitFor(t, "answers to be dropped", func() bool { _, errs := r.Stats(); return errs > 0 })
	// The flood may crowd its query out on the way to the tunnel, so another
	// resolver asks again, as it does over UDP.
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
	waitFor(t, "both connections", func() bool { r.streamsMu.Lock(); defer r.streamsMu.Unlock(); return len(r.streams) == 2 })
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

// At the limit, connections without a query go first, then the one whose
// last query is the oldest.
func TestStreamLimit(t *testing.T) {
	r := startRouter(t, nil)
	add := func(accepted, lastQuery time.Duration) *stream {
		conn, _ := net.Pipe()
		s := &stream{conn: conn, accepted: accepted, done: make(chan struct{})}
		s.lastQuery.Store(int64(lastQuery))
		if !r.addStream(s) {
			t.Fatal("not added")
		}
		return s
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
		if n := len(r.streams); n != maxStreams {
			t.Errorf("%d connections, want %d", n, maxStreams)
		}
	}
	r.closeStreams()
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
