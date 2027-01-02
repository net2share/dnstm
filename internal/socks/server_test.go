package socks

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestAllowed(t *testing.T) {
	for addr, want := range map[string]bool{
		"1.1.1.1":              true,
		"8.8.8.8":              true,
		"2606:4700:4700::1111": true,
		"64:ff9b::808:808":     true, // NAT64 of 8.8.8.8
		"127.0.0.1":            false,
		"127.1.2.3":            false,
		"10.0.0.1":             false,
		"172.16.5.4":           false,
		"192.168.1.1":          false,
		"169.254.169.254":      false, // cloud metadata
		"100.64.0.1":           false,
		"0.0.0.0":              false,
		"255.255.255.255":      false,
		"224.0.0.1":            false,
		"198.18.0.1":           false,
		"::1":                  false,
		"::":                   false,
		"fe80::1":              false,
		"fd00::1":              false,
		"ff02::1":              false,
		"::ffff:127.0.0.1":     false, // v4-mapped loopback
		"::ffff:10.0.0.1":      false,
		"64:ff9b::a9fe:a9fe":   false, // NAT64 of 169.254.169.254
		"2002:c0a8:0101::1":    false, // 6to4 of 192.168.1.1
		"fd00:ec2::254":        false, // AWS IPv6 metadata (ULA)
		"2001:db8::1":          false,
		"3fff::1":              false, // documentation
		"5f00::1":              false, // SRv6, not global unicast
		"2001::1":              false, // Teredo
		"2001:2::1":            false, // benchmarking
		"100:0:0:1::1":         false, // dummy prefix
		"::1.2.3.4":            false, // IPv4-compatible
		"192.88.99.1":          false,
		"168.63.129.16":        false, // Azure host endpoint
		"2a00:1450:4001::99":   true,
		// A zone defeats prefix matching: refuse every zoned address.
		"2a00:1450:4001::99%lo":  false,
		"2606:4700:4700::1111%1": false,
		"fe80::1%eth0":           false,
		"::1%lo":                 false,
	} {
		if got := Allowed(netip.MustParseAddr(addr)); got != want {
			t.Errorf("Allowed(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestOwnAddressesAreBlocked(t *testing.T) {
	ifaddrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Skip(err)
	}
	for _, a := range ifaddrs {
		if n, ok := a.(*net.IPNet); ok {
			ip, _ := netip.AddrFromSlice(n.IP)
			if Allowed(ip) {
				t.Errorf("own address %s is allowed", ip)
			}
		}
	}
}

// echoServer echoes until the client closes for writing, then closes.
func echoServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				io.Copy(c, c)
			}()
		}
	}()
	return ln.Addr().String()
}

// startServer runs s on a loopback port. loopback lets it reach the
// test's own servers.
func startServer(t *testing.T, s *Server, loopback bool) string {
	t.Helper()
	if loopback {
		s.AllowDest = allowLoopback
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(ln)
	t.Cleanup(func() { s.Close() })
	return ln.Addr().String()
}

// connect performs a SOCKS5 handshake and CONNECT; it returns the reply code.
func connect(t *testing.T, proxy, user, pass string, atyp byte, host string, port uint16, cmd byte) (net.Conn, byte) {
	t.Helper()
	c, err := net.Dial("tcp", proxy)
	if err != nil {
		t.Fatal(err)
	}
	return c, request(t, c, user, pass, atyp, host, port, cmd)
}

// request does that on a connection to the proxy.
func request(t *testing.T, c net.Conn, user, pass string, atyp byte, host string, port uint16, cmd byte) byte {
	t.Helper()
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(5 * time.Second))
	method := byte(methodNoAuth)
	if user != "" {
		method = methodPassword
	}
	c.Write([]byte{5, 1, method})
	var sel [2]byte
	if _, err := io.ReadFull(c, sel[:]); err != nil {
		t.Fatal(err)
	}
	if sel[1] != method {
		return 0xFF
	}
	if user != "" {
		msg := append([]byte{1, byte(len(user))}, user...)
		msg = append(append(msg, byte(len(pass))), pass...)
		c.Write(msg)
		var st [2]byte
		if _, err := io.ReadFull(c, st[:]); err != nil {
			t.Fatal(err)
		}
		if st[1] != 0 {
			return 0xFE
		}
	}
	req := []byte{5, cmd, 0, atyp}
	switch atyp {
	case atypDomain:
		req = append(append(req, byte(len(host))), host...)
	default:
		req = append(req, netip.MustParseAddr(host).AsSlice()...)
	}
	req = binary.BigEndian.AppendUint16(req, port)
	c.Write(req)
	var rep [4]byte
	if _, err := io.ReadFull(c, rep[:]); err != nil {
		t.Fatalf("reading the reply: %v", err)
	}
	n := 4
	if rep[3] == atypIPv6 {
		n = 16
	}
	bound := make([]byte, n+2)
	io.ReadFull(c, bound)
	if rep[3] != atypIPv4 || !bytes.Equal(bound, make([]byte, n+2)) {
		t.Errorf("reply reveals a bound address: type %d, %x", rep[3], bound)
	}
	c.SetDeadline(time.Time{})
	return rep[1]
}

func splitHostPort(t *testing.T, addr string) (string, uint16) {
	ap := netip.MustParseAddrPort(addr)
	return ap.Addr().String(), ap.Port()
}

func TestConnectAndRelay(t *testing.T) {
	host, port := splitHostPort(t, echoServer(t))
	proxy := startServer(t, &Server{}, true)
	c, code := connect(t, proxy, "", "", atypIPv4, host, port, cmdConnect)
	if code != repSucceeded {
		t.Fatalf("reply %d", code)
	}
	payload := bytes.Repeat([]byte("dnstm"), 100000)
	go func() {
		c.Write(payload)
		c.(*net.TCPConn).CloseWrite() // half-close: the echo must still arrive
	}()
	got, err := io.ReadAll(c)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("echo: %d bytes, err %v; want %d bytes", len(got), err, len(payload))
	}
}

func TestAuthentication(t *testing.T) {
	host, port := splitHostPort(t, echoServer(t))
	proxy := startServer(t, &Server{User: "u", Password: "p@ss word"}, true)
	if _, code := connect(t, proxy, "u", "p@ss word", atypIPv4, host, port, cmdConnect); code != repSucceeded {
		t.Errorf("valid credentials: reply %d", code)
	}
	if _, code := connect(t, proxy, "u", "wrong", atypIPv4, host, port, cmdConnect); code != 0xFE {
		t.Errorf("wrong password: got %#x, want an authentication failure", code)
	}
	two := startServer(t, &Server{User: "u", Password: "p", User2: "u2", Password2: "p2"}, true)
	for _, c := range []struct {
		user, password string
		want           byte
	}{{"u", "p", repSucceeded}, {"u2", "p2", repSucceeded}, {"u", "p2", 0xFE}, {"u2", "p", 0xFE}} {
		if _, code := connect(t, two, c.user, c.password, atypIPv4, host, port, cmdConnect); code != c.want {
			t.Errorf("%s/%s: got %#x, want %#x", c.user, c.password, code, c.want)
		}
	}
	if _, code := connect(t, proxy, "", "", atypIPv4, host, port, cmdConnect); code != 0xFF {
		t.Errorf("no credentials offered: got %#x, want no acceptable method", code)
	}
}

func TestRefusedDestinations(t *testing.T) {
	_, port := splitHostPort(t, echoServer(t))
	proxy := startServer(t, &Server{}, false) // the real policy
	for _, c := range []struct {
		atyp byte
		host string
	}{
		{atypIPv4, "127.0.0.1"},
		{atypIPv4, "169.254.169.254"},
		{atypIPv4, "10.1.2.3"},
		{atypIPv6, "::1"},
		{atypIPv6, "::ffff:127.0.0.1"},
		{atypDomain, "localhost"},               // a name resolving to loopback
		{atypDomain, "2606:4700:4700::1111%lo"}, // a zoned literal
	} {
		if _, code := connect(t, proxy, "", "", c.atyp, c.host, port, cmdConnect); code != repNotAllowed {
			t.Errorf("%s: reply %d, want %d (not allowed)", c.host, code, repNotAllowed)
		}
	}
}

func TestUnsupportedCommand(t *testing.T) {
	proxy := startServer(t, &Server{}, true)
	if _, code := connect(t, proxy, "", "", atypIPv4, "127.0.0.1", 9, 0x03); code != repCommandNotSupported {
		t.Errorf("UDP ASSOCIATE: reply %d, want %d", code, repCommandNotSupported)
	}
}

func TestConnectionRefused(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	host, port := splitHostPort(t, ln.Addr().String())
	ln.Close()
	proxy := startServer(t, &Server{}, true)
	if _, code := connect(t, proxy, "", "", atypIPv4, host, port, cmdConnect); code != repConnectionRefused {
		t.Errorf("reply %d, want %d", code, repConnectionRefused)
	}
}

func TestHandshakeTimeout(t *testing.T) {
	proxy := startServer(t, &Server{HandshakeTimeout: 200 * time.Millisecond}, true)
	c, err := net.Dial("tcp", proxy)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("silent client: read %v, want the server to close (EOF)", err)
	}
}

func TestMaxConns(t *testing.T) {
	host, port := splitHostPort(t, echoServer(t))
	s := &Server{MaxConns: 2}
	proxy := startServer(t, s, true)
	for i := 0; i < 2; i++ {
		if _, code := connect(t, proxy, "", "", atypIPv4, host, port, cmdConnect); code != repSucceeded {
			t.Fatalf("connection %d: reply %d", i, code)
		}
	}
	c, err := net.Dial("tcp", proxy)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	c.Write([]byte{5, 1, 0})
	if _, err := c.Read(make([]byte, 2)); err == nil {
		t.Error("a third connection was served")
	}
}

func TestCloseEndsEverything(t *testing.T) {
	host, port := splitHostPort(t, echoServer(t))
	s := &Server{}
	proxy := startServer(t, s, true)
	before := runtime.NumGoroutine()
	var conns []net.Conn
	for i := 0; i < 5; i++ {
		c, code := connect(t, proxy, "", "", atypIPv4, host, port, cmdConnect)
		if code != repSucceeded {
			t.Fatalf("reply %d", code)
		}
		conns = append(conns, c)
	}
	done := make(chan struct{})
	go func() { s.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not return")
	}
	for _, c := range conns {
		c.SetReadDeadline(time.Now().Add(time.Second))
		if _, err := c.Read(make([]byte, 1)); err == nil || strings.Contains(err.Error(), "timeout") {
			t.Errorf("client connection still open after Close: %v", err)
		}
	}
	time.Sleep(100 * time.Millisecond)
	if g := runtime.NumGoroutine(); g > before+2 {
		t.Errorf("goroutines: %d before connections, %d after Close", before, g)
	}
}

func TestHandshakeEvictsTheOldest(t *testing.T) {
	host, port := splitHostPort(t, echoServer(t))
	proxy := startServer(t, &Server{MaxHandshakes: 2}, true)
	var silent []net.Conn
	for range 2 {
		c, err := net.Dial("tcp", proxy)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		silent = append(silent, c)
		time.Sleep(50 * time.Millisecond) // keep them in order
	}
	if _, code := connect(t, proxy, "", "", atypIPv4, host, port, cmdConnect); code != repSucceeded {
		t.Fatalf("a client behind silent ones: reply %d", code)
	}
	silent[0].SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := silent[0].Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("oldest silent connection: read %v, want it closed (EOF)", err)
	}
	silent[1].SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if _, err := silent[1].Read(make([]byte, 1)); err == nil || err == io.EOF {
		t.Errorf("newer silent connection: read %v, want it still open", err)
	}
}

// shorten sets a relay limit for one test.
func shorten(t *testing.T, v *time.Duration, d time.Duration) {
	old := *v
	*v = d
	t.Cleanup(func() { *v = old })
}

// targetServer runs serve on each connection to a loopback listener.
func targetServer(t *testing.T, serve func(net.Conn)) (string, uint16) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); serve(c) }()
		}
	}()
	return splitHostPort(t, ln.Addr().String())
}

func TestRelayEndsWhenThePeerStopsReading(t *testing.T) {
	shorten(t, &writeTimeout, 300*time.Millisecond)
	ended := make(chan struct{})
	host, port := targetServer(t, func(c net.Conn) {
		buf := make([]byte, 64<<10)
		for {
			if _, err := c.Write(buf); err != nil {
				close(ended)
				return
			}
		}
	})
	proxy := startServer(t, &Server{}, true)
	if _, code := connect(t, proxy, "", "", atypIPv4, host, port, cmdConnect); code != repSucceeded {
		t.Fatalf("reply %d", code)
	}
	// The client reads nothing.
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the relay outlived a client that reads nothing")
	}
}

func TestRelayIdleTimeout(t *testing.T) {
	shorten(t, &idleTimeout, 300*time.Millisecond)
	// Data moving one way only keeps the relay up; then silence ends it.
	host, port := targetServer(t, func(c net.Conn) {
		for range 8 {
			time.Sleep(100 * time.Millisecond)
			if _, err := c.Write([]byte{'x'}); err != nil {
				return
			}
		}
		time.Sleep(10 * time.Second)
	})
	proxy := startServer(t, &Server{}, true)
	c, code := connect(t, proxy, "", "", atypIPv4, host, port, cmdConnect)
	if code != repSucceeded {
		t.Fatalf("reply %d", code)
	}
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	start := time.Now()
	got, err := io.ReadAll(c)
	if err != nil || len(got) != 8 {
		t.Fatalf("read %d bytes, err %v; want 8 and the relay closed", len(got), err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("relay closed after %v of silence", d)
	}
}

// trickleConn accepts at most step bytes per Write, then reports a write
// timeout, as a socket whose peer drains slowly does; with step 0 it
// accepts nothing.
type trickleConn struct {
	net.Conn
	step int
	got  []byte
}

func (c *trickleConn) SetWriteDeadline(time.Time) error { return nil }

func (c *trickleConn) Write(b []byte) (int, error) {
	n := min(len(b), c.step)
	c.got = append(c.got, b[:n]...)
	if n < len(b) {
		return n, os.ErrDeadlineExceeded
	}
	return n, nil
}

func TestWriteAllKeepsASlowReader(t *testing.T) {
	var last atomic.Int64
	slow := &trickleConn{step: 100}
	payload := bytes.Repeat([]byte("x"), relayBufSize)
	if err := writeAll(slow, payload, &last); err != nil || !bytes.Equal(slow.got, payload) {
		t.Errorf("a peer accepting a little at a time: %v, %d of %d bytes", err, len(slow.got), len(payload))
	}
	if last.Load() == 0 {
		t.Error("progress did not count as activity")
	}
	if err := writeAll(&trickleConn{step: 0}, payload, &last); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("a peer accepting nothing: %v, want the write timeout", err)
	}
}

// A Dial of another package takes the place of the rules, and its error can
// be the reply.
func TestOwnDial(t *testing.T) {
	host, port := splitHostPort(t, echoServer(t))
	proxy := startServer(t, &Server{DialTimeout: time.Hour, Dial: func(ctx context.Context, h, p string) (net.Conn, error) {
		if d, ok := ctx.Deadline(); !ok || time.Until(d) < 50*time.Minute || p != strconv.Itoa(int(port)) {
			t.Errorf("port %s, deadline %v", p, d)
		}
		if h != "echo.example" {
			return nil, fmt.Errorf("no such host: %w", ReplyError(repHostUnreachable))
		}
		return net.Dial("tcp", net.JoinHostPort(host, p))
	}}, false)
	c, code := connect(t, proxy, "", "", atypDomain, "echo.example", port, cmdConnect)
	c.Write([]byte("hi"))
	b := make([]byte, 2)
	if io.ReadFull(c, b); code != repSucceeded || string(b) != "hi" {
		t.Errorf("reply %d, %q", code, b)
	}
	if _, code := connect(t, proxy, "", "", atypDomain, "other.example", port, cmdConnect); code != repHostUnreachable {
		t.Errorf("reply %d, want %d", code, repHostUnreachable)
	}
}

// brokenConn fails with err once the connection inside it has ended.
type brokenConn struct {
	*net.TCPConn
	err error
}

func (c brokenConn) Read(b []byte) (int, error) {
	n, err := c.TCPConn.Read(b)
	if err == io.EOF {
		err = c.err
	}
	return n, err
}

// Only a cut resets the other connection, also after that has sent its end.
func TestRelayTellsCutFromEnd(t *testing.T) {
	for _, halfClosed := range []bool{false, true} {
		for _, c := range []struct{ err, want error }{{io.EOF, nil}, {io.ErrClosedPipe, nil}, {ErrCut, syscall.ECONNRESET}} {
			client, a := tcpPair(t)
			target, b := tcpPair(t)
			go func() {
				Relay(a, brokenConn{b, c.err})
				a.Close()
				b.Close()
			}()
			target.Write([]byte("part"))
			if halfClosed {
				client.CloseWrite()
				if _, err := target.Read(make([]byte, 1)); err != io.EOF {
					t.Errorf("the target got %v, want the end", err)
				}
			}
			io.ReadFull(client, make([]byte, 4))
			target.CloseWrite()
			if !halfClosed && c.err == io.EOF {
				client.CloseWrite() // or the relay goes on
			}
			if _, err := io.ReadAll(client); !errors.Is(err, c.want) {
				t.Errorf("%v (half closed: %v): the client got %v, want %v", c.err, halfClosed, err, c.want)
			}
		}
	}
}

func tcpPair(t *testing.T) (a, b *net.TCPConn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	d, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); d.Close() })
	return c.(*net.TCPConn), d.(*net.TCPConn)
}

func pipePair(t *testing.T) (a, b net.Conn) {
	a, b = net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	return a, b
}

func unixPair(t *testing.T) (a, b net.Conn) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	var conns [2]net.Conn
	for i, fd := range fds {
		f := os.NewFile(uintptr(fd), "")
		conns[i], err = net.FileConn(f) // has a copy of fd
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conns[i].Close() })
	}
	return conns[0], conns[1]
}

var pairs = map[string]func(*testing.T) (a, b net.Conn){"pipe": pipePair, "unix": unixPair}

// serveConn lets s serve c; the channel is closed when that has ended.
func serveConn(s *Server, c net.Conn, login bool) chan struct{} {
	done := make(chan struct{})
	go func() { s.ServeConn(c, login); close(done) }()
	return done
}

func waitFor(t *testing.T, done chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting: " + what)
	}
}

func allowLoopback(a netip.Addr) bool { return a.IsLoopback() || Allowed(a) }

func TestServeConn(t *testing.T) {
	host, port := splitHostPort(t, echoServer(t))
	for name, pair := range pairs {
		for _, c := range []struct {
			login          bool
			user, password string
			private        bool // the destination is refused
			want           byte
		}{
			{true, "u", "p", false, repSucceeded},
			{true, "u", "wrong", false, 0xFE},
			{true, "", "", false, 0xFF},
			{false, "", "", false, repSucceeded},
			{false, "u", "p", false, 0xFF}, // offers nothing but a login
			{true, "u", "p", true, repNotAllowed},
			{false, "", "", true, repNotAllowed},
		} {
			s := &Server{User: "u", Password: "p"}
			if !c.private {
				s.AllowDest = allowLoopback
			}
			client, served := pair(t)
			done := serveConn(s, served, c.login)
			code := request(t, client, c.user, c.password, atypIPv4, host, port, cmdConnect)
			if code != c.want {
				t.Errorf("%s, %+v: got %#x", name, c, code)
			}
			if code == repSucceeded {
				client.Write([]byte("hi"))
				b := make([]byte, 2)
				if io.ReadFull(client, b); string(b) != "hi" {
					t.Errorf("%s, %+v: echo %q", name, c, b)
				}
				client.Close()
			}
			waitFor(t, done, name+": the end of the connection")
			if _, err := served.Write([]byte("x")); !errors.Is(err, net.ErrClosed) && !errors.Is(err, io.ErrClosedPipe) {
				t.Errorf("%s, %+v: not closed: %v", name, c, err)
			}
			s.Close()
		}
	}
}

// A client may send its first data without waiting for any answer.
func TestServeConnKeepsEarlyData(t *testing.T) {
	host, port := splitHostPort(t, echoServer(t))
	for name, pair := range pairs {
		for _, login := range []bool{false, true} {
			s := &Server{User: "u", Password: "p", AllowDest: allowLoopback}
			client, served := pair(t)
			done := serveConn(s, served, login)
			sent, answers := []byte{5, 1, methodNoAuth}, []byte{5, methodNoAuth}
			if login {
				sent, answers = []byte{5, 1, methodPassword, 1, 1, 'u', 1, 'p'}, []byte{5, methodPassword, 1, 0}
			}
			sent = append(append(sent, 5, cmdConnect, 0, atypIPv4), netip.MustParseAddr(host).AsSlice()...)
			sent = append(binary.BigEndian.AppendUint16(sent, port), "early"...)
			answers = append(append(answers, 5, repSucceeded, 0, atypIPv4, 0, 0, 0, 0, 0, 0), "early"...)
			client.SetDeadline(time.Now().Add(5 * time.Second))
			go client.Write(sent)
			got := make([]byte, len(answers))
			if _, err := io.ReadFull(client, got); err != nil || !bytes.Equal(got, answers) {
				t.Errorf("%s, login %v: got %q, %v; want %q", name, login, got, err, answers)
			}
			client.Close()
			waitFor(t, done, name+": the end of the connection")
		}
	}
}

// The limit is one for the listener and ServeConn together, and a connection
// that has ended makes room.
func TestMaxConnsCountsBothKinds(t *testing.T) {
	host, port := splitHostPort(t, echoServer(t))
	s := &Server{MaxConns: 2}
	proxy := startServer(t, s, true)
	first, code := connect(t, proxy, "", "", atypIPv4, host, port, cmdConnect)
	if code != repSucceeded {
		t.Fatalf("reply %d", code)
	}
	client, served := pipePair(t)
	done := serveConn(s, served, false)
	if code := request(t, client, "", "", atypIPv4, host, port, cmdConnect); code != repSucceeded {
		t.Fatalf("reply %d", code)
	}

	refused, served := pipePair(t)
	waitFor(t, serveConn(s, served, false), "a connection too many through ServeConn")
	refused.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := refused.Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("a connection too many through ServeConn: %v, want it closed", err)
	}
	c, err := net.Dial("tcp", proxy)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("a connection too many from the listener: %v, want it closed", err)
	}

	client.Close()
	waitFor(t, done, "the end of the connection")
	if _, code := connect(t, proxy, "", "", atypIPv4, host, port, cmdConnect); code != repSucceeded {
		t.Errorf("after the end of one through ServeConn: reply %d", code)
	}
	first.Close()
}

// slowClose is a connection whose Close waits.
type slowClose struct {
	net.Conn
	closing chan struct{}
	wait    <-chan struct{}
	once    sync.Once
}

func (c *slowClose) Close() error {
	c.once.Do(func() { close(c.closing); <-c.wait })
	return c.Conn.Close()
}

// Silent connections of both kinds make room for new ones, and one that takes
// its time to close holds up no others.
func TestHandshakeEvictsServeConn(t *testing.T) {
	host, port := splitHostPort(t, echoServer(t))
	s := &Server{MaxHandshakes: 1}
	proxy := startServer(t, s, true)
	client, served := pipePair(t)
	ctx, release := context.WithCancel(context.Background())
	defer release()
	silent := &slowClose{Conn: served, closing: make(chan struct{}), wait: ctx.Done()}
	done := serveConn(s, silent, false)
	client.Write([]byte{5, 1, methodNoAuth}) // silent after the first answer
	io.ReadFull(client, make([]byte, 2))
	c, err := net.Dial("tcp", proxy)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	waitFor(t, silent.closing, "the silent connection to be closed")
	if _, code := connect(t, proxy, "", "", atypIPv4, host, port, cmdConnect); code != repSucceeded {
		t.Errorf("reply %d", code)
	}
	release()
	waitFor(t, done, "the end of the silent connection")
}

func TestCloseEndsServeConn(t *testing.T) {
	host, port := splitHostPort(t, echoServer(t))
	dialling := make(chan struct{})
	var dialled atomic.Bool
	s := &Server{Dial: func(ctx context.Context, h, p string) (net.Conn, error) {
		if h == "slow.example" {
			close(dialling)
			<-ctx.Done()
			time.Sleep(50 * time.Millisecond)
			dialled.Store(true)
			return nil, ctx.Err()
		}
		return net.Dial("tcp", net.JoinHostPort(h, p))
	}}
	var ends []chan struct{}
	start := func() net.Conn {
		client, served := unixPair(t)
		ends = append(ends, serveConn(s, served, false))
		return client
	}
	start() // silent
	if code := request(t, start(), "", "", atypIPv4, host, port, cmdConnect); code != repSucceeded {
		t.Fatalf("reply %d", code)
	}
	pending := start()
	go pending.Write(append([]byte("\x05\x01\x00\x05\x01\x00\x03\x0cslow.example"), 0, 80))
	waitFor(t, dialling, "the dial")

	closed := make(chan struct{})
	go func() { s.Close(); close(closed) }()
	waitFor(t, closed, "Close")
	if !dialled.Load() {
		t.Error("Close did not wait for a connection")
	}
	for _, done := range ends {
		waitFor(t, done, "the end of a connection")
	}
	client, served := pipePair(t)
	waitFor(t, serveConn(s, served, false), "a connection after Close")
	client.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := client.Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("a connection after Close: %v, want it closed", err)
	}
}

// ownConn is a connection that can tell a cut from an end, both ways.
type ownConn struct {
	net.Conn
	readErr error // in place of io.EOF
	ended   atomic.Bool
}

func (c *ownConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if err == io.EOF {
		err = c.readErr
	}
	return n, err
}

func (c *ownConn) CloseWrite() error {
	c.ended.Store(true)
	return c.Conn.(*net.UnixConn).CloseWrite()
}

// The connection learns whether the destination has sent everything, and the
// destination whether the client has.
func TestServeConnTellsCutFromEnd(t *testing.T) {
	for _, test := range []struct {
		name      string
		cutClient bool
		cutTarget bool
	}{{"end", false, false}, {"client cut", true, false}, {"target cut", false, true}} {
		near, target := tcpPair(t)
		s := &Server{Dial: func(context.Context, string, string) (net.Conn, error) { return near, nil }}
		client, served := unixPair(t)
		own := &ownConn{Conn: served, readErr: io.EOF}
		if test.cutClient {
			own.readErr = ErrCut
		}
		done := serveConn(s, own, false)
		if code := request(t, client, "", "", atypDomain, "a.example", 80, cmdConnect); code != repSucceeded {
			t.Fatalf("%s: reply %d", test.name, code)
		}
		if test.cutTarget {
			target.SetLinger(0)
			target.Close()
		} else {
			client.(*net.UnixConn).CloseWrite()
			var want error
			if test.cutClient {
				want = syscall.ECONNRESET
			}
			target.SetReadDeadline(time.Now().Add(5 * time.Second))
			if _, err := io.ReadAll(target); !errors.Is(err, want) {
				t.Errorf("%s: the destination got %v, want %v", test.name, err, want)
			}
			target.Close()
		}
		waitFor(t, done, test.name+": the end of the connection")
		if want := !test.cutClient && !test.cutTarget; own.ended.Load() != want {
			t.Errorf("%s: CloseWrite called: %v, want %v", test.name, !want, want)
		}
	}
}
