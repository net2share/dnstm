package dnsrouter

import (
	"io"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// needSources skips a test where other loopback addresses do not work, as in
// some containers.
func needSources(t *testing.T) {
	t.Helper()
	tunnel := netip.MustParseAddrPort(startVayDNS(t))
	if !asks("udp", checkedSource, tunnel) || !asks("tcp", checkedSource, tunnel) {
		t.Skip("this system lets tunnels be asked from 127.0.0.1 alone")
	}
}

// always is TellsApart of a new VayDNS.
func always() (yes, known bool) { return true, true }

// startVayDNS starts a tunnel that answers over UDP and TCP with the address
// that asks.
func startVayDNS(t *testing.T) (addr string) {
	t.Helper()
	var udp *net.UDPConn
	var tcp net.Listener
	for range 20 {
		var err error
		if udp, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { udp.Close() })
		if tcp, err = net.Listen("tcp4", udp.LocalAddr().String()); err == nil {
			break
		}
	}
	if tcp == nil {
		t.Fatal("no port free for UDP and TCP")
	}
	t.Cleanup(func() { tcp.Close() })
	go answerWithAddress(udp)
	go func() {
		for {
			conn, err := tcp.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				for {
					q, err := readMessage(conn)
					if err != nil {
						return
					}
					conn.Write(framed(append(q, conn.RemoteAddr().(*net.TCPAddr).IP.String()...)))
				}
			}()
		}
	}()
	return udp.LocalAddr().String()
}

// answerWithAddress answers each query with the address that asks.
func answerWithAddress(conn *net.UDPConn) {
	buf := make([]byte, MaxPacketSize)
	for {
		n, from, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			return
		}
		conn.WriteToUDPAddrPort(append(buf[:n:n], from.Addr().String()...), from)
	}
}

// asker is a resolver at an address of its own. Its functions return the
// address that the tunnel sees.
type asker struct {
	udp *net.UDPConn
	tcp net.Conn
}

func startAsker(t *testing.T, r *Router, ip string) asker {
	t.Helper()
	udp, err := net.DialUDP("udp", &net.UDPAddr{IP: net.ParseIP(ip)}, r.conn.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(ip)}, Timeout: 2 * time.Second}
	tcp, err := dialer.Dial("tcp", r.tcp.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { udp.Close(); tcp.Close() })
	return asker{udp, tcp}
}

func (a asker) overUDP(t *testing.T, name string) string {
	t.Helper()
	return string(ask(t, a.udp, 1, name)[len(query(1, name)):])
}

func (a asker) overTCP(t *testing.T, name string) string {
	t.Helper()
	// Without EDNS, so that the query stays as it is.
	return string(askTCP(t, a.tcp, query(1, name))[len(query(1, name)):])
}

// startWithSources starts a router that checks often.
func startWithSources(t *testing.T, routes []Route, asks asksFunc) *Router {
	t.Helper()
	needSources(t)
	return startRouter(t, routes, func(r *Router) { r.asks, r.sourceCheck = asks, 20*time.Millisecond })
}

func (r *Router) waitForSources(t *testing.T, tunnel string, work bool) {
	t.Helper()
	waitFor(t, "a check of the sources", func() bool { return r.backends[tunnel].sources.work.Load() == work })
}

// A VayDNS tunnel sees each network of resolvers at an address of its own, the
// same over UDP and TCP. The others see 127.0.0.1.
func TestAsksFromAddressOfNetwork(t *testing.T) {
	vaydns := startVayDNS(t)
	r := startWithSources(t, []Route{
		{Domain: "v.example.com", Backend: vaydns, TCP: true, TellsApart: always},
		{Domain: "d.example.com", Backend: startVayDNS(t)},
	}, asks)
	r.waitForSources(t, vaydns, true)
	a, same, b := startAsker(t, r, "127.50.1.1"), startAsker(t, r, "127.50.1.2"), startAsker(t, r, "127.50.2.1")
	seen := func(name string) []string {
		return []string{a.overUDP(t, name), a.overTCP(t, name), same.overTCP(t, name), same.overUDP(t, name), b.overTCP(t, name), b.overUDP(t, name)}
	}
	got := seen("a.v.example.com")
	if want := []string{got[0], got[0], got[0], got[0], got[4], got[4]}; !slices.Equal(got, want) || got[0] == got[4] || slices.Contains(got, "127.0.0.1") {
		t.Errorf("VayDNS sees three resolvers in two networks at %v", got)
	}
	if got := seen("a.d.example.com"); !slices.Equal(got, slices.Repeat([]string{"127.0.0.1"}, 6)) {
		t.Errorf("another tunnel is asked from %v, want 127.0.0.1", got)
	}
}

// A firewall lets only 127.0.0.1 through to one of two tunnels: from the start,
// not any more, and again. Each is asked from what works, also over a connection
// that is open, and never from another address before a check.
func TestFirewallForOneTunnel(t *testing.T) {
	blocked, open := startVayDNS(t), startVayDNS(t)
	var firewall atomic.Bool
	firewall.Store(true)
	r := startWithSources(t, []Route{
		{Domain: "b.example.com", Backend: blocked, TCP: true, TellsApart: always},
		{Domain: "o.example.com", Backend: open, TCP: true, TellsApart: always},
	}, func(_ string, from netip.Addr, to netip.AddrPort) bool {
		return from == localhost || to.String() != blocked || !firewall.Load()
	})
	a := startAsker(t, r, "127.50.1.1")
	if from := a.overUDP(t, "a.b.example.com"); from != "127.0.0.1" {
		t.Errorf("asked from %s before a check", from)
	}
	for _, work := range []bool{false, true, false} {
		firewall.Store(!work)
		r.waitForSources(t, blocked, work)
		r.waitForSources(t, open, true)
		if udp, tcp := a.overUDP(t, "a.b.example.com"), a.overTCP(t, "a.b.example.com"); udp != tcp || (udp != "127.0.0.1") != work {
			t.Errorf("sources work: %v, but the tunnel is asked from %s over UDP and %s over TCP", work, udp, tcp)
		}
		if udp := a.overUDP(t, "a.o.example.com"); udp == "127.0.0.1" {
			t.Error("the other tunnel is asked from 127.0.0.1")
		}
	}
}

// The program of a tunnel is replaced by a newer one and back, while the router
// runs. An old one is asked as ever, and not checked.
func TestVersionOfTunnelChanges(t *testing.T) {
	tunnel := startVayDNS(t)
	var isNew, isKnown atomic.Bool
	var checks atomic.Int32
	isKnown.Store(true)
	r := startWithSources(t, []Route{{Domain: "t.example.com", Backend: tunnel, TCP: true, TellsApart: func() (yes, known bool) {
		return isNew.Load(), isKnown.Load()
	}}}, func(network string, from netip.Addr, to netip.AddrPort) bool {
		checks.Add(1)
		return asks(network, from, to)
	})
	a := startAsker(t, r, "127.50.1.1")
	time.Sleep(50 * time.Millisecond)
	if n := checks.Load(); n != 0 {
		t.Errorf("an old tunnel was asked %d times", n)
	}
	for _, work := range []bool{false, true, false, true} {
		isNew.Store(work)
		r.waitForSources(t, tunnel, work)
		if udp, tcp := a.overUDP(t, "a.t.example.com"), a.overTCP(t, "a.t.example.com"); udp != tcp || (udp != "127.0.0.1") != work {
			t.Errorf("new: %v, but the tunnel is asked from %s over UDP and %s over TCP", work, udp, tcp)
		}
	}
	isNew.Store(false) // as while none runs
	isKnown.Store(false)
	time.Sleep(50 * time.Millisecond)
	if !r.backends[tunnel].sources.work.Load() {
		t.Error("asked from 127.0.0.1 while no program runs")
	}
}

func TestCheckSources(t *testing.T) {
	const always = 1 << 10
	type fails struct{ udp, localUDP, tcp, localTCP int } // how many times first
	for _, tt := range []struct {
		name        string
		fails       fails
		work, known bool
	}{
		{"all work", fails{}, true, true},
		{"UDP is blocked", fails{udp: always}, false, true},
		{"TCP is blocked", fails{tcp: always}, false, true},
		{"no TCP", fails{tcp: always, localTCP: always}, true, true},
		{"down", fails{always, always, always, always}, false, false},
		{"two in a row are lost", fails{udp: 2, tcp: 2}, true, true},
		{"all are lost at once", fails{udp: 1, localUDP: 1}, false, false},
		{"only 127.0.0.1 is lost", fails{localUDP: always, localTCP: always}, true, true},
	} {
		r := NewRouter("", nil, "")
		b := &backend{sources: &sources{}}
		var mu sync.Mutex
		left := map[string]*int{"udp": &tt.fails.udp, "udp local": &tt.fails.localUDP, "tcp": &tt.fails.tcp, "tcp local": &tt.fails.localTCP}
		r.asks = func(network string, from netip.Addr, _ netip.AddrPort) bool {
			mu.Lock()
			defer mu.Unlock()
			if from == localhost {
				network += " local"
			}
			*left[network]--
			return *left[network] < 0
		}
		if work, known := r.checkSources(b); work != tt.work || known != tt.known {
			t.Errorf("%s: work %v, known %v, want %v, %v", tt.name, work, known, tt.work, tt.known)
		}
	}
}

// While a tunnel is down, nothing changes: at first it is asked from 127.0.0.1,
// and later from where it was.
func TestSourcesOfTunnelThatIsDown(t *testing.T) {
	tunnel := startVayDNS(t)
	var up atomic.Bool
	var checks atomic.Int32
	r := startWithSources(t, []Route{{Domain: "t.example.com", Backend: tunnel, TCP: true, TellsApart: always}}, func(string, netip.Addr, netip.AddrPort) bool {
		checks.Add(1)
		return up.Load()
	})
	a := startAsker(t, r, "127.50.1.1")
	for _, work := range []bool{false, true} {
		up.Store(work)
		r.waitForSources(t, tunnel, work)
		up.Store(false)
		n := checks.Load()
		waitFor(t, "more checks", func() bool { return checks.Load() > n+10 })
		if from := a.overUDP(t, "a.t.example.com"); (from != "127.0.0.1") != work {
			t.Errorf("sources worked: %v, but the tunnel is asked from %s", work, from)
		}
	}
}

// A tunnel that has just started does not wait long for the next check.
func TestTunnelThatIsDownIsCheckedSoon(t *testing.T) {
	needSources(t)
	const interval = 2500 * time.Millisecond
	checked := make(chan time.Time, 100)
	startRouter(t, []Route{{Domain: "t.example.com", Backend: startVayDNS(t), TCP: true, TellsApart: func() (yes, known bool) {
		checked <- time.Now()
		return false, false
	}}}, func(r *Router) { r.sourceCheck = interval })
	first := <-checked
	if wait := (<-checked).Sub(first); wait >= interval {
		t.Errorf("checked again after %s", wait)
	}
}

// Where a second socket is not possible, the tunnel is asked as others are.
func TestNoSocketForSources(t *testing.T) {
	tunnel := startVayDNS(t)
	r := startRouter(t, []Route{{Domain: "t.example.com", Backend: tunnel, TCP: true, TellsApart: always}}, func(r *Router) { r.loopback = "none" })
	if r.backends[tunnel].sources != nil {
		t.Error("the tunnel has sources")
	}
	if from := string(ask(t, client(t, r), 1, "a.t.example.com")[len(query(1, "a.t.example.com")):]); from != "127.0.0.1" {
		t.Errorf("asked from %s", from)
	}
}

// A query that cannot be sent, as an earlier one came back, takes that one from
// the same socket.
func TestReturnedToSocketOfSources(t *testing.T) {
	needSources(t)
	closed := startBackend(t, "", false)
	closed.conn.Close()
	b, err := dialBackend(closed.addr())
	if err != nil {
		t.Fatal(err)
	}
	defer b.conn.Close()
	if b.sources, err = newSources(b, loopback, always); err != nil {
		t.Fatal(err)
	}
	defer b.sources.conn.Close()
	b.sources.work.Store(true)
	r := NewRouter("", nil, "") // not started, so that nothing else reads the sockets
	for range 3 {
		q := query(1, "a.t.example.com")
		_, question, _ := questionKey(q)
		r.ask(b, q, pendingQuery{client: &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1)}, question: question})
	}
	if b.pending != 1 {
		t.Errorf("%d queries are pending, want only the last one", b.pending)
	}
}

// A stop does not wait for a check.
func TestStopDuringCheck(t *testing.T) {
	started, end := make(chan struct{}, 10), make(chan struct{})
	defer close(end)
	r := startWithSources(t, []Route{{Domain: "t.example.com", Backend: startVayDNS(t), TCP: true, TellsApart: always}}, func(string, netip.Addr, netip.AddrPort) bool {
		started <- struct{}{}
		<-end
		return false
	})
	<-started
	stopped := make(chan struct{})
	go func() { r.Stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Error("Stop waits")
	}
}

func TestAsks(t *testing.T) {
	needSources(t)
	addr := func(s string) netip.AddrPort { return netip.MustParseAddrPort(s) }
	both, closed := addr(startVayDNS(t)), addr(startVayDNS(t))
	udpOnly := startBackend(t, "", false)
	elsewhere := netip.MustParseAddr("192.0.2.1") // of no interface, so nothing can be sent from it
	for _, tt := range []struct {
		name     string
		from     netip.Addr
		to       netip.AddrPort
		udp, tcp bool
	}{
		{"127.0.0.1", localhost, both, true, true},
		{"another", checkedSource, both, true, true},
		{"none of this host", elsewhere, both, false, false},
		{"no TCP", checkedSource, addr(udpOnly.addr()), true, false},
		{"nothing listens", checkedSource, netip.AddrPortFrom(netip.MustParseAddr("127.0.0.2"), closed.Port()), false, false},
	} {
		if udp, tcp := asks("udp", tt.from, tt.to), asks("tcp", tt.from, tt.to); udp != tt.udp || tcp != tt.tcp {
			t.Errorf("%s: UDP %v, TCP %v, want %v, %v", tt.name, udp, tcp, tt.udp, tt.tcp)
		}
	}
	// A closed port is noticed at once, not after the timeout.
	for tries := 1; ; tries++ {
		start := time.Now()
		asks("udp", checkedSource, netip.AddrPortFrom(netip.MustParseAddr("127.0.0.2"), closed.Port()))
		if wait := time.Since(start); wait < 400*time.Millisecond {
			break
		} else if tries == 3 {
			t.Errorf("a closed port took %s", wait)
			break
		}
	}
}

// After a query over TCP, VayDNS tells all resolvers with that address to use
// it. A check must not do that.
func TestCheckSendsNoQueryOverTCP(t *testing.T) {
	needSources(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if !asks("tcp", localhost, ln.Addr().(*net.TCPAddr).AddrPort()) {
		t.Fatal("no connection")
	}
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if n, err := conn.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		t.Errorf("read %d bytes, %v, want none", n, err)
	}
}

// A query over TCP that goes on over UDP, as the tunnel does not accept TCP, has
// the address of its network too.
func TestTCPToUDPFromAddressOfNetwork(t *testing.T) {
	needSources(t)
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	go answerWithAddress(conn)
	tunnel := conn.LocalAddr().String()
	r := startWithSources(t, []Route{{Domain: "t.example.com", Backend: tunnel, TCP: true, TellsApart: always}}, asks)
	r.waitForSources(t, tunnel, true)
	a := startAsker(t, r, "127.50.1.1")
	if udp, tcp := a.overUDP(t, "a.t.example.com"), a.overTCP(t, "a.t.example.com"); udp != tcp || udp == "127.0.0.1" {
		t.Errorf("asked from %s, and for a query over TCP from %s", udp, tcp)
	}
}

// Only the tunnel can answer, although other programs on this server can reach
// the socket.
func TestStrangersCannotAnswer(t *testing.T) {
	b := startBackend(t, "", true)
	r := startWithSources(t, []Route{{Domain: "t.example.com", Backend: b.addr(), TellsApart: always}}, func(string, netip.Addr, netip.AddrPort) bool { return true })
	r.waitForSources(t, b.addr(), true)
	s := r.backends[b.addr()].sources
	c := client(t, r)
	q := query(1, "a.t.example.com")
	c.Write(q)
	var id uint16
	waitFor(t, "the query", func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		if len(b.ids) > 0 {
			id = b.ids[0]
		}
		return len(b.ids) > 0
	})
	to := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: s.conn.LocalAddr().(*net.UDPAddr).Port}
	answer := func(tag string) []byte { return append(query(id, "a.t.example.com"), tag...) }
	for _, from := range []*net.UDPAddr{{IP: net.IPv4(127, 0, 0, 1)}, {IP: net.IPv4(127, 0, 0, 2), Port: int(s.to.Port())}} {
		stranger, err := net.DialUDP("udp", from, to)
		if err != nil {
			t.Fatal(err)
		}
		defer stranger.Close()
		stranger.Write(answer("forged"))
	}
	b.conn.WriteToUDP(answer("real"), to)
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, MaxPacketSize)
	if n, err := c.Read(buf); err != nil || string(buf[len(q):n]) != "real" {
		t.Errorf("got %q, %v, want the answer of the tunnel", buf[:n], err)
	}
}

func TestSourceAddr(t *testing.T) {
	for n, want := range map[uint32]string{0: "127.1.0.1", 255: "127.1.255.1", 256: "127.2.0.1", numSources - 1: "127.254.255.1", numSources: "127.1.0.1"} {
		if got := sourceAddr(n).String(); got != want {
			t.Errorf("%d: %s, want %s", n, got, want)
		}
	}
	// Checks use a /24 that no network of resolvers has.
	checks := netip.PrefixFrom(checkedSource, 24)
	for n := range uint32(numSources) {
		if checks.Contains(sourceAddr(n)) {
			t.Fatalf("%s is in the network of the checks", sourceAddr(n))
		}
	}
	if checks.Contains(localhost) {
		t.Error("127.0.0.1 is in the network of the checks")
	}
}

func TestSources(t *testing.T) {
	s := newSourceTable()
	network := func(i int) netip.Prefix {
		return netip.PrefixFrom(netip.AddrFrom4([4]byte{10, byte(i >> 8), byte(i), 0}), 24)
	}
	seen := make(map[netip.Prefix]bool)
	addrs := make([]netip.Addr, maxSources)
	for i := range addrs {
		addrs[i] = s.of(network(i), time.Duration(i))
		seen[netip.PrefixFrom(addrs[i], 24).Masked()] = true
		if !addrs[i].IsLoopback() || addrs[i].As4()[1] == 0 {
			t.Fatalf("network %d has the address %s", i, addrs[i])
		}
	}
	if len(seen) != maxSources {
		t.Fatalf("%d networks have addresses in %d", maxSources, len(seen))
	}

	// Networks in use keep theirs, and new ones get none, however many ask.
	now := sourceIdle - 1
	for i := range 3 * maxSources {
		if got := s.of(network(maxSources+i), now); got != localhost {
			t.Fatalf("a new network got %s, want 127.0.0.1", got)
		}
	}
	for i := range addrs {
		if i == 1 || i == 3 {
			continue
		}
		if got := s.of(network(i), now); got != addrs[i] {
			t.Fatalf("network %d has the address %s, before %s", i, got, addrs[i])
		}
	}
	// Those that have not asked for long lose theirs, the longest first.
	now = 3 + sourceIdle
	for i, want := range []netip.Addr{addrs[1], addrs[3], localhost, localhost} {
		if got := s.of(network(maxSources+i), now); got != want {
			t.Errorf("new network %d got %s, want %s", i, got, want)
		}
	}
	if got := s.of(network(1), now); got != localhost {
		t.Errorf("a network whose address is taken got %s", got)
	}
	if len(s.byNetwork) != maxSources || s.order.Len() != maxSources {
		t.Errorf("%d networks and %d addresses, want %d", len(s.byNetwork), s.order.Len(), maxSources)
	}
}

// After a restart of the router, a tunnel still remembers the networks.
func TestSourcesDifferBetweenRuns(t *testing.T) {
	network := netip.MustParsePrefix("192.0.2.0/24")
	first := newSourceTable().of(network, 0)
	for range 5 {
		if n := newSourceTable().first; n >= numSources {
			t.Fatalf("starts at %d, so that the numbers of a full table could wrap", n)
		}
		if newSourceTable().of(network, 0) != first {
			return
		}
	}
	t.Errorf("always %s", first)
}

// VayDNS counts a /24 or a /48 as one network.
func TestNetworksOfResolvers(t *testing.T) {
	r := NewRouter("", nil, "")
	b := &backend{sources: &sources{sourceTable: newSourceTable()}}
	b.sources.work.Store(true)
	for _, tt := range []struct {
		a, b string
		same bool
	}{
		{"192.0.2.1", "192.0.2.254", true},
		{"192.0.2.1", "192.0.3.1", false},
		{"192.0.2.1", "::ffff:192.0.2.7", true},
		{"::ffff:192.0.2.1", "::ffff:192.0.3.1", false},
		{"2001:db8:1::1", "2001:db8:1:ffff::1", true},
		{"2001:db8:1::1", "2001:db8:2::1", false},
		{"fe80::1%lo", "fe80::2%lo", true},
	} {
		udp := net.UDPAddrFromAddrPort(netip.AddrPortFrom(netip.MustParseAddr(tt.a), 1))
		tcp := net.TCPAddrFromAddrPort(netip.AddrPortFrom(netip.MustParseAddr(tt.b), 2))
		if a, b := r.sourceFor(b, udp), r.sourceFor(b, tcp); (a == b) != tt.same || a == localhost || b == localhost {
			t.Errorf("%s has %s and %s has %s, want the same: %v", tt.a, a, tt.b, b, tt.same)
		}
	}
}

// A connection to a tunnel lasts longer than sourceIdle, so each query over it
// keeps the address in use.
func TestQueryOverTCPKeepsAddress(t *testing.T) {
	tunnel := startVayDNS(t)
	r := startWithSources(t, []Route{{Domain: "t.example.com", Backend: tunnel, TCP: true, TellsApart: always}}, asks)
	r.waitForSources(t, tunnel, true)
	a := startAsker(t, r, "127.50.1.1")
	a.overTCP(t, "a.t.example.com")
	s := r.backends[tunnel].sources
	used := func() time.Duration {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.order.Front().Value.(*source).used
	}
	before := used()
	a.overTCP(t, "a.t.example.com")
	if used() == before {
		t.Error("a query over the same connection does not count")
	}
}
