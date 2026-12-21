package dnsrouter

import (
	"encoding/binary"
	"fmt"
	"log"
	"math/rand/v2"
	"net"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// MaxPacketSize is the maximum DNS packet size we handle
	MaxPacketSize = 4096

	// DefaultTimeout is how long a forwarded query waits for its response.
	DefaultTimeout = 5 * time.Second

	// maxPending is the most queries awaiting a response per backend: one per
	// transaction ID.
	maxPending = 1 << 16

	// logInterval limits how often each kind of per-query problem is logged.
	logInterval = time.Minute
)

// Route defines a domain suffix to backend mapping.
type Route struct {
	Domain  string // Domain suffix to match (e.g., "example.com")
	Backend string // Backend address (e.g., "127.0.0.1:5310")
}

// Router forwards DNS queries to backends by domain suffix.
//
// Each backend has one socket. A query's transaction ID is rewritten to one
// the router allocates on that socket and restored on the response, so no
// goroutine, buffer or socket is held per query: a pending query is a small
// map entry, at most maxPending per backend, and a query that finds them all
// in use is dropped. Stray traffic to a silent backend (slipstream ignores
// queries it cannot decode) therefore costs bounded memory and expires.
type Router struct {
	listenAddr     string
	routes         []Route
	defaultBackend string
	timeout        time.Duration

	conn     *net.UDPConn
	backends map[string]*backend
	done     chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup

	queriesTotal atomic.Uint64
	errorsTotal  atomic.Uint64
	logs         logLimiter
}

// pendingQuery is a forwarded query awaiting its response.
type pendingQuery struct {
	client   *net.UDPAddr
	id       uint16 // the client's transaction ID
	deadline time.Time
}

// backend is the shared socket to one tunnel and its pending queries, keyed
// by the transaction ID the router assigned.
type backend struct {
	addr    string
	conn    *net.UDPConn
	mu      sync.Mutex
	pending map[uint16]pendingQuery
	nextID  uint16
}

// NewRouter creates a new DNS router. Routes are matched longest suffix
// first, so t.example.com is not shadowed by example.com.
func NewRouter(listenAddr string, routes []Route, defaultBackend string) *Router {
	sorted := make([]Route, len(routes))
	for i, rt := range routes {
		sorted[i] = Route{Domain: strings.TrimSuffix(strings.ToLower(rt.Domain), "."), Backend: rt.Backend}
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		return strings.Count(sorted[i].Domain, ".") > strings.Count(sorted[j].Domain, ".")
	})
	return &Router{
		listenAddr:     listenAddr,
		routes:         sorted,
		defaultBackend: defaultBackend,
		timeout:        DefaultTimeout,
	}
}

// SetTimeout sets the upstream query timeout.
func (r *Router) SetTimeout(timeout time.Duration) {
	r.timeout = timeout
}

// Start starts the DNS router.
func (r *Router) Start() error {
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
		r.backends[rt.Backend] = b
	}

	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		r.closeBackends()
		return fmt.Errorf("failed to listen: %w", err)
	}
	r.conn = conn
	r.done = make(chan struct{})

	for _, b := range r.backends {
		r.wg.Add(1)
		go r.readResponses(b)
	}
	r.wg.Add(2)
	go r.serve()
	go r.expirePending()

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
		r.closeBackends()
		r.wg.Wait()
		log.Printf("[dnsrouter] Stopped")
	})
	return nil
}

func (r *Router) closeBackends() {
	for _, b := range r.backends {
		b.conn.Close()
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

func dialBackend(addr string) (*backend, error) {
	udpAddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve backend %s: %w", addr, err)
	}
	conn, err := net.DialUDP("udp", nil, udpAddr)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to backend %s: %w", addr, err)
	}
	return &backend{
		addr:    addr,
		conn:    conn,
		pending: make(map[uint16]pendingQuery),
		nextID:  uint16(rand.Uint32()),
	}, nil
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
			r.logs.printf("read", "[dnsrouter] Read error: %v", err)
			continue
		}
		r.queriesTotal.Add(1)
		r.forward(buf[:n], client)
	}
}

// forward sends one query to its backend under a router-assigned ID.
func (r *Router) forward(packet []byte, client *net.UDPAddr) {
	name, err := ExtractQueryName(packet)
	if err != nil {
		r.errorsTotal.Add(1)
		r.logs.printf("parse", "[dnsrouter] Dropping malformed query: %v", err)
		return
	}
	b := r.backendFor(name)
	if b == nil {
		r.errorsTotal.Add(1)
		r.logs.printf("route", "[dnsrouter] No route for query: %s", name)
		return
	}
	id, ok := b.register(binary.BigEndian.Uint16(packet), client, time.Now().Add(r.timeout))
	if !ok {
		r.errorsTotal.Add(1)
		r.logs.printf("full "+b.addr, "[dnsrouter] %s: %d queries pending; dropping", b.addr, maxPending)
		return
	}
	binary.BigEndian.PutUint16(packet, id)
	if _, err := b.conn.Write(packet); err != nil {
		b.take(id)
		r.errorsTotal.Add(1)
		r.logs.printf("send "+b.addr, "[dnsrouter] Forward error to %s: %v", b.addr, err)
	}
}

// backendFor returns the backend of the longest route matching name, or nil
// when none matches (the query is dropped). defaultBackend is kept for
// display and mode-switching state only, not for routing.
func (r *Router) backendFor(name string) *backend {
	for _, route := range r.routes {
		if MatchDomainSuffix(name, route.Domain) {
			return r.backends[route.Backend]
		}
	}
	return nil
}

// readResponses relays a backend's responses to the clients that asked.
func (r *Router) readResponses(b *backend) {
	defer r.wg.Done()
	buf := make([]byte, MaxPacketSize)
	for {
		n, err := b.conn.Read(buf)
		if err != nil {
			if r.stopping() {
				return
			}
			// ECONNREFUSED while the tunnel is down or restarting.
			r.logs.printf("recv "+b.addr, "[dnsrouter] Backend %s: %v", b.addr, err)
			continue
		}
		if n < 2 {
			continue
		}
		pq, ok := b.take(binary.BigEndian.Uint16(buf))
		if !ok {
			continue // expired or unknown
		}
		binary.BigEndian.PutUint16(buf, pq.id)
		if _, err := r.conn.WriteToUDP(buf[:n], pq.client); err != nil {
			r.errorsTotal.Add(1)
			r.logs.printf("write", "[dnsrouter] Write error: %v", err)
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
		case now := <-ticker.C:
			for _, b := range r.backends {
				r.errorsTotal.Add(uint64(b.expire(now)))
			}
		}
	}
}

// register records a query and returns the transaction ID to send it under,
// or false when every ID is in use.
func (b *backend) register(clientID uint16, client *net.UDPAddr, deadline time.Time) (uint16, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.pending) >= maxPending {
		return 0, false
	}
	for {
		id := b.nextID
		b.nextID++
		if _, used := b.pending[id]; !used {
			b.pending[id] = pendingQuery{client: client, id: clientID, deadline: deadline}
			return id, true
		}
	}
}

// take removes and returns the query sent under id.
func (b *backend) take(id uint16) (pendingQuery, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	pq, ok := b.pending[id]
	if ok {
		delete(b.pending, id)
	}
	return pq, ok
}

func (b *backend) expire(now time.Time) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for id, pq := range b.pending {
		if now.After(pq.deadline) {
			delete(b.pending, id)
			n++
		}
	}
	return n
}

// logLimiter logs each kind of message at most once per logInterval and
// reports how many were suppressed, so a flood of bad or stray packets
// cannot flood the journal.
type logLimiter struct {
	mu         sync.Mutex
	last       map[string]time.Time
	suppressed map[string]int
}

func (l *logLimiter) printf(kind, format string, args ...any) {
	l.mu.Lock()
	if l.last == nil {
		l.last = make(map[string]time.Time)
		l.suppressed = make(map[string]int)
	}
	now := time.Now()
	if t, ok := l.last[kind]; ok && now.Sub(t) < logInterval {
		l.suppressed[kind]++
		l.mu.Unlock()
		return
	}
	n := l.suppressed[kind]
	l.suppressed[kind] = 0
	l.last[kind] = now
	l.mu.Unlock()

	msg := fmt.Sprintf(format, args...)
	if n > 0 {
		msg += fmt.Sprintf(" (%d similar in the last %s)", n, logInterval)
	}
	log.Print(msg)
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
		stats[addr] = len(b.pending)
		b.mu.Unlock()
	}
	return stats
}
