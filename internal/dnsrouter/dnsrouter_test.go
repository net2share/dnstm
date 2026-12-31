package dnsrouter

import (
	"encoding/binary"
	"net"
	"net/netip"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// query builds a DNS query for name with transaction ID id.
func query(id uint16, name string) []byte {
	p := make([]byte, 12, 64)
	binary.BigEndian.PutUint16(p, id)
	p[5] = 1 // QDCOUNT
	for _, label := range strings.Split(name, ".") {
		p = append(p, byte(len(label)))
		p = append(p, label...)
	}
	return append(p, 0, 0, 1, 0, 1)
}

// backend is a UDP server that answers each query with its tag appended,
// or stays silent. It records the transaction IDs it saw.
type testBackend struct {
	conn *net.UDPConn
	mu   sync.Mutex
	ids  []uint16
}

func startBackend(t *testing.T, tag string, silent bool) *testBackend {
	t.Helper()
	return startBackendAt(t, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}, tag, silent)
}

func startBackendAt(t *testing.T, addr *net.UDPAddr, tag string, silent bool) *testBackend {
	t.Helper()
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		t.Fatal(err)
	}
	b := &testBackend{conn: conn}
	t.Cleanup(func() { conn.Close() })
	go func() {
		buf := make([]byte, MaxPacketSize)
		for {
			n, from, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			b.mu.Lock()
			b.ids = append(b.ids, binary.BigEndian.Uint16(buf))
			b.mu.Unlock()
			if !silent {
				conn.WriteToUDP(append(buf[:n:n], tag...), from)
			}
		}
	}()
	return b
}

func (b *testBackend) addr() string { return b.conn.LocalAddr().String() }

func startRouter(t *testing.T, routes []Route, set ...func(*Router)) *Router {
	t.Helper()
	for range 20 {
		r := NewRouter("127.0.0.1:0", routes, "")
		r.asks = func(string, netip.Addr, netip.AddrPort) bool { return false } // some tests count what a tunnel gets
		for _, f := range set {
			f(r)
		}
		if err := r.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { r.Stop() })
		if r.tcp != nil {
			return r
		} // else something uses the free UDP port for TCP
	}
	t.Fatal("no port free for UDP and TCP")
	return nil
}

func client(t *testing.T, r *Router) *net.UDPConn {
	t.Helper()
	c, err := net.DialUDP("udp", nil, r.conn.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func ask(t *testing.T, c *net.UDPConn, id uint16, name string) []byte {
	t.Helper()
	if _, err := c.Write(query(id, name)); err != nil {
		t.Fatal(err)
	}
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, MaxPacketSize)
	n, err := c.Read(buf)
	if err != nil {
		t.Fatalf("no answer for %s: %v", name, err)
	}
	return buf[:n]
}

func TestRoutesLongestSuffixFirst(t *testing.T) {
	parent := startBackend(t, "parent", false)
	child := startBackend(t, "child", false)
	r := startRouter(t, []Route{{Domain: "example.com", Backend: parent.addr()}, {Domain: "T.Example.com.", Backend: child.addr()}})
	c := client(t, r)

	for name, want := range map[string]string{"a.t.example.com": "child", "t.example.com": "child", "a.example.com": "parent"} {
		if got := ask(t, c, 7, name); !strings.HasSuffix(string(got), want) {
			t.Errorf("%s answered by %q, want %s", name, got[len(got)-6:], want)
		}
	}
}

func TestRestoresClientTransactionID(t *testing.T) {
	b := startBackend(t, "x", false)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: b.addr()}})

	// Two clients with the same transaction ID in flight at once each get
	// their own answer under their own ID.
	c1, c2 := client(t, r), client(t, r)
	c1.Write(query(0x1234, "one.t.example.com"))
	c2.Write(query(0x1234, "two.t.example.com"))
	for _, tc := range []struct {
		c    *net.UDPConn
		name string
	}{{c1, "one"}, {c2, "two"}} {
		tc.c.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, MaxPacketSize)
		n, err := tc.c.Read(buf)
		if err != nil {
			t.Fatalf("client %s: %v", tc.name, err)
		}
		if id := binary.BigEndian.Uint16(buf); id != 0x1234 {
			t.Errorf("client %s got ID %#x, want 0x1234", tc.name, id)
		}
		if !strings.Contains(string(buf[:n]), tc.name) {
			t.Errorf("client %s got the other client's answer", tc.name)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.ids) != 2 || b.ids[0] == b.ids[1] {
		t.Errorf("backend saw IDs %v, want two distinct", b.ids)
	}
}

func TestDropsMalformed(t *testing.T) {
	b := startBackend(t, "x", false)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: b.addr()}})
	c := client(t, r)
	c.Write([]byte{1, 2, 3})
	ask(t, c, 2, "ok.t.example.com") // still serving
	if _, errs := r.Stats(); errs != 1 {
		t.Errorf("errors = %d, want 1", errs)
	}
}

// A flood towards a silent backend (slipstream ignores what it cannot
// decode) must not hold a goroutine, buffer or socket per query, and the
// pending entries must expire.
func TestSilentBackendFloodIsBounded(t *testing.T) {
	b := startBackend(t, "x", true)
	r := NewRouter("127.0.0.1:0", []Route{{Domain: "t.example.com", Backend: b.addr()}}, "")
	r.SetTimeout(300 * time.Millisecond)
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	c := client(t, r)

	before := runtime.NumGoroutine()
	pkt := query(0x4242, "flood.t.example.com") // one ID for all: the old code dialled a socket per duplicate
	for i := 0; i < 20000; i++ {
		c.Write(pkt)
		if i%500 == 0 {
			time.Sleep(time.Millisecond) // let the router keep up rather than lose packets in the kernel
		}
	}
	time.Sleep(100 * time.Millisecond)
	if g := runtime.NumGoroutine(); g > before+5 {
		t.Errorf("goroutines grew from %d to %d during the flood", before, g)
	}
	if pending := r.BackendStats()[b.addr()]; pending == 0 || pending > maxPending {
		t.Errorf("pending = %d, want between 1 and %d", pending, maxPending)
	}
	deadline := time.Now().Add(3 * time.Second)
	for r.BackendStats()[b.addr()] != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("pending = %d after the timeout, want 0", r.BackendStats()[b.addr()])
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func newTestBackend() *backend { return newBackend("test", nil) }

// IDs are reused only when every ID is pending: then the oldest pending
// query gives up its ID, so a flood cannot keep newer queries out.
func TestFullBackendEvictsOldest(t *testing.T) {
	b := newTestBackend()
	client := &net.UDPAddr{}
	seen := make(map[uint16]bool)
	var first uint16
	for i := 0; i < maxPending; i++ {
		id, evicted := b.register(pendingQuery{id: uint16(i), client: client, question: 1, deadline: time.Minute})
		if evicted || seen[id] {
			t.Fatalf("register #%d: id=%d evicted=%v duplicate=%v", i, id, evicted, seen[id])
		}
		if i == 0 {
			first = id
		}
		seen[id] = true
	}
	id, evicted := b.register(pendingQuery{id: 0xbeef, client: client, question: 2, deadline: time.Minute})
	if !evicted || id != first {
		t.Fatalf("past the cap: id=%d evicted=%v, want the oldest ID %d evicted", id, evicted, first)
	}
	if pq, ok := b.take(id, 2); !ok || pq.id != 0xbeef {
		t.Fatalf("the newest query is not the one pending under ID %d", id)
	}
	if b.pending != maxPending-1 || b.freeLen != 1 {
		t.Errorf("pending = %d, free = %d, want %d and 1", b.pending, b.freeLen, maxPending-1)
	}
	if n := b.expire(time.Minute); n != maxPending-1 || b.pending != 0 || b.freeLen != maxPending {
		t.Fatalf("expired %d (pending %d, free %d), want all", n, b.pending, b.freeLen)
	}
}

// Answered queries free their IDs, so a busy backend that answers never
// evicts, however many queries pass through; freed IDs are reused last.
func TestAnsweredQueriesNeverEvict(t *testing.T) {
	b := newTestBackend()
	client := &net.UDPAddr{}
	held, _ := b.register(pendingQuery{id: 1, client: client, question: 1, deadline: time.Hour}) // a long poll
	for i := 0; i < 3*maxPending; i++ {
		id, evicted := b.register(pendingQuery{id: 2, client: client, question: 2, deadline: time.Hour})
		if evicted {
			t.Fatalf("evicted after %d answered queries", i)
		}
		if id == held {
			t.Fatalf("reused the held query's ID")
		}
		b.take(id, 2)
	}
	if _, ok := b.take(held, 1); !ok {
		t.Fatal("the held query was lost")
	}
	// The ID just freed is the last one handed out again.
	freed, _ := b.register(pendingQuery{id: 3, client: client, question: 3, deadline: time.Hour})
	b.take(freed, 3)
	for i := 0; i < maxPending-1; i++ {
		if id, _ := b.register(pendingQuery{id: 4, client: client, question: 4, deadline: time.Hour}); id == freed {
			t.Fatalf("freed ID reused after %d others, want %d", i, maxPending-1)
		}
	}
}

// An answer that arrives after its ID was reused must not reach the client
// now holding that ID.
func TestLateAnswerToReusedIDIsDropped(t *testing.T) {
	b := newTestBackend()
	client := &net.UDPAddr{}
	id, _ := b.register(pendingQuery{id: 7, client: client, question: 111, deadline: time.Minute})
	if _, ok := b.take(id, 222); ok {
		t.Fatal("took a query for an answer to another question")
	}
	if _, ok := b.take(id, 0); !ok {
		t.Fatal("an answer without a question must match by ID")
	}
	if _, ok := b.take(id, 0); ok {
		t.Fatal("took the same query twice")
	}
}

// Expiry walks queries in the order they were sent and stops at the first
// one still in time; answered queries are unlinked from anywhere in the list.
func TestExpireInOrder(t *testing.T) {
	b := newTestBackend()
	client := &net.UDPAddr{}
	ids := make([]uint16, 5)
	for i := range ids {
		ids[i], _ = b.register(pendingQuery{id: 0, client: client, question: 1, deadline: time.Duration(10 * (i + 1))})
	}
	b.take(ids[1], 1) // middle
	b.take(ids[4], 1) // newest
	if n := b.expire(25); n != 1 {
		t.Fatalf("expired %d, want 1 (deadline 10; 20 was answered)", n)
	}
	b.take(ids[2], 1) // oldest
	if n := b.expire(40); n != 1 || b.pending != 0 {
		t.Fatalf("expired %d (pending %d), want 1 (0)", n, b.pending)
	}
	if b.freeLen != maxPending {
		t.Errorf("free = %d, want %d", b.freeLen, maxPending)
	}
}

func TestQuestionKeyIgnoresCaseAndCompression(t *testing.T) {
	plain := query(1, "a.T.example.com")
	// The same question with the name as a pointer to a copy after it.
	compressed := query(1, "x")
	compressed = append(compressed[:12], 0xc0, 18, 0, 1, 0, 1)
	compressed = append(compressed, plain[12:len(plain)-4]...)
	_, k1, err1 := questionKey(plain)
	_, k2, err2 := questionKey(compressed)
	_, k3, _ := questionKey(query(1, "a.t.example.com"))
	other := query(1, "a.t.example.com")
	other[len(other)-3] = 28 // AAAA
	_, k4, _ := questionKey(other)
	if err1 != nil || err2 != nil || k1 != k2 || k1 != k3 || k1 == k4 {
		t.Errorf("keys %x %x %x %x (errors %v %v): want the first three equal and the AAAA one different", k1, k2, k3, k4, err1, err2)
	}
}

func TestDropsResponsesAndOtherOpcodes(t *testing.T) {
	b := startBackend(t, "x", false)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: b.addr()}})
	c := client(t, r)
	resp := query(1, "a.t.example.com")
	resp[2] |= 0x80 // QR
	notify := query(2, "a.t.example.com")
	notify[2] |= 4 << 3 // NOTIFY
	c.Write(resp)
	c.Write(notify)
	ask(t, c, 3, "ok.t.example.com")
	if _, errs := r.Stats(); errs != 2 {
		t.Errorf("errors = %d, want 2", errs)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.ids) != 1 {
		t.Errorf("backend saw %d packets, want only the query", len(b.ids))
	}
}

// The kernel's usual buffer is too small for the bursts of many clients that
// download at once.
func TestReadBuffers(t *testing.T) {
	size := func(conn *net.UDPConn) (n int) {
		raw, err := conn.SyscallConn()
		if err != nil {
			t.Fatal(err)
		}
		raw.Control(func(fd uintptr) { n, err = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF) })
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	usual, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer usual.Close()
	if probe, err := net.ListenUDP("udp", nil); err != nil || probe.SetReadBuffer(readBuffer) != nil || size(probe) <= size(usual) {
		t.Skip("this system does not give more than its usual buffer")
	}
	r := NewRouter("127.0.0.1:0", []Route{
		{Domain: "t.example.com", Backend: usual.LocalAddr().String()},
		{Domain: "v.example.com", Backend: "127.0.0.1:9", TCP: true, TellsApart: always},
	}, "")
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	if got := size(r.conn); got <= size(usual) {
		t.Errorf("for queries: %d bytes, usual are %d", got, size(usual))
	}
	for _, b := range r.backends {
		conns := []*net.UDPConn{b.conn}
		if b.sources != nil {
			conns = append(conns, b.sources.conn)
		}
		for _, conn := range conns {
			if got := size(conn); got <= size(usual) {
				t.Errorf("for answers: %d bytes, usual are %d", got, size(usual))
			}
		}
	}
}

func TestStartTwiceFails(t *testing.T) {
	r := startRouter(t, nil)
	if err := r.Start(); err == nil {
		t.Error("second Start succeeded")
	}
	r.Stop()
	if err := r.Start(); err == nil {
		t.Error("Start after Stop succeeded")
	}
}

// A backend's junk shorter than a header is dropped, and an answer without
// a question section is matched by ID.
func TestShortAndQuestionlessAnswers(t *testing.T) {
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	go func() {
		buf := make([]byte, MaxPacketSize)
		for {
			n, from, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			conn.WriteToUDP(buf[:5], from) // junk
			answer := append([]byte{}, buf[:12]...)
			answer[2] |= 0x80
			answer[4], answer[5] = 0, 0 // QDCOUNT 0
			conn.WriteToUDP(append(answer, "bare"...), from)
			_ = n
		}
	}()
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: conn.LocalAddr().String()}})
	got := ask(t, client(t, r), 0x7777, "q.t.example.com")
	if binary.BigEndian.Uint16(got) != 0x7777 || !strings.HasSuffix(string(got), "bare") {
		t.Errorf("got %q, want the question-less answer under ID 0x7777", got)
	}
}

func TestStopIsIdempotent(t *testing.T) {
	r := NewRouter("127.0.0.1:0", nil, "")
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	r.Stop()
	r.Stop()
}
