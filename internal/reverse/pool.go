package reverse

import (
	"context"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"slices"
	"sync"
	"time"
)

const (
	// helloTimeout is how long a new stream has for the hello, through a slow
	// tunnel.
	helloTimeout = 30 * time.Second
	// maxHellos caps the streams that have not sent it yet; a new one closes
	// the oldest. Everyone who knows the tunnel's domain and public key can
	// open some.
	maxHellos = 256
	// maxServers and maxIdle cap what servers that know the secret can use up:
	// how many of them there are, and how many streams of each wait for a use. A
	// new stream closes the oldest. An Opener keeps Spare.
	maxServers = 64
	maxIdle    = 4 * Spare

	// A main server is gone if a request waits, and nothing has come from it
	// for askAfter, and then nothing for goneAfter more, counted from when
	// another server has answered the question whether it is there.
	askAfter  = 1500 * time.Millisecond
	goneAfter = 3 * time.Second
	// Behind resolvers that are overloaded, all servers are slow, and each change
	// makes the waiting requests start again. If one that was replaced answers
	// after all, the change was for nothing: goneAfter then grows to twice the
	// time that this answer took, up to goneAtMost. It halves again after each
	// calmAfter in which no answer comes later than a quarter of it.
	goneAtMost = 15 * time.Second
	calmAfter  = time.Minute
	// emptyAfter is how long it may have no stream: for a moment, all can be
	// used up before the next ones have come.
	emptyAfter = time.Second
	// checkEvery is how often that is looked at.
	checkEvery = 100 * time.Millisecond
)

// LogMain is the kind of message that says that another server takes the place
// of the main one.
const LogMain = "main"

// Server is one that has opened streams.
type Server struct {
	Number uint64
	Since  time.Time
	Main   bool
}

// Pool takes the streams that other servers have opened, and hands them out
// for requests. One of the servers is the main one, which gets all requests:
// websites should see one address. Another one takes its place only once it is
// gone.
type Pool struct {
	Secret []byte
	// Logf receives the problems, never a destination.
	Logf func(kind, format string, args ...any)
	// Changed is called with the servers that are connected when that or the
	// main one changes. It must not use this Pool, and be quick: no request goes
	// on before it returns.
	Changed func([]Server)

	mu       sync.Mutex
	hellos   []net.Conn // streams that have not sent the hello yet, oldest first
	servers  []*server  // in the order in which they came
	main     *server    // nil if there has been none, or the last one has ended
	left     uint64     // number of the last server that has ended
	requests map[*request]struct{}
	news     chan struct{} // closed when a request may get a stream
	// tolerance is what goneAfter is now, and since when.
	tolerance      time.Duration
	toleranceSince time.Time
}

// server is one of the others.
type server struct {
	number uint64
	since  time.Time
	traffic
	// asked is when it was last asked whether it is there, and other when
	// another server had answered after that. Only what was heard of it since
	// asked counts as an answer.
	asked, other time.Time
	// late is since when another server had answered and it had not, also if
	// that one has taken its place since then.
	late    time.Time
	streams map[*pooled]struct{}
	idle    []*pooled // of these, those in stateIdle, oldest first
	empty   time.Time // since when it has no stream
}

// pooled is a stream in a pool. The pool's lock guards its state.
type pooled struct {
	stream
	server *server
	state  streamState
	reply  chan byte // to a request; closed if the stream is of no use any more
}

type streamState int

const (
	stateIdle      streamState = iota // waits for a use
	stateChecked                      // must answer before it is idle again
	stateAsked                        // for a connection
	stateConnected                    // to a destination
	stateClosed                       // by the pool: a reply that has just come does not count
)

// request is one that has no reply yet.
type request struct{ since time.Time }

// Serve takes the tunnel server's connections from ln until that is closed,
// and closes the streams that are not in use then.
func (p *Pool) Serve(ln net.Listener) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go p.watch(ctx)
	for {
		c, err := ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			p.Logf("accept", "accept: %v", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		p.addHello(c)
		go func() {
			defer context.AfterFunc(ctx, func() { c.Close() })()
			p.welcome(c)
		}()
	}
}

func (p *Pool) watch(ctx context.Context) {
	tick := time.NewTicker(checkEvery)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			p.mu.Lock()
			p.check()
			p.mu.Unlock()
		case <-ctx.Done():
			return
		}
	}
}

func (p *Pool) addHello(c net.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.hellos) >= maxHellos {
		p.hellos[0].Close()
		p.hellos = slices.Delete(p.hellos, 0, 1)
		p.Logf("full", "%d streams have not sent the secret yet; closing the oldest", maxHellos)
	}
	p.hellos = append(p.hellos, c)
}

// welcome checks the hello, and keeps the stream for a use. It returns once
// the stream is in use or closed.
func (p *Pool) welcome(c net.Conn) {
	c.SetDeadline(time.Now().Add(helloTimeout))
	var hello [helloSize]byte
	_, err := io.ReadFull(c, hello[:])
	p.mu.Lock()
	if i := slices.Index(p.hellos, c); i >= 0 {
		p.hellos = slices.Delete(p.hellos, i, i+1)
	}
	p.mu.Unlock()
	if err != nil {
		c.Close()
		return
	}
	kind := hello[1]
	if subtle.ConstantTimeCompare(hello[2:2+SecretSize], p.Secret) != 1 || hello[0] < version || kind != helloMore && kind != helloFirst {
		p.Logf("secret", "a client of the tunnel does not have the secret of this reverse tunnel")
		c.Write([]byte{refused})
		c.Close()
		return
	}
	if _, err := c.Write([]byte{version}); err != nil {
		c.Close()
		return
	}
	c.SetDeadline(time.Time{})

	s := p.add(c, binary.BigEndian.Uint64(hello[2+SecretSize:]), kind == helloFirst)
	if s == nil {
		c.Close()
		return
	}
	for {
		// Without a question, only a goodbye comes, or the stream breaks.
		reply, err := s.readByte()
		if err == nil && reply == replyGoodbye {
			p.leave(s.server)
			break
		}
		if err != nil {
			break
		}
		if reply == replyAlive {
			continue
		}
		switch p.answered(s) {
		case stateChecked:
			continue
		case stateAsked:
			s.reply <- reply
			return
		}
		break
	}
	p.drop(s)
	close(s.reply)
}

// add keeps a new stream for a use. It returns nil if the server has ended
// while the stream was on its way, or if there are too many.
func (p *Pool) add(c net.Conn, number uint64, first bool) *pooled {
	p.mu.Lock()
	defer p.mu.Unlock()
	if number == p.left {
		return nil
	}
	var srv *server
	if i := slices.IndexFunc(p.servers, func(s *server) bool { return s.number == number }); i >= 0 {
		srv = p.servers[i]
	}
	if first && srv != nil {
		// The tunnel server may notice much later that they are dead.
		for old := range srv.streams {
			old.Close()
		}
		srv.late = time.Time{} // it was away, not slow
	}
	isNew := srv == nil
	if isNew && len(p.servers) >= maxServers {
		p.Logf("refused", "%d other servers are connected; refusing one more", maxServers)
		return nil
	}
	if isNew {
		srv = &server{number: number, since: time.Now(), streams: make(map[*pooled]struct{})}
		p.servers = append(p.servers, srv)
	}
	s := &pooled{stream: stream{c, &srv.traffic}, server: srv, reply: make(chan byte, 1)}
	srv.streams[s] = struct{}{}
	if len(srv.idle) >= maxIdle {
		srv.idle[0].Close()
		srv.idle = slices.Delete(srv.idle, 0, 1)
	}
	p.addIdle(s)
	switch {
	case p.main == nil:
		p.main = srv
	case isNew && !p.main.asked.After(p.main.heard.get()):
		// Maybe it is the main one that was started again, and the old one is
		// dead.
		p.ask(p.main)
	}
	srv.heard.set()
	if isNew || len(srv.streams) == 1 {
		p.changed()
	}
	return s
}

// The following functions are for callers that hold the lock.

func (p *Pool) addIdle(s *pooled) {
	s.state = stateIdle
	s.server.idle = append(s.server.idle, s)
	p.wake()
}

// wake lets the requests look again that wait for a stream.
func (p *Pool) wake() {
	if p.news != nil {
		close(p.news)
		p.news = nil
	}
}

func (p *Pool) changed() {
	var list []Server
	for _, s := range p.servers {
		if len(s.streams) > 0 {
			list = append(list, Server{s.number, s.since, s == p.main})
		}
	}
	p.Changed(list)
}

// ask asks a server whether it is there. If all its streams are in use, that
// needs no question: one that is there opens new ones.
func (p *Pool) ask(srv *server) {
	srv.asked, srv.other = time.Now(), time.Time{}
	if n := len(srv.idle); n > 0 {
		s := srv.idle[n-1]
		srv.idle = srv.idle[:n-1]
		s.state = stateChecked
		go s.Write([]byte{askThere})
	}
}

// learn sets tolerance by how late the answers come.
func (p *Pool) learn() {
	now := time.Now()
	if now.Sub(p.toleranceSince) >= calmAfter {
		p.tolerance, p.toleranceSince = p.tolerance/2, now
	}
	p.tolerance = max(p.tolerance, goneAfter)
	for _, s := range p.servers {
		took := s.heard.get().Sub(s.late)
		if s.late.IsZero() || took < 0 {
			continue
		}
		s.late = time.Time{}
		if 2*took <= p.tolerance/2 {
			continue
		}
		p.toleranceSince = now
		if s != p.main { // it has been replaced for nothing
			p.tolerance = min(2*took, goneAtMost)
		}
	}
}

// check makes another server the main one if that is gone.
func (p *Pool) check() {
	p.learn()
	m := p.main
	other := p.another()
	if m == nil || other == nil {
		return
	}
	now := time.Now()
	if len(m.streams) == 0 {
		// If all were away, because the network here was, it gets some time to
		// come back after another one has.
		if now.Sub(m.empty) >= emptyAfter && now.Sub(other.since) >= goneAfter {
			p.setMain(other, "has no stream left")
		}
		return
	}
	heard := m.heard.get()
	asked := m.asked.After(heard)
	if asked && m.other.IsZero() && !other.heard.get().Before(m.asked) {
		m.other, m.late = now, now
	}
	if len(p.requests) == 0 {
		return
	}
	if !asked || m.other.IsZero() && now.Sub(m.asked) >= p.tolerance {
		for r := range p.requests {
			if now.Sub(r.since) >= askAfter && now.Sub(heard) >= askAfter {
				for _, s := range p.servers {
					p.ask(s)
				}
				return
			}
		}
	} else if !m.other.IsZero() && now.Sub(m.other) >= p.tolerance {
		p.setMain(other, "does not answer")
	}
}

// another returns the server besides the main one that was heard last, or
// nil.
func (p *Pool) another() *server {
	var last *server
	for _, s := range p.servers {
		if s != p.main && (last == nil || s.heard.get().After(last.heard.get())) {
			last = s
		}
	}
	return last
}

// setMain lets another server take the place of the main one. Requests
// without a reply go to it: nothing was sent to their destinations yet.
// Connections stay where they are.
func (p *Pool) setMain(srv *server, why string) {
	old := p.main
	p.main = srv
	p.Logf(LogMain, "server %016x %s; %016x takes its place", old.number, why, srv.number)
	p.closeUnused(old, false)
	p.forget(old)
	for r := range p.requests {
		r.since = time.Now()
	}
	p.wake()
	p.changed()
}

// closeUnused closes the streams that wait for a reply, and also the others
// that are not connected if all is set.
func (p *Pool) closeUnused(srv *server, all bool) {
	for s := range srv.streams {
		if s.state == stateAsked || all && s.state != stateConnected {
			s.state = stateClosed
			s.Close()
		}
	}
}

// forget removes a server that has no stream any more. The main one stays,
// as it may come back before another one takes its place.
func (p *Pool) forget(srv *server) {
	if srv != p.main && len(srv.streams) == 0 {
		p.servers = slices.DeleteFunc(p.servers, func(s *server) bool { return s == srv })
	}
}

// The following functions take the lock.

// leave notes that a server ends.
func (p *Pool) leave(srv *server) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !slices.Contains(p.servers, srv) {
		return
	}
	p.servers = slices.DeleteFunc(p.servers, func(s *server) bool { return s == srv })
	p.left = srv.number
	p.closeUnused(srv, true)
	if srv != p.main {
		p.changed()
	} else if other := p.another(); other != nil {
		p.setMain(other, "has ended")
	} else {
		p.main = nil
		p.changed()
	}
}

// answered notes that a server has answered on a stream, and returns the
// state before that.
func (p *Pool) answered(s *pooled) streamState {
	p.mu.Lock()
	defer p.mu.Unlock()
	was := s.state
	switch was {
	case stateChecked:
		p.addIdle(s)
	case stateAsked:
		s.state = stateConnected
	}
	return was
}

// drop closes a stream that is of no use any more.
func (p *Pool) drop(s *pooled) {
	s.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	srv := s.server
	if _, ok := srv.streams[s]; !ok {
		return
	}
	delete(srv.streams, s)
	if i := slices.Index(srv.idle, s); i >= 0 {
		srv.idle = slices.Delete(srv.idle, i, i+1)
	}
	if len(srv.streams) == 0 {
		srv.empty = time.Now()
		if slices.Contains(p.servers, srv) {
			p.forget(srv)
			p.changed()
		}
	}
}

// begin notes a request, and end that it has a reply or failed.
func (p *Pool) begin() *request {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.requests == nil {
		p.requests = make(map[*request]struct{})
	}
	r := &request{time.Now()}
	p.requests[r] = struct{}{}
	return r
}

func (p *Pool) end(r *request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.requests, r)
}

// take returns the newest idle stream of the main server, or, if there is
// none, the channel that tells when to look again.
func (p *Pool) take() (*pooled, <-chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.main != nil && len(p.main.idle) > 0 {
		idle := p.main.idle
		s := idle[len(idle)-1]
		p.main.idle = idle[:len(idle)-1]
		s.state = stateAsked
		return s, nil
	}
	if p.news == nil {
		p.news = make(chan struct{})
	}
	return nil, p.news
}
