package dnsrouter

import (
	"encoding/binary"
	"net"
	"runtime"
	"strings"
	"sync"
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

func newBackend(t *testing.T, tag string, silent bool) *testBackend {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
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

func startRouter(t *testing.T, routes []Route) *Router {
	t.Helper()
	r := NewRouter("127.0.0.1:0", routes, "")
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Stop() })
	return r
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
	parent := newBackend(t, "parent", false)
	child := newBackend(t, "child", false)
	r := startRouter(t, []Route{{"example.com", parent.addr()}, {"T.Example.com.", child.addr()}})
	c := client(t, r)

	for name, want := range map[string]string{"a.t.example.com": "child", "t.example.com": "child", "a.example.com": "parent"} {
		if got := ask(t, c, 7, name); !strings.HasSuffix(string(got), want) {
			t.Errorf("%s answered by %q, want %s", name, got[len(got)-6:], want)
		}
	}
}

func TestRestoresClientTransactionID(t *testing.T) {
	b := newBackend(t, "x", false)
	r := startRouter(t, []Route{{"t.example.com", b.addr()}})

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

func TestDropsUnroutedAndMalformed(t *testing.T) {
	b := newBackend(t, "x", false)
	r := startRouter(t, []Route{{"t.example.com", b.addr()}})
	c := client(t, r)
	c.Write(query(1, "other.example.org"))
	c.Write([]byte{1, 2, 3})
	ask(t, c, 2, "ok.t.example.com") // still serving
	if _, errs := r.Stats(); errs != 2 {
		t.Errorf("errors = %d, want 2", errs)
	}
}

// A flood towards a silent backend (slipstream ignores what it cannot
// decode) must not hold a goroutine, buffer or socket per query, and the
// pending entries must expire.
func TestSilentBackendFloodIsBounded(t *testing.T) {
	b := newBackend(t, "x", true)
	r := NewRouter("127.0.0.1:0", []Route{{"t.example.com", b.addr()}}, "")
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

func TestPendingIsCappedPerBackend(t *testing.T) {
	b := &backend{pending: make(map[uint16]pendingQuery)}
	deadline := time.Now().Add(time.Minute)
	seen := make(map[uint16]bool)
	for i := 0; i < maxPending; i++ {
		id, ok := b.register(9, nil, deadline)
		if !ok || seen[id] {
			t.Fatalf("register #%d: id=%d ok=%v duplicate=%v", i, id, ok, seen[id])
		}
		seen[id] = true
	}
	if _, ok := b.register(9, nil, deadline); ok {
		t.Fatal("registered past the cap")
	}
	if _, ok := b.take(0); !ok {
		t.Fatal("take of a pending ID failed")
	}
	if id, ok := b.register(9, nil, deadline); !ok || id != 0 {
		t.Fatalf("after one answer: id=%d ok=%v, want the freed ID 0", id, ok)
	}
	if n := b.expire(deadline.Add(time.Second)); n != maxPending {
		t.Fatalf("expired %d, want %d", n, maxPending)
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
