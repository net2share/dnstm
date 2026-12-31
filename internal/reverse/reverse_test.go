package reverse

import (
	"bytes"
	"context"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/net2share/dnstm/internal/socks"
)

// The tests in this file use real connections, with both sides together.

// tunnel stands for the DNS tunnel: it forwards connections until it is cut.
type tunnel struct {
	net.Listener
	to    string
	mu    sync.Mutex
	conns []net.Conn
	down  bool
}

func newTunnel(t *testing.T, to string) *tunnel {
	u := &tunnel{Listener: listen(t), to: to}
	go func() {
		for {
			a, err := u.Accept()
			if err != nil {
				return
			}
			b, err := net.Dial("tcp", u.to)
			if err != nil {
				a.Close()
				continue
			}
			u.mu.Lock()
			if u.down {
				a.Close()
				b.Close()
			}
			u.conns = append(u.conns, a, b)
			u.mu.Unlock()
			// As VayDNS: the end of one direction ends both.
			go func() { io.Copy(a, b); a.Close(); b.Close() }()
			go func() { io.Copy(b, a); a.Close(); b.Close() }()
		}
	}()
	return u
}

// cut breaks all connections, and new ones until down is false.
func (u *tunnel) cut(down bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.down = down
	for _, c := range u.conns {
		c.Close()
	}
	u.conns = nil
}

func listen(t *testing.T) net.Listener {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

type rig struct {
	*tunnel
	in        *Inside
	proxy     string
	connected atomic.Bool // what the inside server says
	works     atomic.Bool // what the outside server says
}

func newRig(t *testing.T) *rig {
	r := &rig{}
	logf := func(kind, format string, args ...any) { t.Logf(kind+": "+format, args...) }
	r.in = &Inside{Pool{Secret: secret, Logf: logf, Changed: func(s []Server) { r.connected.Store(len(s) > 0) }}}
	streams, proxy := listen(t), listen(t)
	r.tunnel, r.proxy = newTunnel(t, streams.Addr().String()), proxy.Addr().String()
	server := &socks.Server{Logf: logf, Dial: r.in.Dial, DialTimeout: DialTimeout}
	out := &Outside{Opener: Opener{Secret: secret, number: 1}, Logf: logf, MaxConns: 1000,
		Dial: func(ctx context.Context, host, port string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", port))
		}}
	out.Use, out.Changed = out.connect, func(err error) { r.works.Store(err == nil) }
	dial := func(ctx context.Context) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", r.tunnel.Addr().String())
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { r.in.Serve(streams) })
	wg.Go(func() { server.Serve(proxy) })
	wg.Go(func() { out.keep(context.Background(), ctx, dial) })
	t.Cleanup(func() { cancel(); streams.Close(); server.Close(); wg.Wait() })
	return r
}

// connect asks the proxy for host:port and returns its reply code.
func (r *rig) connect(t *testing.T, host string, port int) (*net.TCPConn, byte) {
	t.Helper()
	c, err := net.Dial("tcp", r.proxy)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(time.Minute))
	c.Write([]byte{5, 1, 0})
	c.Write(append(append([]byte{5, 1, 0, 3, byte(len(host))}, host...), byte(port>>8), byte(port)))
	reply := make([]byte, 12)
	if _, err := io.ReadFull(c, reply); err != nil {
		t.Fatal(err)
	}
	return c.(*net.TCPConn), reply[3]
}

func port(l net.Listener) int { return l.Addr().(*net.TCPAddr).Port }

// serve runs f for each connection to the returned port.
func serve(t *testing.T, f func(*net.TCPConn)) int {
	l := listen(t)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); f(c.(*net.TCPConn)) }()
		}
	}()
	return port(l)
}

func wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(time.Minute); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timeout: " + what)
		}
	}
}

// The server answers only once it knows that it has the whole request, so
// the end of one direction must get through while the other goes on.
func TestBothDirections(t *testing.T) {
	r := newRig(t)
	echo := serve(t, func(c *net.TCPConn) {
		b, _ := io.ReadAll(c)
		c.Write(b)
	})
	var wg sync.WaitGroup
	for i := range 60 { // more than there are spare streams
		wg.Go(func() {
			sent := random(1 + i*7000)
			c, code := r.connect(t, "echo.example", echo)
			if code != 0 {
				t.Errorf("reply %d", code)
				return
			}
			go func() { c.Write(sent); c.CloseWrite() }()
			if got, err := io.ReadAll(c); err != nil || !bytes.Equal(got, sent) {
				t.Errorf("%d bytes of %d, %v", len(got), len(sent), err)
			}
		})
	}
	wg.Wait()
	wait(t, "the streams in use to end", func() bool {
		r.in.mu.Lock()
		defer r.in.mu.Unlock()
		return len(r.in.main.streams) == Spare && len(r.in.main.idle) == Spare
	})
}

func TestRefusedByDestination(t *testing.T) {
	r := newRig(t)
	closed := listen(t)
	closed.Close()
	if _, code := r.connect(t, "closed.example", port(closed)); code != 5 {
		t.Errorf("a closed port: reply %d, want 5", code)
	}
}

// A download or upload that the tunnel cuts must not look complete, and new
// ones work as soon as the tunnel does.
func TestCut(t *testing.T) {
	r := newRig(t)
	data := random(100_000)
	gone := make(chan error, 2)
	web := serve(t, func(c *net.TCPConn) {
		c.Write(data)
		_, err := c.Read(make([]byte, 1))
		gone <- err
	})
	c, code := r.connect(t, "web.example", web)
	if _, err := io.ReadFull(c, make([]byte, len(data))); code != 0 || err != nil {
		t.Fatalf("reply %d, %v", code, err)
	}
	r.cut(true)
	for what, err := range map[string]error{"client": readOne(c), "destination": <-gone} {
		if err == nil || err == io.EOF {
			t.Errorf("after the cut, the %s got %v, want an error", what, err)
		}
	}
	wait(t, "both sides to notice", func() bool { return !r.connected.Load() && !r.works.Load() })

	time.AfterFunc(100*time.Millisecond, func() { r.cut(false) })
	c, code = r.connect(t, "web.example", web) // waits for the tunnel
	c.CloseWrite()
	if got, err := io.ReadAll(c); code != 0 || err != nil || !bytes.Equal(got, data) {
		t.Errorf("after the tunnel is back: reply %d, %d bytes, %v", code, len(got), err)
	}
	if err := <-gone; err != io.EOF {
		t.Errorf("the destination got %v, want the end", err)
	}
}

func readOne(c net.Conn) error {
	_, err := c.Read(make([]byte, 1))
	return err
}
