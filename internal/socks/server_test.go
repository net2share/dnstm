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

// startServer runs s on a loopback port. allowLoopback lets it reach the
// test's own servers.
func startServer(t *testing.T, s *Server, allowLoopback bool) string {
	t.Helper()
	if allowLoopback {
		s.AllowDest = func(a netip.Addr) bool { return a.IsLoopback() || Allowed(a) }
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
		return c, 0xFF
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
			return c, 0xFE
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
	return c, rep[1]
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
