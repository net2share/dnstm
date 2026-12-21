package socks

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"runtime"
	"strings"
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
		s.allowed = func(a netip.Addr) bool { return a.IsLoopback() || Allowed(a) }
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
	io.ReadFull(c, make([]byte, n+2))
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
		{atypDomain, "localhost"}, // a name resolving to loopback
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
