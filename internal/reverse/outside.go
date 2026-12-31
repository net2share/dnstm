package reverse

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/socks"
)

// queriesPerSocket is how many DNS queries the client sends from one port.
// With one for each, the connection table of a firewall on a small server
// fills up, and the kernel drops packets of everything there.
const queriesPerSocket = 50

// googleRate is how many DNS queries per second Google's resolvers get at most.
// After a minute with about 1000, Google can stop answering for the tunnel's
// domain for some 15 minutes, at all its addresses.
const googleRate = 700

var googleHosts = []string{"8.8.8.8", "8.8.4.4", "2001:4860:4860::8888", "2001:4860:4860::8844", "2001:4860:4860::6464", "2001:4860:4860::64",
	"dns.google", "dns.google.com", "8888.google", "dns64.dns.google"}

// requestTimeout is how long the rest of a request may take: it is sent
// together with the first byte.
const requestTimeout = 10 * time.Second

// Outside is the side that connects to the destinations. Its Opener opens
// the tunnel.
type Outside struct {
	Opener
	// MaxConns caps the connections to destinations.
	MaxConns int
	// Logf receives the problems, never a destination.
	Logf func(kind, format string, args ...any)
	// Dial connects to a destination; nil means socks.Dial, which refuses
	// this server's own and private addresses. Only tests set it.
	Dial func(ctx context.Context, host, port string) (net.Conn, error)

	conns atomic.Int64 // to destinations
}

// NewOutside returns the outside part for a reverse tunnel. client is the
// path of vaydns-client. The caller sets Changed and Logf.
func NewOutside(c *config.ExitConfig, client string) (*Outside, error) {
	args, resolvers, google := clientArgs(c), c.ResolvedResolvers(), 0
	for _, r := range resolvers {
		option, address, err := config.ParseResolver(r)
		if err != nil {
			return nil, err
		}
		args = append(args, option, address)
		if isGoogle(address) {
			google++
		}
	}
	switch {
	case google == 1 && len(resolvers) > 1:
		// The client has no limit for one of them alone. Each of the others
		// gets as many.
		args = append(args, "-rps-per-resolver", strconv.Itoa(googleRate))
	case google > 0:
		args = append(args, "-rps", strconv.Itoa(googleRate)) // for all together
	}
	o := &Outside{Opener: Opener{Client: client, Secret: c.SecretBytes(), Args: args}, MaxConns: socks.DefaultMaxConns()}
	o.Use = o.connect
	return o, nil
}

// isGoogle reports whether a resolver, as host:port or a URL, is Google's.
func isGoogle(address string) bool {
	host, _, _ := net.SplitHostPort(address)
	if u, err := url.Parse(address); err == nil && u.Scheme == "https" {
		host = u.Hostname()
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if ip, err := netip.ParseAddr(host); err == nil { // it can be written in several ways
		host = ip.Unmap().String()
	}
	return slices.Contains(googleHosts, host)
}

// clientArgs returns vaydns-client's options that do not depend on the
// resolvers.
func clientArgs(c *config.ExitConfig) []string {
	args := []string{"-pubkey", c.PubKey, "-domain", c.Domain, "-max-qname-len", strconv.Itoa(c.ResolvedMaxQnameLen()),
		"-udp-queries-per-socket", strconv.Itoa(queriesPerSocket)}
	add := func(name, value string) {
		if value != "" {
			args = append(args, name, value)
		}
	}
	add("-record-type", c.RecordType)
	add("-idle-timeout", c.IdleTimeout)
	add("-keepalive", c.KeepAlive)
	return args
}

// connect serves a request for a connection to a destination.
func (o *Outside) connect(ctx context.Context, s *stream, request byte) {
	defer o.conns.Add(-1)
	count := o.conns.Add(1)
	s.SetReadDeadline(time.Now().Add(requestTimeout))
	host, port, err := readRequest(s, request)
	s.SetReadDeadline(time.Time{})
	var target net.Conn
	if err == nil && count > int64(o.MaxConns) {
		err = errors.New("full")
		o.Logf("full", "%d connections open; refusing more", o.MaxConns)
	}
	if err == nil {
		target, err = o.dial(ctx, host, port)
	}
	if err == nil {
		defer target.Close()
		defer context.AfterFunc(ctx, func() { reset(s.Conn); target.Close() })()
	}
	switch {
	case ctx.Err() != nil:
		s.goodbye() // the inside server makes this request to another one
	case err != nil:
		s.Write([]byte{socks.ReplyCode(err)})
	default:
		if _, err := s.Write([]byte{replyYes}); err == nil {
			socks.Relay(&connection{stream: s, from: s, done: func() { s.Conn.Close() }}, target)
		}
	}
}

func (o *Outside) dial(ctx context.Context, host, port string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, socks.DefaultDialTimeout)
	defer cancel()
	if o.Dial != nil {
		return o.Dial(ctx, host, port)
	}
	return socks.Dial(ctx, host, port)
}

// reset closes a stream at once, without the data that the tunnel's client
// has not taken yet: it would delay the goodbye.
func reset(c net.Conn) {
	if tcp, ok := c.(*net.TCPConn); ok {
		tcp.SetLinger(0)
	}
	c.Close()
}

func readRequest(r io.Reader, request byte) (host, port string, err error) {
	var head [8 + 1 + 1]byte // connection number, where the answer goes, length of the host
	if request != askConnect {
		return "", "", errors.New("unknown request")
	}
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return "", "", err
	}
	b := make([]byte, int(head[9])+2)
	if _, err := io.ReadFull(r, b); err != nil {
		return "", "", err
	}
	if head[8] != onThisStream {
		return "", "", errors.New("unknown place for the answer")
	}
	n := len(b) - 2
	return string(b[:n]), strconv.Itoa(int(binary.BigEndian.Uint16(b[n:]))), nil
}
