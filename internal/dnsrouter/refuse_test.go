package dnsrouter

import (
	"encoding/binary"
	"io"
	"net"
	"slices"
	"testing"
	"time"
)

// refused returns the refusal that a query is to get.
func refused(q []byte, edns bool) []byte { return own(q, rcodeRefused, 0, edns) }

// own returns the router's answer to a query, with this code and AA bit.
func own(q []byte, code, authoritative byte, edns bool) []byte {
	_, end, _ := parseName(q, dnsHeaderSize)
	want := slices.Clone(q[:end+4])
	want[2], want[3] = 0x80|authoritative|q[2]&1, q[3]&0x10|code
	copy(want[6:12], make([]byte, 6))
	if code == 0 {
		want[9] = 1
		want = append(want, "\xc0\x0c\x00\x06\x00\x01\x00\x00\x01\x2c\x00\x18\xc0\x0c\xc0\x0c\x00\x00\x00\x01\x00\x00\x0e\x10\x00\x00\x03\x84\x00\x09\x3a\x80\x00\x00\x01\x2c"...)
	}
	if edns {
		want[11] = 1
		do := q[findOPT(q)+6] & 0x80
		want = append(want, 0, 0, typeOPT, 4, 208, 0, 0, do, 0, 0, 0)
	}
	return want
}

func wantSilence(t *testing.T, c net.Conn) {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	buf := make([]byte, MaxPacketSize)
	if n, err := c.Read(buf); err == nil {
		t.Errorf("got the answer %x, want none", buf[:n])
	}
}

func TestRefusesUnknownDomains(t *testing.T) {
	b := startBackend(t, "x", false)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: b.addr()}})
	udp, tcp := client(t, r), tcpClient(t, r)
	checking := query(4, "a.example.org")
	checking[3] = 0x30 // AD and CD
	recursive, iterative := query(8, "a.example.org"), query(9, "a.example.org")
	recursive[2], iterative[2] = 1, 0
	secure := ednsQuery(10, "a.example.org", 1232)
	secure[findOPT(secure)+6] = 0x80 // DO
	record := append(query(6, "a.example.org"), 1, 'x', 0, 0, 16, 0, 1, 0, 0, 0, 0, 0, 0)
	record[11] = 1
	for _, tt := range []struct {
		name string
		q    []byte
		edns bool
	}{
		{"plain", query(1, "other.example.org"), false},
		{"EDNS", ednsQuery(2, "OTHER.example.ORG", 512), true},
		{"root", query(3, ""), false},
		{"checking disabled", checking, false},
		{"recursion desired", recursive, false},
		{"recursion not desired", iterative, false},
		{"DNSSEC", secure, true},
		{"with a record", record, false},
		{"top-level domain of a tunnel", query(5, "com"), false},
		{"beside a tunnel", query(7, "xt.example.com"), false},
	} {
		want := refused(tt.q, tt.edns)
		udp.Write(tt.q)
		udp.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, MaxPacketSize)
		if n, err := udp.Read(buf); err != nil || !slices.Equal(buf[:n], want) {
			t.Errorf("%s over UDP: %x, %v, want %x", tt.name, buf[:n], err, want)
		}
		if got := askTCP(t, tcp, tt.q); !slices.Equal(got, want) {
			t.Errorf("%s over TCP: %x, want %x", tt.name, got, want)
		}
	}
	r.streamsMu.Lock()
	for s := range r.streams {
		if s.lastQuery.Load() != 0 {
			t.Error("a query for no tunnel counts as use of the connection")
		}
	}
	r.streamsMu.Unlock()
	ask(t, udp, 9, "ok.t.example.com") // still serving
}

// Answers, other opcodes and odd queries get no answer, so two servers cannot
// keep each other busy.
func TestRefusesOnlyPlainQueries(t *testing.T) {
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: "127.0.0.1:9"}})
	c := client(t, r)
	name := "a.example.org"
	answer, notify, none, two := query(1, name), query(2, name), query(3, name), query(4, name)
	answer[2] |= 0x80
	notify[2] |= 4 << 3
	none[5] = 0
	two[5] = 2
	outside := append(query(5, name)[:dnsHeaderSize], 0xC0, 18, 0, 1, 0, 1, 1, 'x', 0) // its name follows the question
	header := append(query(7, name)[:dnsHeaderSize], 0xC0, 2, 0, 1, 0, 1)              // its name is in the header
	for _, q := range [][]byte{answer, notify, none, two, outside, header, refused(query(6, name), false)} {
		c.Write(q)
	}
	wantSilence(t, c)
}

// While a tunnel restarts, its queries get no answer, and later a refusal. When
// it is back, it gets them again.
func TestTunnelDown(t *testing.T) {
	for _, tt := range []struct {
		name string
		tcp  bool
		own  bool // asked from an address of its own
	}{{"UDP only", false, false}, {"TCP too", true, false}, {"VayDNS", true, true}} {
		t.Run(tt.name, func(t *testing.T) {
			b, other := startBackend(t, "x", false), startBackend(t, "other", false)
			route := Route{Domain: "t.example.com", Backend: b.addr(), TCP: tt.tcp}
			if tt.own {
				needSources(t)
				route.TellsApart = always
			}
			r := startRouter(t, []Route{route, {Domain: "o.example.com", Backend: other.addr()}})
			if tt.own {
				r.backends[b.addr()].sources.work.Store(true)
			}
			udp, tcp := client(t, r), tcpClient(t, r)
			ask(t, udp, 1, "a.t.example.com")
			b.conn.Close()
			for range 20 {
				udp.Write(query(1, "a.t.example.com"))
				tcp.Write(framed(query(2, "a.t.example.com")))
				time.Sleep(2 * time.Millisecond)
			}
			wantSilence(t, udp)
			wantSilence(t, tcp)

			down := r.backends[b.addr()]
			if down.closedSince.Load() == 0 {
				t.Fatal("no query came back")
			}
			down.closedSince.Add(-int64(closedGrace))
			for id := range uint16(50) {
				q := ednsQuery(id, "A.t.example.com", 1232)
				want := refused(q, true)
				udp.Write(q)
				buf := make([]byte, MaxPacketSize)
				udp.SetReadDeadline(time.Now().Add(2 * time.Second))
				if n, err := udp.Read(buf); err != nil || !slices.Equal(buf[:n], want) {
					t.Fatalf("query %d over UDP: %x, %v, want %x", id, buf[:n], err, want)
				}
				if got := askTCP(t, tcp, q); !slices.Equal(got, want) {
					t.Fatalf("query %d over TCP: %x, want %x", id, got, want)
				}
				if id%10 == 0 {
					ask(t, udp, 1, "a.o.example.com")
				}
			}
			if n := r.BackendStats()[b.addr()]; n != 0 {
				t.Errorf("%d queries are pending", n)
			}

			// Its first query gets its answer, and the next restart is a new one.
			startBackendAt(t, b.conn.LocalAddr().(*net.UDPAddr), "x", false)
			ask(t, udp, 3, "a.t.example.com")
			if down.closedSince.Load() != 0 {
				t.Error("the tunnel still counts as down")
			}
		})
	}
}

// A tunnel that takes queries over TCP is not down.
func TestTunnelBackOverTCP(t *testing.T) {
	_, b := startBoth(t)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: b.ln.Addr().String(), TCP: true}})
	down := r.backends[b.ln.Addr().String()]
	down.closedSince.Store(1)
	askTCP(t, tcpClient(t, r), query(1, "a.t.example.com"))
	if down.closedSince.Load() != 0 {
		t.Error("the tunnel still counts as down")
	}
}

// A tunnel that runs but ignores queries, as slipstream does with those of a
// stranger, is not refused.
func TestSilentTunnelIsNotRefused(t *testing.T) {
	b := startBackend(t, "x", true)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: b.addr()}})
	r.backends[b.addr()].closedSince.Store(1)
	udp, tcp := client(t, r), tcpClient(t, r)
	for range 200 {
		udp.Write(query(1, "a.t.example.com"))
		tcp.Write(framed(query(2, "a.t.example.com")))
	}
	wantSilence(t, udp)
	wantSilence(t, tcp)
}

// A name above a tunnel's domain exists, and has no records.
func TestNameAboveTunnel(t *testing.T) {
	b := startBackend(t, "x", false)
	r := startRouter(t, []Route{{Domain: "a.t.example.com", Backend: b.addr()}, {Domain: "b.t.example.com", Backend: b.addr()}})
	udp, tcp := client(t, r), tcpClient(t, r)
	for _, name := range []string{"t.example.com", "T.Example.Com", "example.com"} {
		q := ednsQuery(1, name, 1232)
		want := own(q, 0, 4, true)
		if got := askTCP(t, tcp, q); !slices.Equal(got, want) {
			t.Errorf("%s over TCP: %x, want %x", name, got, want)
		}
		udp.Write(q)
		udp.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, MaxPacketSize)
		if n, err := udp.Read(buf); err != nil || !slices.Equal(buf[:n], want) {
			t.Errorf("%s over UDP: %x, %v, want %x", name, buf[:n], err, want)
		}
	}
}

func TestRefusalsPerSecond(t *testing.T) {
	r := startRouter(t, nil)
	r.mayAnswer[refuse].Store(0)
	udp, tcp := client(t, r), tcpClient(t, r)
	udp.Write(query(1, "a.example.org"))
	if got := askTCP(t, tcp, query(2, "a.example.org")); got[3]&15 != rcodeRefused {
		t.Errorf("got %x over TCP, want a refusal", got)
	}
	waitFor(t, "a refusal in the next second", func() bool {
		udp.Write(query(3, "a.example.org"))
		udp.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		buf := make([]byte, MaxPacketSize)
		if _, err := udp.Read(buf); err != nil {
			return false
		}
		if buf[1] == 1 {
			t.Error("the query over the limit got an answer")
		}
		return true
	})
}

// A flood of unknown names leaves the answers for names above a tunnel, and a
// full queue does not hold up the router.
func TestOwnAnswersInFlood(t *testing.T) {
	r := NewRouter("", nil, "")
	r.allowOwnAnswers()
	send := func(own ownAnswer, n, want int) {
		t.Helper()
		for range n {
			r.answerUDP(query(1, "a.example.org"), own, nil)
		}
		if len(r.ownAnswers) != want {
			t.Errorf("%d answers are waiting, want %d", len(r.ownAnswers), want)
		}
	}
	send(refuse, 3000, 1000)
	send(noData, 10, 1010)
	send(noData, 3000, ownQueue)
}

// Over TCP, no answer is lost when many queries arrive at once.
func TestRefusesBurstOverTCP(t *testing.T) {
	r := startRouter(t, nil)
	c := tcpClient(t, r)
	const n = 2000
	var burst []byte
	for i := range n {
		burst = append(burst, framed(query(uint16(i), "a.example.org"))...)
	}
	go c.Write(burst)
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	size := len(framed(refused(query(0, "a.example.org"), false)))
	buf := make([]byte, size)
	for i := range n {
		if _, err := io.ReadFull(c, buf); err != nil {
			t.Fatalf("after %d of %d answers: %v", i, n, err)
		}
		if id := binary.BigEndian.Uint16(buf[2:]); int(id) != i {
			t.Fatalf("answer %d has the ID %d", i, id)
		}
	}
}

// An answer waits for room, until the connection ends.
func TestOwnAnswerWaitsForRoom(t *testing.T) {
	s := addTestStream(t, NewRouter("", nil, ""), "192.0.2.1/32", 1, 0)
	answers := s.answers
	sent := make(chan struct{})
	send := func() { s.sendOwn([]byte("x")); sent <- struct{}{} }
	for len(answers) < cap(answers) {
		s.sendOwn([]byte("x"))
	}
	go send()
	select {
	case <-sent:
		t.Fatal("the answer did not wait")
	case <-time.After(100 * time.Millisecond):
	}
	<-answers
	<-sent
	if len(answers) != cap(answers) {
		t.Error("the answer was lost")
	}
	go send()
	s.close()
	<-sent
}

func FuzzRefuse(f *testing.F) {
	f.Add(ednsQuery(1, "a.example.org", 512))
	f.Add(query(1, ""))
	f.Fuzz(func(t *testing.T, q []byte) {
		if _, _, own := NewRouter("", nil, "").route(q); own != refuse {
			return
		}
		answer := refuse.to(q)
		if answer == nil {
			return
		}
		if len(answer) > len(q) {
			t.Fatalf("%d bytes for a query of %d", len(answer), len(q))
		}
		_, before, _ := questionKey(q)
		if _, after, err := questionKey(answer); err != nil || after != before {
			t.Errorf("the question changed: %x, %x, %v", q, answer, err)
		}
		if answer[2]&0xfe != 0x80 || answer[3]&0xef != rcodeRefused || binary.BigEndian.Uint16(answer) != binary.BigEndian.Uint16(q) {
			t.Errorf("header %x for %x", answer[:12], q[:12])
		}
	})
}
