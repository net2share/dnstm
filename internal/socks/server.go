// Package socks is dnstm's SOCKS5 proxy (RFC 1928), the target of the
// built-in socks backend. It supports CONNECT with optional username and
// password authentication (RFC 1929). It refuses destinations on the server
// itself and in private and special-purpose ranges, checked on the address
// actually dialled, so neither a hostname nor DNS rebinding reaches them.
package socks

import (
	"container/list"
	"context"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Defaults for Server fields left zero. The default MaxConns depends on the
// server's memory (DefaultMaxConns).
const (
	DefaultMaxHandshakes    = 1024
	DefaultHandshakeTimeout = 30 * time.Second // two round trips of a slow tunnel
	DefaultDialTimeout      = 30 * time.Second
)

// Relay limits; variables so tests can shorten them.
var (
	// idleTimeout ends a relay with no data either way for this long.
	idleTimeout = 10 * time.Minute
	// halfCloseIdle bounds how long a connection that one side has closed
	// for writing may stay idle in the other direction.
	halfCloseIdle = 2 * time.Minute
	// writeTimeout ends a relay whose peer accepts no data for this long.
	// Over loopback the kernel reopens a full window only once about 64 KiB
	// is free, so a tunnel draining a stream slowly can accept nothing for
	// minutes while still reading.
	writeTimeout = 10 * time.Minute
)

const relayBufSize = 16 << 10

var relayBufs = sync.Pool{New: func() any { b := make([]byte, relayBufSize); return &b }}

// Reply codes (RFC 1928 section 6).
const (
	repSucceeded           = 0x00
	repGeneralFailure      = 0x01
	repNotAllowed          = 0x02
	repNetworkUnreachable  = 0x03
	repHostUnreachable     = 0x04
	repConnectionRefused   = 0x05
	repCommandNotSupported = 0x07
	repAddressNotSupported = 0x08
)

const (
	methodNoAuth   = 0x00
	methodPassword = 0x02
	methodNone     = 0xFF
	cmdConnect     = 0x01
	atypIPv4       = 0x01
	atypDomain     = 0x03
	atypIPv6       = 0x04
)

var errBlocked = errors.New("destination not allowed")

// Server is a SOCKS5 server. Set the fields before calling Serve or ServeConn.
type Server struct {
	// User and Password, when both are set, are required from clients.
	User, Password string
	// User2 and Password2, if set, are accepted besides those.
	User2, Password2 string
	// MaxConns caps concurrent client connections; more are closed at once.
	MaxConns int
	// MaxHandshakes caps connections not yet through the handshake (method
	// selection, authentication and request); a new one closes the oldest,
	// so slow clients cannot crowd out others.
	MaxHandshakes    int
	HandshakeTimeout time.Duration
	DialTimeout      time.Duration
	// Logf receives one line per refused or failed connection, without the
	// destination. It should rate-limit; nil discards.
	Logf func(kind, format string, args ...any)

	// Dial, if set, connects to destinations in place of the dialer that
	// refuses the ones Allowed does. A ReplyError in what it returns is the
	// reply to the client.
	Dial func(ctx context.Context, host, port string) (net.Conn, error)

	// AllowDest decides whether a destination may be dialled; nil means
	// Allowed. Only tests set it, to reach loopback servers.
	AllowDest func(netip.Addr) bool

	mu          sync.Mutex
	ctx         context.Context // cancelled by Close, ending pending dials
	cancel      context.CancelFunc
	ln          net.Listener
	conns       map[net.Conn]struct{}
	maxConns    int        // MaxConns or its default
	handshaking *list.List // of net.Conn, oldest first
	closed      bool
	wg          sync.WaitGroup
}

// Serve accepts connections on ln until Close. It returns nil after Close.
func (s *Server) Serve(ln net.Listener) error {
	s.mu.Lock()
	if s.closed || s.ln != nil {
		s.mu.Unlock()
		ln.Close()
		return errors.New("socks: server closed or already serving")
	}
	s.ln = ln
	s.mu.Unlock()

	for {
		c, err := ln.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() || errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) {
				s.logf("accept", "accept: %v", err)
				time.Sleep(100 * time.Millisecond)
				continue
			}
			return err
		}
		if !s.track(c) {
			c.Close()
			continue
		}
		go s.handle(c, true)
	}
}

// ServeConn serves one connection that does not come from a listener, with
// the same rules and limits, and returns when it has ended. It always closes
// c. With login, the client needs the server's login, if there is one. It may
// run beside Serve or without it, and many times at once; Close ends it.
//
// The deadlines of c must work, and its Close must end a pending Read or
// Write, as net.Conn says. In addition:
//   - Its type must be comparable, such as a pointer, and Close can be called
//     several times and at once.
//   - CloseWrite, if c has it, is called when the destination has sent
//     everything. A Close without it means that the connection was refused or
//     cut; what was written before must still arrive. If c has none, the client
//     learns of the end only when both directions have ended or are idle.
//   - Read returns io.EOF only when the client has sent everything. If c can
//     tell that the connection broke before, it returns ErrCut, which resets
//     the one to the destination.
//   - RemoteAddr is what the log calls the client.
func (s *Server) ServeConn(c net.Conn, login bool) {
	if !s.track(c) {
		c.Close()
		return
	}
	s.handle(c, login)
}

// Close stops accepting, closes every connection and waits for them.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	var err error
	if s.ln != nil {
		err = s.ln.Close()
	}
	if s.cancel != nil {
		s.cancel()
	}
	for c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
	return err
}

// track counts c, unless the server is closed or full. handle ends that.
func (s *Server) track(c net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	if s.conns == nil { // the first connection
		s.ctx, s.cancel = context.WithCancel(context.Background())
		s.conns = make(map[net.Conn]struct{})
		s.handshaking = list.New()
		if s.maxConns = s.MaxConns; s.maxConns <= 0 {
			s.maxConns = DefaultMaxConns()
		}
	}
	if len(s.conns) >= s.maxConns {
		s.logf("full", "%d connections open; refusing %s", s.maxConns, c.RemoteAddr())
		return false
	}
	s.conns[c] = struct{}{}
	s.wg.Add(1) // under mu, so Close cannot miss it
	return true
}

func (s *Server) untrack(c net.Conn) {
	s.mu.Lock()
	delete(s.conns, c)
	s.mu.Unlock()
	s.wg.Done()
}

func (s *Server) logf(kind, format string, args ...any) {
	if s.Logf != nil {
		s.Logf(kind, format, args...)
	}
}

// startHandshake records c as handshaking, closing the oldest handshaking
// connection if there are too many. endHandshake(e) ends the record.
func (s *Server) startHandshake(c net.Conn) *list.Element {
	limit := s.MaxHandshakes
	if limit <= 0 {
		limit = DefaultMaxHandshakes
	}
	var oldest net.Conn
	s.mu.Lock()
	if s.handshaking.Len() >= limit {
		oldest = s.handshaking.Remove(s.handshaking.Front()).(net.Conn)
	}
	e := s.handshaking.PushBack(c)
	s.mu.Unlock()
	if oldest != nil {
		oldest.Close() // without mu: if it is no TCP connection, this can take time
		s.logf("evict", "%d handshakes pending; closing the oldest, from %s", limit, oldest.RemoteAddr())
	}
	return e
}

func (s *Server) endHandshake(e *list.Element) {
	s.mu.Lock()
	s.handshaking.Remove(e) // no-op if already evicted
	s.mu.Unlock()
}

// handle serves c, which track has counted.
func (s *Server) handle(c net.Conn, login bool) {
	defer s.untrack(c)
	defer c.Close()
	timeout := s.HandshakeTimeout
	if timeout <= 0 {
		timeout = DefaultHandshakeTimeout
	}
	c.SetDeadline(time.Now().Add(timeout))
	e := s.startHandshake(c)
	host, port, err := s.handshake(c, login)
	s.endHandshake(e)
	if err != nil {
		return
	}

	// The dial has its own timeout; the reply must still be accepted.
	c.SetDeadline(time.Time{})
	c.SetWriteDeadline(time.Now().Add(writeTimeout))
	target, err := s.dial(host, port)
	if err != nil {
		code := ReplyCode(err)
		reply(c, code)
		kind := "dial"
		if errors.Is(err, errBlocked) {
			kind = "blocked"
			if lerr := localAddrs.lastError(); lerr != nil {
				s.logf("ifaddrs", "cannot list this server's addresses: %v", lerr)
			}
		}
		// Destinations are not logged: they would record where users go.
		s.logf(kind, "%s: connect refused: %s", c.RemoteAddr(), replyText[code])
		return
	}
	defer target.Close()
	if err := reply(c, repSucceeded); err != nil {
		return
	}
	Relay(c, target)
}

// handshake negotiates authentication and reads the request, logging and
// answering what fails.
func (s *Server) handshake(c net.Conn, login bool) (host, port string, err error) {
	if err := s.negotiate(c, login); err != nil {
		s.logf("auth", "%s: %v", c.RemoteAddr(), err)
		return "", "", err
	}
	host, port, err = readRequest(c)
	if err != nil {
		var rerr ReplyError
		if errors.As(err, &rerr) {
			reply(c, byte(rerr))
		}
		s.logf("request", "%s: %v", c.RemoteAddr(), err)
	}
	return host, port, err
}

// negotiate selects the authentication method and authenticates.
func (s *Server) negotiate(c net.Conn, login bool) error {
	var hdr [2]byte
	if _, err := io.ReadFull(c, hdr[:]); err != nil {
		return err
	}
	if hdr[0] != 5 {
		return fmt.Errorf("not SOCKS5 (version %d)", hdr[0])
	}
	methods := make([]byte, hdr[1])
	if _, err := io.ReadFull(c, methods); err != nil {
		return err
	}
	auth := login && s.User != "" && s.Password != ""
	want := byte(methodNoAuth)
	if auth {
		want = methodPassword
	}
	offered := false
	for _, m := range methods {
		offered = offered || m == want
	}
	if !offered {
		c.Write([]byte{5, methodNone})
		return errors.New("no acceptable authentication method offered")
	}
	if _, err := c.Write([]byte{5, want}); err != nil {
		return err
	}
	if !auth {
		return nil
	}

	// RFC 1929: VER=1, ULEN, UNAME, PLEN, PASSWD.
	var ver [2]byte
	if _, err := io.ReadFull(c, ver[:]); err != nil {
		return err
	}
	user := make([]byte, ver[1])
	if _, err := io.ReadFull(c, user); err != nil {
		return err
	}
	var plen [1]byte
	if _, err := io.ReadFull(c, plen[:]); err != nil {
		return err
	}
	pass := make([]byte, plen[0])
	if _, err := io.ReadFull(c, pass); err != nil {
		return err
	}
	ok := subtle.ConstantTimeCompare(user, []byte(s.User)) & subtle.ConstantTimeCompare(pass, []byte(s.Password))
	if s.User2 != "" && s.Password2 != "" {
		ok |= subtle.ConstantTimeCompare(user, []byte(s.User2)) & subtle.ConstantTimeCompare(pass, []byte(s.Password2))
	}
	if ver[0] != 1 || ok != 1 {
		c.Write([]byte{1, 1})
		return errors.New("authentication failed")
	}
	_, err := c.Write([]byte{1, 0})
	return err
}

// ReplyError is an error to report to the client with the given reply code.
type ReplyError byte

func (e ReplyError) Error() string { return fmt.Sprintf("request refused (reply %d)", byte(e)) }

// readRequest reads a CONNECT request and returns its destination.
func readRequest(c net.Conn) (host, port string, err error) {
	var hdr [4]byte
	if _, err := io.ReadFull(c, hdr[:]); err != nil {
		return "", "", err
	}
	if hdr[0] != 5 {
		return "", "", fmt.Errorf("bad request version %d", hdr[0])
	}
	switch hdr[3] {
	case atypIPv4, atypIPv6:
		b := make([]byte, 4)
		if hdr[3] == atypIPv6 {
			b = make([]byte, 16)
		}
		if _, err := io.ReadFull(c, b); err != nil {
			return "", "", err
		}
		ip, _ := netip.AddrFromSlice(b)
		host = ip.String()
	case atypDomain:
		var n [1]byte
		if _, err := io.ReadFull(c, n[:]); err != nil {
			return "", "", err
		}
		b := make([]byte, n[0])
		if _, err := io.ReadFull(c, b); err != nil {
			return "", "", err
		}
		host = string(b)
	default:
		return "", "", ReplyError(repAddressNotSupported)
	}
	var p [2]byte
	if _, err := io.ReadFull(c, p[:]); err != nil {
		return "", "", err
	}
	port = strconv.Itoa(int(binary.BigEndian.Uint16(p[:])))
	if hdr[1] != cmdConnect {
		return "", "", ReplyError(repCommandNotSupported)
	}
	return host, port, nil
}

// dial connects to host:port.
func (s *Server) dial(host, port string) (net.Conn, error) {
	timeout := s.DialTimeout
	if timeout <= 0 {
		timeout = DefaultDialTimeout
	}
	ctx, cancel := context.WithTimeout(s.ctx, timeout)
	defer cancel()
	if s.Dial != nil {
		return s.Dial(ctx, host, port)
	}
	return dialAllowed(ctx, host, port, s.AllowDest)
}

// Dial connects to host:port, refusing disallowed addresses (see Allowed)
// whether given directly or resolved from a name.
func Dial(ctx context.Context, host, port string) (net.Conn, error) {
	return dialAllowed(ctx, host, port, nil)
}

func dialAllowed(ctx context.Context, host, port string, allowed func(netip.Addr) bool) (net.Conn, error) {
	if allowed == nil {
		allowed = Allowed
	}
	d := net.Dialer{
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !allowed(ap.Addr()) {
				return errBlocked
			}
			return nil
		},
	}
	return d.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
}

var replyText = map[byte]string{
	repGeneralFailure:     "connection failed",
	repNotAllowed:         "destination not allowed",
	repNetworkUnreachable: "network unreachable",
	repHostUnreachable:    "host unreachable or unknown",
	repConnectionRefused:  "connection refused by the destination",
}

// ReplyCode maps a dial error to a SOCKS reply code.
func ReplyCode(err error) byte {
	var dnsErr *net.DNSError
	var ne net.Error
	var rerr ReplyError
	switch {
	case errors.As(err, &rerr):
		return byte(rerr)
	case errors.Is(err, errBlocked):
		return repNotAllowed
	case errors.Is(err, syscall.ECONNREFUSED):
		return repConnectionRefused
	case errors.Is(err, syscall.ENETUNREACH):
		return repNetworkUnreachable
	case errors.Is(err, syscall.EHOSTUNREACH), errors.As(err, &dnsErr), errors.As(err, &ne) && ne.Timeout():
		return repHostUnreachable
	}
	return repGeneralFailure
}

// reply writes a reply. Its bound address is always 0.0.0.0:0: clients of a
// CONNECT proxy do not need it, and it would reveal the server's addresses.
func reply(c net.Conn, code byte) error {
	_, err := c.Write([]byte{5, code, 0, atypIPv4, 0, 0, 0, 0, 0, 0})
	return err
}

// ErrCut is what a connection's Read returns if it broke before the other end
// had sent everything. Relay then resets the other connection, so that a part
// of a file does not look like all of it.
var ErrCut = errors.New("connection cut")

// closeAfter closes c, after an error of the relay's other connection.
func closeAfter(c net.Conn, err error) {
	if tcp, ok := c.(*net.TCPConn); ok && errors.Is(err, ErrCut) {
		tcp.SetLinger(0)
	}
	c.Close()
}

// Relay copies data both ways until both directions end. When one side
// stops sending, the other is told (half-close) and may go on sending, but
// not stay idle longer than halfCloseIdle. A relay also ends when no data
// moves either way for idleTimeout, or a peer accepts none for writeTimeout.
func Relay(client, target net.Conn) {
	var half atomic.Bool
	var last atomic.Int64 // when data last moved, in UnixNano
	last.Store(time.Now().UnixNano())
	idle := func() time.Duration {
		if half.Load() {
			return halfCloseIdle
		}
		return idleTimeout
	}

	errc := make(chan error, 2)
	pipe := func(dst, src net.Conn) {
		bufp := relayBufs.Get().(*[]byte)
		defer relayBufs.Put(bufp)
		buf := *bufp
		for {
			src.SetReadDeadline(time.Now().Add(idle()))
			n, err := src.Read(buf)
			if n > 0 {
				last.Store(time.Now().UnixNano())
				if werr := writeAll(dst, buf[:n], &last); werr != nil {
					errc <- werr
					return
				}
			}
			if err != nil {
				// Quiet this way, but data may be moving the other way.
				if errors.Is(err, os.ErrDeadlineExceeded) && time.Since(time.Unix(0, last.Load())) < idle() {
					continue
				}
				if err == io.EOF {
					if cw, ok := dst.(interface{ CloseWrite() error }); ok {
						cw.CloseWrite()
					}
				}
				errc <- err
				return
			}
		}
	}
	go pipe(target, client)
	go pipe(client, target)

	if err := <-errc; err != io.EOF {
		closeAfter(client, err)
		closeAfter(target, err)
		<-errc
		return
	}
	half.Store(true)
	deadline := time.Now().Add(halfCloseIdle)
	client.SetReadDeadline(deadline)
	target.SetReadDeadline(deadline)
	if err := <-errc; err != io.EOF {
		closeAfter(client, err)
		closeAfter(target, err)
	}
}

// writeAll writes b to dst, failing only if dst accepts nothing for
// writeTimeout: a peer that drains a slow tunnel keeps the relay up.
func writeAll(dst net.Conn, b []byte, last *atomic.Int64) error {
	for len(b) > 0 {
		dst.SetWriteDeadline(time.Now().Add(writeTimeout))
		n, err := dst.Write(b)
		b = b[n:]
		if n > 0 {
			last.Store(time.Now().UnixNano())
		}
		if err != nil && !(n > 0 && errors.Is(err, os.ErrDeadlineExceeded)) {
			return err
		}
	}
	return nil
}
