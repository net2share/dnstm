// Package socks is dnstm's SOCKS5 proxy (RFC 1928), the target of the
// built-in socks backend. It supports CONNECT with optional username and
// password authentication (RFC 1929). It refuses destinations on the server
// itself and in private and special-purpose ranges, checked on the address
// actually dialled, so neither a hostname nor DNS rebinding reaches them.
package socks

import (
	"context"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Defaults for Server fields left zero.
const (
	DefaultMaxConns         = 8192
	DefaultHandshakeTimeout = 30 * time.Second
	DefaultDialTimeout      = 30 * time.Second
	// halfCloseIdle bounds how long a connection that one side has closed
	// for writing may stay idle in the other direction.
	halfCloseIdle = 2 * time.Minute
)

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

// Server is a SOCKS5 server. Set the fields before calling Serve.
type Server struct {
	// User and Password, when both are set, are required from clients.
	User, Password string
	// MaxConns caps concurrent client connections; more are closed at once.
	MaxConns         int
	HandshakeTimeout time.Duration
	DialTimeout      time.Duration
	// Logf receives one line per refused or failed connection. It should
	// rate-limit; nil discards.
	Logf func(kind, format string, args ...any)

	// allowed decides whether a destination may be dialled; nil means
	// Allowed. Tests override it to reach loopback servers.
	allowed func(netip.Addr) bool

	mu     sync.Mutex
	ln     net.Listener
	conns  map[net.Conn]struct{}
	active atomic.Int64
	closed bool
	wg     sync.WaitGroup
}

// ListenAndServe listens on the TCP address addr and serves until Close.
func (s *Server) ListenAndServe(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return s.Serve(ln)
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
	s.conns = make(map[net.Conn]struct{})
	s.mu.Unlock()

	maxConns := int64(s.MaxConns)
	if maxConns <= 0 {
		maxConns = DefaultMaxConns
	}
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
		if s.active.Load() >= maxConns {
			s.logf("full", "%d connections open; refusing %s", maxConns, c.RemoteAddr())
			c.Close()
			continue
		}
		if !s.track(c) {
			c.Close()
			return nil
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer s.untrack(c)
			s.handle(c)
		}()
	}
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
	for c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
	return err
}

func (s *Server) track(c net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.conns[c] = struct{}{}
	s.active.Add(1)
	return true
}

func (s *Server) untrack(c net.Conn) {
	s.mu.Lock()
	delete(s.conns, c)
	s.mu.Unlock()
	s.active.Add(-1)
}

func (s *Server) logf(kind, format string, args ...any) {
	if s.Logf != nil {
		s.Logf(kind, format, args...)
	}
}

func (s *Server) handle(c net.Conn) {
	defer c.Close()
	timeout := s.HandshakeTimeout
	if timeout <= 0 {
		timeout = DefaultHandshakeTimeout
	}
	c.SetDeadline(time.Now().Add(timeout))

	if err := s.negotiate(c); err != nil {
		s.logf("auth", "%s: %v", c.RemoteAddr(), err)
		return
	}
	host, port, err := readRequest(c)
	if err != nil {
		var rerr replyError
		if errors.As(err, &rerr) {
			reply(c, byte(rerr), nil)
		}
		s.logf("request", "%s: %v", c.RemoteAddr(), err)
		return
	}

	target, err := s.dial(host, port)
	if err != nil {
		reply(c, replyCode(err), nil)
		kind := "dial"
		if errors.Is(err, errBlocked) {
			kind = "blocked"
		}
		s.logf(kind, "%s: %s: %v", c.RemoteAddr(), net.JoinHostPort(host, port), err)
		return
	}
	defer target.Close()
	if err := reply(c, repSucceeded, target.LocalAddr()); err != nil {
		return
	}
	c.SetDeadline(time.Time{})
	relay(c, target)
}

// negotiate selects the authentication method and authenticates.
func (s *Server) negotiate(c net.Conn) error {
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
	auth := s.User != "" && s.Password != ""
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
	userOK := subtle.ConstantTimeCompare(user, []byte(s.User))
	passOK := subtle.ConstantTimeCompare(pass, []byte(s.Password))
	if ver[0] != 1 || userOK&passOK != 1 {
		c.Write([]byte{1, 1})
		return errors.New("authentication failed")
	}
	_, err := c.Write([]byte{1, 0})
	return err
}

// replyError is a request error to report with the given reply code.
type replyError byte

func (e replyError) Error() string { return fmt.Sprintf("request refused (reply %d)", byte(e)) }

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
		return "", "", replyError(repAddressNotSupported)
	}
	var p [2]byte
	if _, err := io.ReadFull(c, p[:]); err != nil {
		return "", "", err
	}
	port = strconv.Itoa(int(binary.BigEndian.Uint16(p[:])))
	if hdr[1] != cmdConnect {
		return "", "", replyError(repCommandNotSupported)
	}
	return host, port, nil
}

// dial connects to host:port, refusing disallowed addresses whether given
// directly or resolved from a name.
func (s *Server) dial(host, port string) (net.Conn, error) {
	allowed := s.allowed
	if allowed == nil {
		allowed = Allowed
	}
	timeout := s.DialTimeout
	if timeout <= 0 {
		timeout = DefaultDialTimeout
	}
	d := net.Dialer{
		Timeout:   timeout,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !allowed(ap.Addr()) {
				return errBlocked
			}
			return nil
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return d.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
}

// replyCode maps a dial error to a SOCKS reply code.
func replyCode(err error) byte {
	var dnsErr *net.DNSError
	var ne net.Error
	switch {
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

// reply writes a reply with the bound address (zero when nil).
func reply(c net.Conn, code byte, bound net.Addr) error {
	ap := netip.AddrPortFrom(netip.IPv4Unspecified(), 0)
	if tcp, ok := bound.(*net.TCPAddr); ok {
		ap = tcp.AddrPort()
	}
	ip := ap.Addr().Unmap()
	b := []byte{5, code, 0, atypIPv4}
	if ip.Is6() {
		b[3] = atypIPv6
	}
	b = append(b, ip.AsSlice()...)
	b = binary.BigEndian.AppendUint16(b, ap.Port())
	_, err := c.Write(b)
	return err
}

// relay copies data both ways until both directions end. When one side
// stops sending, the other is told (half-close) and may go on sending, but
// not stay idle longer than halfCloseIdle.
func relay(client, target net.Conn) {
	var half atomic.Bool
	errc := make(chan error, 2)
	pipe := func(dst, src net.Conn) {
		buf := make([]byte, 32<<10)
		for {
			n, err := src.Read(buf)
			if n > 0 {
				if half.Load() {
					src.SetReadDeadline(time.Now().Add(halfCloseIdle))
				}
				if _, werr := dst.Write(buf[:n]); werr != nil {
					errc <- werr
					return
				}
			}
			if err != nil {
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
		client.Close()
		target.Close()
		<-errc
		return
	}
	half.Store(true)
	deadline := time.Now().Add(halfCloseIdle)
	client.SetReadDeadline(deadline)
	target.SetReadDeadline(deadline)
	<-errc
}
