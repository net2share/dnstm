package dnsrouter

import (
	"encoding/binary"
	"fmt"
	"log"
	"math/rand/v2"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/net2share/dnstm/internal/ratelog"
)

const (
	// MaxPacketSize is the maximum DNS packet size we handle
	MaxPacketSize = 4096

	// DefaultTimeout is how long a forwarded query waits for its response
	// (expiry runs every second, so up to a second longer).
	DefaultTimeout = 5 * time.Second

	// maxPending is the most queries awaiting a response per backend: one per
	// transaction ID.
	maxPending = 1 << 16

	// readBuffer is what each UDP socket asks for. When many clients download
	// at once, the answers come in bursts, and what does not fit is lost. Linux
	// gives twice this, but at most twice net.core.rmem_max. More would make
	// every answer late in a flood.
	readBuffer = 512 << 10
)

// Route defines a domain suffix to backend mapping.
type Route struct {
	Domain  string // Domain suffix to match (e.g., "example.com")
	Backend string // Backend address (e.g., "127.0.0.1:5310")
	TCP     bool   // The backend may also take queries over TCP

	// TellsApart reports whether the backend that runs at the moment tells
	// resolvers apart by their address, if that is known. Then it is asked from
	// an address of its own for each network of them. nil means never.
	TellsApart func() (yes, known bool)
}

// Router forwards DNS queries to backends by domain suffix.
//
// Each backend has one socket, and another one if it may tell resolvers apart
// (sources.go). A query's transaction ID is rewritten to one the router assigns
// for that backend and restored on the response, so no goroutine, buffer or
// socket is held per query. Pending queries live in a
// fixed table of maxPending slots indexed by the assigned ID, linked in the
// order they were sent. Freed IDs are reused last; only when every ID is
// pending is the oldest query dropped for a new one. A flood of stray
// queries to a silent backend (slipstream ignores what it cannot decode)
// therefore costs fixed memory and cannot crowd out newer queries. An
// answer with a question must match its query's, so a late answer to a
// reused ID is not passed to the wrong client.
//
// Queries over TCP go to a backend that speaks TCP over a connection of
// their own, and to the others through the same table as those over UDP.
type Router struct {
	listenAddr     string
	routes         []Route
	defaultBackend string
	timeout        time.Duration
	epoch          time.Time // deadlines count from here, on the monotonic clock

	conn     *net.UDPConn
	tcp      net.Listener // nil if the TCP port is taken
	backends map[string]*backend
	done     chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup

	sourceCheck time.Duration // sourceCheck, except in tests
	asks        asksFunc      // asks, except in tests
	loopback    string        // loopback, except in tests

	streamIdle   time.Duration // streamIdleTimeout, except in tests
	streamWrite  time.Duration // streamWriteTimeout, except in tests
	maxUpstreams int64         // maxUpstreams, except in tests
	upstreams    atomic.Int64  // connections to tunnels

	mayAnswer  [len(ownPerSecond)]atomic.Int64 // how many more of its own answers it may send over UDP in this second
	ownAnswers chan ownUDPAnswer               // those over UDP

	streamsMu   sync.Mutex
	streams     map[*stream]struct{}
	streamsFrom map[netip.Prefix]int // how many of them each resolver has

	queriesTotal atomic.Uint64
	errorsTotal  atomic.Uint64
	logs         ratelog.Logger
}

// pendingQuery is a forwarded query awaiting its response. A free slot has
// neither client nor stream.
type pendingQuery struct {
	client     *net.UDPAddr  // who asked over UDP
	stream     *stream       // or over TCP
	question   uint64        // questionKey of the query
	deadline   time.Duration // since the router's epoch
	id         uint16        // the client's transaction ID
	prev, next uint16        // neighbours in send order, while pending
}

// backend is the shared socket to one tunnel and its pending queries, also of
// the socket in sources.
type backend struct {
	addr string
	conn *net.UDPConn
	tcp  bool // it may also take queries over TCP

	sources *sources // the other addresses to ask it from; nil if there are none

	tcpAfter atomic.Int64 // try TCP again then, since the router's epoch

	closedSince atomic.Int64 // when a query first came back since the tunnel last answered, since the router's epoch; 0 if none did
	returnedMu  sync.Mutex
	returned    []byte // holds a query that came back

	mu         sync.Mutex
	slots      []pendingQuery // indexed by the transaction ID the router assigned
	free       []uint16       // FIFO ring of free IDs
	freeHead   int
	freeLen    int
	head, tail uint16 // oldest and newest pending query, if pending > 0
	pending    int    // pending + freeLen == maxPending
}

// NewRouter creates a new DNS router. Routes are matched longest suffix
// first, so t.example.com is not shadowed by example.com.
func NewRouter(listenAddr string, routes []Route, defaultBackend string) *Router {
	sorted := make([]Route, len(routes))
	for i, rt := range routes {
		rt.Domain = strings.TrimSuffix(strings.ToLower(rt.Domain), ".")
		sorted[i] = rt
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		return strings.Count(sorted[i].Domain, ".") > strings.Count(sorted[j].Domain, ".")
	})
	return &Router{
		listenAddr:     listenAddr,
		routes:         sorted,
		defaultBackend: defaultBackend,
		timeout:        DefaultTimeout,
		epoch:          time.Now(),
		streamIdle:     streamIdleTimeout,
		streamWrite:    streamWriteTimeout,
		maxUpstreams:   maxUpstreams,
		sourceCheck:    sourceCheck,
		asks:           asks,
		loopback:       loopback,
		ownAnswers:     make(chan ownUDPAnswer, ownQueue),
		streams:        make(map[*stream]struct{}),
		streamsFrom:    make(map[netip.Prefix]int),
	}
}

// SetTimeout sets the upstream query timeout.
func (r *Router) SetTimeout(timeout time.Duration) {
	r.timeout = timeout
}

// Start starts the DNS router.
func (r *Router) Start() error {
	if r.done != nil {
		return fmt.Errorf("a router can be started only once")
	}
	addr, err := net.ResolveUDPAddr("udp", r.listenAddr)
	if err != nil {
		return fmt.Errorf("failed to resolve address: %w", err)
	}

	r.backends = make(map[string]*backend)
	for _, rt := range r.routes {
		if _, ok := r.backends[rt.Backend]; ok {
			continue
		}
		b, err := dialBackend(rt.Backend)
		if err != nil {
			r.closeBackends()
			return err
		}
		b.tcp = rt.TCP
		if rt.TellsApart != nil {
			if b.sources, err = newSources(b, r.loopback, rt.TellsApart); err != nil {
				log.Printf("[dnsrouter] Asking %s only from 127.0.0.1: %v", rt.Backend, err)
			}
		}
		r.backends[rt.Backend] = b
	}

	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		r.closeBackends()
		return fmt.Errorf("failed to listen: %w", err)
	}
	r.conn = conn
	conn.SetReadBuffer(readBuffer) // if that is refused, it works as before
	// The same port, also if it was chosen above. Tunnels work without TCP,
	// so another program that holds the port is no reason to stop.
	tcp, err := net.Listen("tcp", net.JoinHostPort(host(r.listenAddr), strconv.Itoa(conn.LocalAddr().(*net.UDPAddr).Port)))
	if err != nil {
		log.Printf("[dnsrouter] No queries over TCP: %v", err)
	} else {
		r.tcp = tcp
	}
	r.done = make(chan struct{})

	for _, b := range r.backends {
		r.wg.Add(1)
		go r.readResponses(b, b.conn)
		if b.sources != nil {
			r.wg.Add(1)
			go r.readResponses(b, b.sources.conn)
			go r.watchSources(b) // a check may take seconds, so Stop does not wait for it
		}
	}
	r.allowOwnAnswers()
	r.wg.Add(3)
	go r.sendOwnAnswers()
	go r.serve()
	go r.expirePending()
	if r.tcp != nil {
		r.wg.Add(1)
		go r.serveTCP()
	}

	log.Printf("[dnsrouter] Listening on %s", r.listenAddr)
	return nil
}

// Stop stops the DNS router. It is safe to call more than once.
func (r *Router) Stop() error {
	if r.done == nil {
		return nil
	}
	r.stopOnce.Do(func() {
		close(r.done)
		r.conn.Close()
		if r.tcp != nil {
			r.tcp.Close()
		}
		r.closeStreams()
		r.closeBackends()
		r.wg.Wait()
		log.Printf("[dnsrouter] Stopped")
	})
	return nil
}

func (r *Router) closeBackends() {
	for _, b := range r.backends {
		b.conn.Close()
		if b.sources != nil {
			b.sources.conn.Close()
		}
	}
}

func (r *Router) stopping() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

// host returns the host of a listen address, "" if it names none.
func host(addr string) string {
	h, _, _ := net.SplitHostPort(addr)
	return h
}

func dialBackend(addr string) (*backend, error) {
	udpAddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve backend %s: %w", addr, err)
	}
	conn, err := net.DialUDP("udp", nil, udpAddr)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to backend %s: %w", addr, err)
	}
	conn.SetReadBuffer(readBuffer)
	keepReturned(conn)
	return newBackend(addr, conn), nil
}

// newBackend returns a backend whose IDs are handed out from a random
// start, so they differ between runs.
func newBackend(addr string, conn *net.UDPConn) *backend {
	b := &backend{
		addr:    addr,
		conn:    conn,
		slots:   make([]pendingQuery, maxPending),
		free:    make([]uint16, maxPending),
		freeLen: maxPending,
	}
	base := uint16(rand.Uint32())
	for i := range b.free {
		b.free[i] = base + uint16(i)
	}
	return b
}

// serve reads queries and forwards them. It never blocks on a backend.
func (r *Router) serve() {
	defer r.wg.Done()
	buf := make([]byte, MaxPacketSize)
	for {
		n, client, err := r.conn.ReadFromUDP(buf)
		if err != nil {
			if r.stopping() {
				return
			}
			r.logs.Printf("read", "[dnsrouter] Read error: %v", err)
			continue
		}
		r.queriesTotal.Add(1)
		r.forward(buf[:n], client)
	}
}

// forward sends one query to its backend.
func (r *Router) forward(packet []byte, client *net.UDPAddr) {
	b, question, own := r.route(packet)
	switch {
	case b != nil:
		r.ask(b, packet, pendingQuery{client: client, question: question})
	case own != drop:
		r.answerUDP(packet, own, client)
	}
}

// route returns the backend for a query and its questionKey. Without one, own
// says what the router answers itself.
func (r *Router) route(packet []byte) (b *backend, question uint64, own ownAnswer) {
	// Only standard queries: forwarding responses (QR set) or other opcodes
	// would let anyone pin pending slots on backends that ignore them.
	if len(packet) >= dnsHeaderSize && (packet[2]&0x80 != 0 || (packet[2]>>3)&0x0f != 0) {
		r.errorsTotal.Add(1)
		r.logs.Printf("notquery", "[dnsrouter] Dropping a packet that is not a standard query")
		return nil, 0, drop
	}
	name, question, err := questionKey(packet)
	if err != nil {
		r.errorsTotal.Add(1)
		r.logs.Printf("parse", "[dnsrouter] Dropping malformed query: %v", err)
		return nil, 0, drop
	}
	if b = r.backendFor(name); b != nil {
		return b, question, drop
	}
	if r.isAboveTunnel(name) {
		return nil, question, noData
	}
	r.errorsTotal.Add(1)
	r.logs.Printf("route", "[dnsrouter] Refusing a query, as no enabled tunnel has its domain: %q", name)
	return nil, question, refuse
}

// ask sends a query to its backend over UDP under a router-assigned ID. pq
// says who asked and what.
func (r *Router) ask(b *backend, packet []byte, pq pendingQuery) {
	pq.id = binary.BigEndian.Uint16(packet)
	pq.deadline = time.Since(r.epoch) + r.timeout
	from := r.sourceFor(b, pq.resolver())
	id, evicted := b.register(pq)
	if evicted {
		r.errorsTotal.Add(1)
		r.logs.Printf("full "+b.addr, "[dnsrouter] %s: %d queries pending; dropping the oldest", b.addr, maxPending)
	}
	binary.BigEndian.PutUint16(packet, id)
	conn, err := b.write(packet, from)
	for tries := 0; err != nil && tries < 3 && !r.stopping(); tries++ {
		// It is about an earlier query, and this one was not sent.
		r.refuseReturned(b, conn)
		_, err = b.write(packet, from)
	}
	if err != nil {
		b.take(id, pq.question)
		if r.stopping() {
			return
		}
		r.errorsTotal.Add(1)
		r.logs.Printf("send "+b.addr, "[dnsrouter] Forward error to %s: %v", b.addr, err)
	}
}

// resolver returns the address of who asked.
func (pq *pendingQuery) resolver() net.Addr {
	if pq.stream != nil {
		return pq.stream.conn.RemoteAddr()
	}
	return pq.client
}

// write sends a query from an address, and returns the socket for it.
func (b *backend) write(query []byte, from netip.Addr) (conn *net.UDPConn, err error) {
	if from == localhost {
		_, err = b.conn.Write(query)
		return b.conn, err
	}
	_, _, err = b.sources.conn.WriteMsgUDPAddrPort(query, sendFrom(from), b.sources.to)
	return b.sources.conn, err
}

// backendFor returns the backend of the longest route matching name, or nil
// when none matches (the query is refused). defaultBackend is kept for
// display and mode-switching state only, not for routing.
func (r *Router) backendFor(name string) *backend {
	for _, route := range r.routes {
		if MatchDomainSuffix(name, route.Domain) {
			return r.backends[route.Backend]
		}
	}
	return nil
}

// readResponses relays the responses that reach one of a backend's sockets to
// the clients that asked.
func (r *Router) readResponses(b *backend, conn *net.UDPConn) {
	defer r.wg.Done()
	buf := make([]byte, MaxPacketSize)
	for {
		n, from, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			if r.stopping() {
				return
			}
			// ECONNREFUSED while the tunnel is down or restarting.
			r.refuseReturned(b, conn)
			r.logs.Printf("recv "+b.addr, "[dnsrouter] Backend %s: %v", b.addr, err)
			continue
		}
		if n < dnsHeaderSize || conn != b.conn && from != b.sources.to {
			continue
		}
		// An answer without a parsable question is matched by ID alone.
		_, question, _ := questionKey(buf[:n])
		pq, ok := b.take(binary.BigEndian.Uint16(buf), question)
		if !ok {
			continue // expired, unknown, or a late answer to a reused ID
		}
		b.closedSince.Store(0)
		binary.BigEndian.PutUint16(buf, pq.id)
		if pq.stream != nil {
			r.answer(pq.stream, append(binary.BigEndian.AppendUint16(make([]byte, 0, 2+n), uint16(n)), buf[:n]...))
			continue
		}
		if _, err := r.conn.WriteToUDP(buf[:n], pq.client); err != nil {
			if r.stopping() {
				return
			}
			r.errorsTotal.Add(1)
			r.logs.Printf("write", "[dnsrouter] Write error: %v", err)
		}
	}
}

// expirePending drops queries whose response did not arrive in time. A
// silent backend is normal for stray traffic, so expiries are counted, not
// logged.
func (r *Router) expirePending() {
	defer r.wg.Done()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.done:
			return
		case <-ticker.C:
			r.allowOwnAnswers()
			now := time.Since(r.epoch)
			for _, b := range r.backends {
				r.errorsTotal.Add(uint64(b.expire(now)))
			}
		}
	}
}

// register records a query and returns the transaction ID to send it
// under: the ID freed longest ago, or, when every ID is pending, the oldest
// query's, which is dropped (evicted is true).
func (b *backend) register(pq pendingQuery) (id uint16, evicted bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.freeLen == 0 {
		id, evicted = b.head, true
		b.unlink(id)
	} else {
		id = b.free[b.freeHead]
		b.freeHead = (b.freeHead + 1) % maxPending
		b.freeLen--
	}
	b.slots[id] = pq
	b.append(id)
	return id, evicted
}

// take removes and returns the query sent under id. An answer whose
// question differs from the query's (a late answer to an ID that has been
// reused) is not taken; question 0 (none in the answer) matches any.
func (b *backend) take(id uint16, question uint64) (pendingQuery, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.slots[id]
	if s.client == nil && s.stream == nil || question != 0 && s.question != question {
		return pendingQuery{}, false
	}
	b.release(id)
	return s, true
}

// expire drops pending queries whose deadline has passed. Send order is
// deadline order, so it stops at the first query still in time.
func (b *backend) expire(now time.Duration) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for b.pending > 0 && b.slots[b.head].deadline <= now {
		b.release(b.head)
		n++
	}
	return n
}

// release frees a pending query's slot and queues its ID for reuse.
func (b *backend) release(id uint16) {
	b.unlink(id)
	b.free[(b.freeHead+b.freeLen)%maxPending] = id
	b.freeLen++
}

// append adds the query in slot id as the newest pending one.
func (b *backend) append(id uint16) {
	if b.pending == 0 {
		b.head = id
	} else {
		b.slots[b.tail].next = id
		b.slots[id].prev = b.tail
	}
	b.tail = id
	b.pending++
}

// unlink removes the query in slot id from the pending list and clears it.
func (b *backend) unlink(id uint16) {
	s := &b.slots[id]
	switch {
	case b.pending == 1:
	case id == b.head:
		b.head = s.next
	case id == b.tail:
		b.tail = s.prev
	default:
		b.slots[s.prev].next = s.next
		b.slots[s.next].prev = s.prev
	}
	*s = pendingQuery{}
	b.pending--
}

// Stats returns router statistics.
func (r *Router) Stats() (queries, errors uint64) {
	return r.queriesTotal.Load(), r.errorsTotal.Load()
}

// GetRoutes returns the configured routes.
func (r *Router) GetRoutes() []Route {
	return r.routes
}

// GetDefaultBackend returns the default backend.
func (r *Router) GetDefaultBackend() string {
	return r.defaultBackend
}

// BackendStats returns the number of pending queries per backend.
func (r *Router) BackendStats() map[string]int {
	stats := make(map[string]int)
	for addr, b := range r.backends {
		b.mu.Lock()
		stats[addr] = b.pending
		b.mu.Unlock()
	}
	return stats
}
