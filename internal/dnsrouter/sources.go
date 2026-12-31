package dnsrouter

import (
	"container/list"
	"log"
	"math/rand/v2"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"
)

// VayDNS remembers what each network of resolvers can do, such as large answers
// or TCP. Asked from 127.0.0.1 alone, it takes all of them for one, and holds
// the limits of the weakest against the others. So it is asked from a loopback
// address of its own for each network.
const (
	// maxSources is the most networks per tunnel with an address of their own.
	// Each takes about 200 bytes here, and VayDNS remembers four times as many.
	maxSources = 4096

	// sourceIdle is how long a network has not asked before a new one may get
	// its address. By then, VayDNS has forgotten whether it can use TCP. For an
	// hour it remembers whether it asks for short names first, and takes minutes
	// to correct that. If no network is idle that long, as in a flood from forged
	// addresses, new ones share 127.0.0.1.
	sourceIdle = 10 * time.Minute

	// sourceCheck is how often to check that a tunnel answers such addresses.
	sourceCheck = 5 * time.Second

	// sourceTries is how many times in a row it has to answer only 127.0.0.1
	// until it is asked only from there. On a busy server, single packets are
	// lost.
	sourceTries = 3

	// loopback is the interface that other hosts cannot reach.
	loopback = "lo"
)

var (
	localhost = netip.AddrFrom4([4]byte{127, 0, 0, 1})

	// checkedSource is the address that checks use. No network has it, so that
	// they do not change what VayDNS knows of one.
	checkedSource = netip.AddrFrom4([4]byte{127, 255, 0, 1})
)

// sources are the addresses that a tunnel is asked from.
type sources struct {
	conn       *net.UDPConn // for all of them: one each would cost a goroutine and a buffer each
	to         netip.AddrPort
	tellsApart func() (yes, known bool)

	// work is whether to use them: the version of the tunnel gains from it, and
	// it answers them. A firewall may let only 127.0.0.1 through.
	work atomic.Bool

	*sourceTable
}

// newSources returns the sources of a tunnel. They are not in use before a
// check.
func newSources(b *backend, device string, tellsApart func() (yes, known bool)) (*sources, error) {
	conn, err := listenOn(device)
	if err != nil {
		return nil, err
	}
	conn.SetReadBuffer(readBuffer)
	keepReturned(conn)
	to := b.conn.RemoteAddr().(*net.UDPAddr).AddrPort()
	return &sources{conn: conn, to: to, tellsApart: tellsApart, sourceTable: newSourceTable()}, nil
}

// sourceTable is which network has which address.
type sourceTable struct {
	mu        sync.Mutex
	first     uint32                         // number of the first address
	byNetwork map[netip.Prefix]*list.Element // of *source
	order     list.List                      // the one used last at the end
}

type source struct {
	network netip.Prefix // of the resolvers
	addr    netip.Addr
	used    time.Duration // since the router's epoch
}

// newSourceTable returns an empty table. Its addresses start anywhere, so that
// after a restart of the router a tunnel does not take a network for another.
func newSourceTable() *sourceTable {
	return &sourceTable{first: rand.Uint32N(numSources), byNetwork: make(map[netip.Prefix]*list.Element)}
}

// of returns the address for a network of resolvers: 127.0.0.1 if it has to
// share that.
func (s *sourceTable) of(network netip.Prefix, now time.Duration) netip.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.byNetwork[network]
	switch oldest := s.order.Front(); {
	case e != nil:
	case len(s.byNetwork) < maxSources:
		e = s.order.PushBack(&source{addr: sourceAddr(s.first + uint32(len(s.byNetwork)))})
	case now-oldest.Value.(*source).used >= sourceIdle:
		e = oldest
		delete(s.byNetwork, e.Value.(*source).network)
	default:
		return localhost
	}
	src := e.Value.(*source)
	src.network, src.used = network, now
	s.byNetwork[network] = e
	s.order.MoveToBack(e)
	return src.addr
}

// numSources is how many addresses sourceAddr has.
const numSources = 254 << 8

// sourceAddr returns the address with a number, from 127.1.0.1 to
// 127.254.255.1. Each is in a /24 of its own, as VayDNS looks at no more.
func sourceAddr(n uint32) netip.Addr {
	n %= numSources
	return netip.AddrFrom4([4]byte{127, byte(1 + n>>8), byte(n), 1})
}

// sourceFor returns the address to ask a tunnel from for a resolver.
func (r *Router) sourceFor(b *backend, resolver net.Addr) netip.Addr {
	if b.sources == nil || !b.sources.work.Load() {
		return localhost
	}
	return b.sources.of(prefixOf(resolver, 24, 48), time.Since(r.epoch)) // as VayDNS does
}

// watchSources finds out again and again whether to use a tunnel's sources, as
// the program of the tunnel and the firewall may change.
func (r *Router) watchSources(b *backend) {
	const usual = "only from 127.0.0.1"
	for last := usual; ; {
		how, wait := usual, r.sourceCheck
		work, known := b.sources.tellsApart()
		if work {
			if work, known = r.checkSources(b); work {
				how = "from an address of its own for each network of resolvers"
			} else {
				how += ", as it does not answer other loopback addresses; does a firewall drop them?"
			}
		}
		if r.stopping() {
			return
		}
		if !known {
			wait /= 5 // it is down, or about to start
		} else if b.sources.work.Store(work); how != last {
			log.Printf("[dnsrouter] Asking %s %s", b.addr, how)
			last = how
		}
		select {
		case <-r.done:
			return
		case <-time.After(wait):
		}
	}
}

// checkSources reports whether a tunnel can be asked from its sources, over
// UDP and TCP. That is not known if it does not answer 127.0.0.1 either.
func (r *Router) checkSources(b *backend) (work, known bool) {
	if work, known = r.compareSources("udp", b.sources.to); !work {
		return false, known
	}
	work, known = r.compareSources("tcp", b.sources.to)
	return work || !known, true // its TCP port may be taken
}

// compareSources reports whether a tunnel answers checkedSource. That is not
// known if it does not answer 127.0.0.1 either.
func (r *Router) compareSources(network string, to netip.AddrPort) (work, known bool) {
	for range sourceTries {
		if r.asks(network, checkedSource, to) {
			return true, true
		}
		if !r.asks(network, localhost, to) {
			return false, false
		}
	}
	return false, true
}

type asksFunc func(network string, from netip.Addr, to netip.AddrPort) bool

// asks reports whether the tunnel at to answers an address. Over UDP, VayDNS
// answers a query for a name that is not its own, too. Over TCP, a connection is
// enough: after a query, VayDNS would tell resolvers to use TCP.
func asks(network string, from netip.Addr, to netip.AddrPort) bool {
	const timeout = 500 * time.Millisecond
	if network == "tcp" {
		conn, err := dialFrom(from, to.String(), timeout)
		if err != nil {
			return false
		}
		conn.Close()
		return true
	}
	conn, err := listenOn(loopback)
	if err != nil {
		return false
	}
	defer conn.Close()
	keepReturned(conn) // Read ends at once then if the port is closed
	rootA := []byte{0, 1, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 1}
	conn.WriteMsgUDPAddrPort(rootA, sendFrom(from), to)
	conn.SetReadDeadline(time.Now().Add(timeout))
	_, err = conn.Read(make([]byte, 1))
	return err == nil
}

// dialFrom connects to a tunnel over TCP from an address.
func dialFrom(from netip.Addr, addr string, timeout time.Duration) (net.Conn, error) {
	d := net.Dialer{Timeout: timeout}
	if from != localhost {
		d.LocalAddr = net.TCPAddrFromAddrPort(netip.AddrPortFrom(from, 0))
		d.Control = choosePortLate
	}
	return d.Dial("tcp", addr)
}
