package reverse

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

// The tests in this file run both sides, with several outside servers, tunnels
// that can stop, and the clock of synctest.

// memTunnel is the tunnel of one outside server.
type memTunnel struct {
	in       *insideTest
	delay    time.Duration // in each direction
	down, up *limit        // of the direction to and from the inside server

	mu     sync.Mutex
	open   chan struct{} // closed while data passes
	broken bool
	inside []net.Conn // the ends at the inside server
	all    []net.Conn
}

// limit is the speed that all streams share.
type limit struct {
	busy  chan struct{} // holds a value while data moves
	speed int           // in bytes per second
}

func newLimit(speed int) *limit { return &limit{make(chan struct{}, 1), speed} }

func (l *limit) wait(n int) {
	if l != nil {
		l.busy <- struct{}{}
		time.Sleep(time.Duration(n) * time.Second / time.Duration(l.speed))
		<-l.busy
	}
}

func newMemTunnel(in *insideTest) *memTunnel {
	u := &memTunnel{in: in, delay: 50 * time.Millisecond, open: make(chan struct{})}
	close(u.open)
	return u
}

func (u *memTunnel) dial(context.Context) (net.Conn, error) {
	a, b := memPipeOf(4)
	c, d := memPipeOf(4)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.inside = append(u.inside, d)
	u.all = append(u.all, b, d)
	if u.broken {
		b.Close()
		d.Close()
		return a, nil
	}
	go func() { u.in.ln <- c }()
	go u.forward(d, b, u.down)
	go u.forward(b, d, u.up)
	return a, nil
}

func (u *memTunnel) forward(to, from net.Conn, l *limit) {
	defer to.Close()
	defer from.Close()
	type packet struct {
		at   time.Time
		data []byte
	}
	queue := make(chan packet, 100)
	done := make(chan struct{})
	defer close(done)
	go func() {
		defer close(queue)
		buf := make([]byte, 4096)
		for {
			n, err := from.Read(buf)
			if err != nil {
				return
			}
			l.wait(n)
			select {
			case queue <- packet{time.Now().Add(u.delay), append([]byte(nil), buf[:n]...)}:
			case <-done:
				return
			}
		}
	}()
	for p := range queue {
		time.Sleep(time.Until(p.at))
		u.mu.Lock()
		open := u.open
		u.mu.Unlock()
		<-open
		if _, err := to.Write(p.data); err != nil {
			return
		}
	}
}

// freeze stops all data, and thaw lets it pass again.
func (u *memTunnel) freeze() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.open = make(chan struct{})
}

func (u *memTunnel) thaw() {
	u.mu.Lock()
	defer u.mu.Unlock()
	select {
	case <-u.open:
	default:
		close(u.open)
	}
}

// end breaks all streams.
func (u *memTunnel) end() {
	u.mu.Lock()
	u.broken = true
	for _, c := range u.all {
		c.Close()
	}
	u.mu.Unlock()
	u.thaw()
}

// outsideServer is one with the real Opener.
type outsideServer struct {
	*Outside
	tunnel *memTunnel
	stop   context.CancelFunc // in an orderly way
	kill   context.CancelFunc
	ended  chan struct{}
}

// startServer starts an outside server. Its destinations: web.example answers
// at once with its own number, slow.example after 25 s, load.example sends
// data without end.
func (in *insideTest) startServer(number uint64) *outsideServer {
	return in.startServerOn(number, newMemTunnel(in))
}

func (in *insideTest) startServerOn(number uint64, u *memTunnel) *outsideServer {
	stop, stopNow := context.WithCancel(context.Background())
	ctx, kill := context.WithCancel(context.Background())
	o := &outsideServer{tunnel: u, stop: stopNow, kill: kill, ended: make(chan struct{})}
	o.Outside = &Outside{Opener: Opener{Secret: secret, number: number}, MaxConns: 1000,
		Logf: func(string, string, ...any) {},
		Dial: func(ctx context.Context, host, _ string) (net.Conn, error) {
			if host == "slow.example" {
				select {
				case <-time.After(25 * time.Second):
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			a, b := memPipeOf(4)
			go func() {
				defer a.Close()
				data := []byte{byte(number)}
				if host == "load.example" {
					data = make([]byte, 16<<10)
				}
				for {
					if _, err := a.Write(data); err != nil || len(data) == 1 {
						break
					}
				}
				io.Copy(io.Discard, a)
			}()
			return b, nil
		}}
	o.Use, o.Changed = o.connect, func(error) {}
	go func() {
		o.keep(ctx, stop, u.dial)
		close(o.ended)
	}()
	return o
}

func (o *outsideServer) end() {
	o.kill()
	o.stop()
	<-o.ended
	o.tunnel.end()
}

// request asks web.example for the number of the server, and returns how long
// that took.
func (in *insideTest) request(t *testing.T, host string, want uint64) time.Duration {
	t.Helper()
	d := <-in.dialHost(host)
	if d.err != nil {
		t.Errorf("%s: %v after %v", host, d.err, d.took)
		return d.took
	}
	defer d.Close()
	if b := make([]byte, 1); !reads(d, b) || uint64(b[0]) != want {
		t.Errorf("%s: server %d, want %d", host, b[0], want)
	}
	return d.took
}

// testServers runs f with servers 1 and 2, of which 1 is the main one.
func testServers(t *testing.T, f func(t *testing.T, in *insideTest, a, b *outsideServer)) {
	testInside(t, func(t *testing.T, in *insideTest) {
		a := in.startServer(1)
		time.Sleep(time.Second)
		b := in.startServer(2)
		time.Sleep(time.Second)
		in.check(t, "two servers", "1*", "1* 2")
		if took := in.request(t, "web.example", 1); took != 2*a.tunnel.delay {
			t.Errorf("a request took %v", took)
		}
		f(t, in, a, b)
		a.end()
		b.end()
		time.Sleep(time.Minute)
	})
}

// The most that a request waits if the main server is suddenly gone: the
// question goes out, the other server answers, and it gets the request.
const longestChange = askAfter + goneAfter + 3*checkEvery + 4*50*time.Millisecond

func TestKilledServer(t *testing.T) {
	testServers(t, func(t *testing.T, in *insideTest, a, b *outsideServer) {
		a.tunnel.freeze() // the tunnel server notices nothing
		took := make(chan time.Duration, 40)
		for i := range 40 { // more than there are streams
			go func() { time.Sleep(time.Duration(i) * 10 * time.Millisecond); took <- in.request(t, "web.example", 2) }()
		}
		for range 40 {
			if d := <-took; d > longestChange {
				t.Errorf("a request took %v", d)
			}
		}
		if d := in.request(t, "web.example", 2); d > time.Second {
			t.Errorf("a later one took %v", d)
		}
		a.tunnel.end()
		in.check(t, "in the end", "main", "1 2*", "2*")
	})
}

func TestStoppedServer(t *testing.T) {
	testServers(t, func(t *testing.T, in *insideTest, a, b *outsideServer) {
		slow := make(chan time.Duration, 1)
		go func() { slow <- in.request(t, "slow.example", 2) }()
		time.Sleep(time.Second)
		begin := time.Now()
		a.stop()
		if took := in.request(t, "web.example", 2); took > time.Second {
			t.Errorf("a request took %v", took)
		}
		<-a.ended
		if took := time.Since(begin); took > time.Second {
			t.Errorf("the end took %v", took)
		}
		if took := <-slow; took < 26*time.Second || took > 27*time.Second {
			t.Errorf("the slow one took %v", took) // it began again
		}
		in.check(t, "in the end", "main", "2*")
	})
}

// Both servers are restarted, one after the other: an update, for example.
func TestRestartsOneAfterTheOther(t *testing.T) {
	testServers(t, func(t *testing.T, in *insideTest, a, b *outsideServer) {
		restart := func(old *outsideServer, number uint64) *outsideServer {
			old.stop()
			<-old.ended
			old.tunnel.end()
			return in.startServer(number)
		}
		stop := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(100 * time.Millisecond):
				}
				if d := <-in.dialHost("web.example"); d.err != nil || d.took > time.Second {
					t.Errorf("a request took %v: %v", d.took, d.err)
				} else {
					d.Close()
				}
			}
		})
		time.Sleep(5 * time.Second)
		a2 := restart(a, 3)
		time.Sleep(5 * time.Second)
		b2 := restart(b, 4)
		time.Sleep(5 * time.Second)
		close(stop)
		wg.Wait()
		in.check(t, "in the end", "main", "2*", "2* 3", "main", "3*", "3* 4")
		a2.end()
		b2.end()
	})
}

// The main server loses its tunnel for some seconds, but not the session.
func TestShortCut(t *testing.T) {
	testServers(t, func(t *testing.T, in *insideTest, a, b *outsideServer) {
		conn := <-in.dialHost("load.example")
		a.tunnel.freeze()
		time.AfterFunc(3*time.Second, a.tunnel.thaw)
		if took := in.request(t, "web.example", 1); took > 4*time.Second {
			t.Errorf("a request took %v", took)
		}
		in.check(t, "3 s")

		a.tunnel.freeze()
		time.AfterFunc(10*time.Second, a.tunnel.thaw)
		if took := in.request(t, "web.example", 2); took > longestChange {
			t.Errorf("a request took %v", took)
		}
		time.Sleep(time.Minute)
		in.request(t, "web.example", 2) // it has come back, and stands by
		in.check(t, "10 s", "main", "1 2*")
		if !reads(conn, make([]byte, 1000)) {
			t.Error("the connection did not survive")
		}
		conn.Close()
	})
}

// The main server's tunnel is so full in one direction that a reply takes 5 s
// and more.
func TestFullTunnel(t *testing.T) {
	for _, up := range []bool{false, true} {
		testServers(t, func(t *testing.T, in *insideTest, a, b *outsideServer) {
			// The streams that are open already have no limit.
			for range Spare {
				d := <-in.dialHost("web.example")
				defer d.Close()
			}
			time.Sleep(time.Second)
			if up {
				a.tunnel.up = newLimit(15_000)
			} else {
				a.tunnel.down = newLimit(8000)
			}
			for range Spare {
				d := <-in.dialHost("web.example")
				defer d.Close()
			}
			time.Sleep(10 * time.Second)
			var wg sync.WaitGroup
			var conns []net.Conn
			for range 12 {
				host := "load.example"
				if up {
					host = "web.example"
				}
				d := <-in.dialHost(host)
				if d.err != nil {
					t.Fatal(d.err)
				}
				conns = append(conns, d)
				wg.Go(func() {
					if !up {
						io.Copy(io.Discard, d)
						return
					}
					for data := make([]byte, 16<<10); ; {
						if _, err := d.Write(data); err != nil {
							return
						}
					}
				})
			}
			longest := time.Duration(0)
			for end := time.Now().Add(time.Minute); time.Now().Before(end); {
				longest = max(longest, in.request(t, "web.example", 1))
			}
			if longest < 4*time.Second {
				t.Errorf("not full enough for this test: %v (up %v)", longest, up)
			}
			in.check(t, "a minute later")
			for _, c := range conns {
				c.Close()
			}
			wg.Wait()
		})
	}
}

// At the same moment, or without any: no server is main twice, and requests
// wait for the first one.
func TestServersThatStartTogether(t *testing.T) {
	testInside(t, func(t *testing.T, in *insideTest) {
		first := in.dialHost("web.example")
		time.Sleep(time.Second)
		a, b := in.startServer(1), in.startServer(2)
		d := <-first
		if d.err != nil {
			t.Fatal(d.err)
		}
		n := make([]byte, 1)
		reads(d, n)
		d.Close()
		for range 50 {
			in.request(t, "web.example", uint64(n[0]))
			time.Sleep(time.Second)
		}
		a.end()
		b.end()
		time.Sleep(time.Minute)
	})
}

// A main server that comes and goes changes places once, not each time.
func TestServerThatComesAndGoes(t *testing.T) {
	testServers(t, func(t *testing.T, in *insideTest, a, b *outsideServer) {
		for range 5 {
			a.tunnel.end()
			time.Sleep(emptyAfter + checkEvery)
			in.request(t, "web.example", 2)
			a.tunnel.mu.Lock()
			a.tunnel.broken, a.tunnel.all = false, nil
			a.tunnel.mu.Unlock()
			time.Sleep(20 * time.Second)
			in.request(t, "web.example", 2)
		}
		in.check(t, "in the end", "2", "main", "2*", "2* 1", "2*", "2* 1", "2*", "2* 1", "2*", "2* 1", "2*", "2* 1")
	})
}
