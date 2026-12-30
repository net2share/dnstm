package reverse

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

// openerTest is an outside server whose streams come to the test.
type openerTest struct {
	*Outside
	t       *testing.T
	streams chan net.Conn
	targets chan net.Conn // the ends of the connections to destinations
	ended   chan error
	stop    context.CancelFunc
	kill    context.CancelFunc // ends vaydns-client

	mu        sync.Mutex
	state     string // the last change
	changes   int
	signDelay time.Duration // of a sign of life
}

// slowSigns is an end of a stream where a sign of life takes a moment.
type slowSigns struct {
	net.Conn
	o *openerTest
}

func (c slowSigns) Write(p []byte) (int, error) {
	if len(p) == 1 && p[0] == replyAlive {
		c.o.mu.Lock()
		delay := c.o.signDelay
		c.o.mu.Unlock()
		time.Sleep(delay)
	}
	return c.Conn.Write(p)
}

func testOpener(t *testing.T, f func(t *testing.T, o *openerTest)) {
	synctest.Test(t, func(t *testing.T) {
		stop, cancel := context.WithCancel(t.Context())
		ctx, kill := context.WithCancel(t.Context())
		defer kill()
		o := &openerTest{kill: kill, t: t, streams: make(chan net.Conn, 100), targets: make(chan net.Conn, 100), ended: make(chan error, 1), stop: cancel}
		o.Outside = &Outside{
			Opener:   Opener{Secret: secret, number: 1},
			MaxConns: 3,
			Logf:     func(string, string, ...any) {},
			Dial: func(ctx context.Context, host, port string) (net.Conn, error) {
				switch host + ":" + port {
				case "web.example:443":
					a, b := memPipe()
					o.targets <- a
					return b, nil
				case "stuck.example:443": // takes no data
					a, b := net.Pipe()
					o.targets <- a
					return b, nil
				case "slow.example:443":
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return nil, fmt.Errorf("no %s:%s", host, port)
			},
		}
		o.Use = o.connect
		dial := func(context.Context) (net.Conn, error) {
			a, b := memPipe()
			o.streams <- a
			return slowSigns{b, o}, nil
		}
		changed := func(err error) {
			o.mu.Lock()
			defer o.mu.Unlock()
			o.state = fmt.Sprint(err)
			o.changes++
		}
		go func() { o.ended <- o.keep(ctx, stop, dial, changed) }()
		f(t, o)
		cancel()
		<-o.ended
		if len(o.spare) > 0 {
			t.Errorf("%d spare streams are left", len(o.spare))
		}
	})
}

// next checks that n streams were opened, reads their hello and returns them.
func (o *openerTest) next(n int, kind byte) []net.Conn {
	o.t.Helper()
	synctest.Wait()
	if len(o.streams) != n {
		o.t.Fatalf("%d new streams, want %d", len(o.streams), n)
	}
	var all []net.Conn
	for range n {
		c := <-o.streams
		if b := make([]byte, helloSize); !reads(c, b) || !bytes.Equal(b, helloOf(1, kind)) {
			o.t.Errorf("hello %x, want %x", b, helloOf(1, kind))
		}
		all = append(all, c)
	}
	return all
}

func (o *openerTest) want(state error, changes int) {
	o.t.Helper()
	synctest.Wait()
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.state != fmt.Sprint(state) || o.changes != changes {
		o.t.Errorf("%d changes, the last to %q; want %d, %q", o.changes, o.state, changes, fmt.Sprint(state))
	}
	o.changes = 0
}

// up accepts the first stream and those that follow.
func (o *openerTest) up() []net.Conn {
	o.t.Helper()
	first := o.next(1, helloFirst)
	first[0].Write([]byte{version})
	all := append(first, o.next(Spare-1, helloMore)...)
	for _, c := range all[1:] {
		c.Write([]byte{version})
	}
	synctest.Wait()
	return all
}

func (o *openerTest) isOver(want error) {
	o.t.Helper()
	synctest.Wait()
	select {
	case err := <-o.ended:
		if err != want {
			o.t.Errorf("ended with %v, want %v", err, want)
		}
		o.ended <- err
	default:
		o.t.Error("it goes on")
	}
}

func requestFor(host string) []byte {
	return append(append([]byte{askConnect, 0, 0, 0, 0, 0, 0, 0, 9, onThisStream, byte(len(host))}, host...), 443>>8, 443&0xff)
}

// ask asks for a destination and returns the answer.
func ask(t *testing.T, c net.Conn, host string) byte {
	t.Helper()
	c.Write(requestFor(host))
	b := make([]byte, 1)
	if !reads(c, b) {
		t.Fatal("no answer")
	}
	return b[0]
}

func TestKeepsSpareStreams(t *testing.T) {
	testOpener(t, func(t *testing.T, o *openerTest) {
		o.want(errNoAnswer, 1)
		s := o.up()
		o.want(nil, 1)
		for range 2 {
			s[0].Write([]byte{askThere})
			wantByte(t, s[0], "asked whether it is there", replyYes)
		}
		o.next(0, 0)

		// Each one in use gets a successor at once.
		if code := ask(t, s[0], "other.example"); code != 1 || !closed(s[0]) {
			t.Errorf("the destination failed: reply %d", code)
		}
		if code := ask(t, s[1], "web.example"); code != replyYes {
			t.Errorf("reply %d", code)
		}
		more, s0 := o.next(2, helloMore), s[1]
		for _, c := range more {
			c.Write([]byte{version})
		}
		web := <-o.targets
		s[1].Write([]byte{0, 2, 'h', 'i'})
		if b := make([]byte, 2); !reads(web, b) || string(b) != "hi" {
			t.Errorf("the destination got %q", b)
		}

		// One that breaks is replaced, and the tunnel still works, also if
		// all are used up for a moment.
		s[2].Close()
		o.next(0, 0)
		time.Sleep(retryMin)
		s = append(s[3:], more...)
		s = append(s, o.next(1, helloMore)...)
		s[len(s)-1].Write([]byte{version})
		for _, c := range s {
			ask(t, c, "other.example")
		}
		s0.Close()
		for _, c := range o.next(Spare, helloMore) {
			c.Write([]byte{version})
		}
		time.Sleep(2 * patience)
		o.next(0, 0)
		o.want(nil, 0)
	})
}

// While data only comes, one stream tells every second that this server is
// there.
func TestShowsThatItIsAlive(t *testing.T) {
	testOpener(t, func(t *testing.T, o *openerTest) {
		s := o.up()
		conn := s[0]
		ask(t, conn, "web.example")
		web := <-o.targets
		s = append(s[1:], o.next(1, helloMore)...)
		s[len(s)-1].Write([]byte{version})
		signs := func() (n int) {
			synctest.Wait()
			for _, c := range s {
				for len(c.(*memConn).in) > 0 {
					wantByte(t, c, "sign of life", replyAlive)
					n++
				}
			}
			return n
		}
		time.Sleep(5 * time.Minute)
		if n := signs(); n != 0 {
			t.Errorf("%d signs without data", n)
		}
		for range 100 {
			conn.Write([]byte{0, 1, 'x'})
			time.Sleep(99 * time.Millisecond)
		}
		if n := signs(); n < 8 || n > 10 {
			t.Errorf("%d signs in 10 s", n)
		}
		for range 100 {
			conn.Write([]byte{0, 1, 'x'})
			web.Write([]byte("y"))
			time.Sleep(99 * time.Millisecond)
		}
		if n := signs(); n > 1 {
			t.Errorf("%d signs although it sends data", n)
		}
	})
}

// A request that comes at the same moment gets its reply after the sign of
// life: later, that would be taken for data.
func TestSignOfLifeBeforeReply(t *testing.T) {
	testOpener(t, func(t *testing.T, o *openerTest) {
		o.MaxConns = 2 * Spare
		o.mu.Lock()
		o.signDelay = 200 * time.Millisecond
		o.mu.Unlock()
		s := o.up()
		ask(t, s[0], "web.example")
		time.Sleep(time.Millisecond)
		s[0].Write([]byte{0, 1, 'x'})
		time.Sleep(1100 * time.Millisecond)
		for _, c := range s[1:] {
			c.Write(requestFor("web.example"))
		}
		time.Sleep(time.Second)
		signs := 0
		for _, c := range s[1:] {
			var got []byte
			for len(c.(*memConn).in) > 0 {
				got = append(got, <-c.(*memConn).in...)
			}
			if len(got) == 2 && got[0] == replyAlive {
				signs++
				got = got[1:]
			}
			if !bytes.Equal(got, []byte{replyYes}) {
				t.Errorf("got %d, want the reply last", got)
			}
		}
		if signs != 1 {
			t.Errorf("%d signs of life, want 1", signs)
		}
	})
}

// A sign of life may be due just when a request has come: that must not end
// the reading of the rest.
func TestSignOfLifeWithRequest(t *testing.T) {
	testOpener(t, func(t *testing.T, o *openerTest) {
		c, request := o.up()[0].(*memConn), requestFor("web.example")
		o.Opener.mu.Lock() // the stream is still a spare one
		c.Write(request[:1])
		for len(c.out) > 0 {
			runtime.Gosched()
		}
		for s := range o.spare {
			s.SetReadDeadline(time.Now())
		}
		o.Opener.mu.Unlock()
		synctest.Wait()
		c.Write(request[1:])
		wantByte(t, c, "reply", replyYes)
	})
}

// If vaydns-client ends, a connection to a slow or stuck destination must not
// delay the next one. It is no goodbye: this server goes on.
func TestEndsWithTheClient(t *testing.T) {
	for _, host := range []string{"slow.example", "stuck.example"} {
		for range 20 {
			testOpener(t, func(t *testing.T, o *openerTest) {
				c := o.up()[0]
				c.Write(requestFor(host))
				if host == "stuck.example" {
					wantByte(t, c, "reply", replyYes)
					c.Write([]byte{0, 1, 'x'})
				}
				synctest.Wait()
				o.kill()
				o.isOver(context.Canceled)
				if n := len(c.(*memConn).in); n > 0 {
					t.Error("something was sent at the end")
				}
			})
		}
	}
}

func TestTriesAgainWithOneStream(t *testing.T) {
	testOpener(t, func(t *testing.T, o *openerTest) {
		s := o.up()
		ask(t, s[0], "web.example") // its successor gets no answer
		for _, c := range s[1:] {
			c.Close()
		}
		o.want(nil, 2)
		s[0].Close()
		o.want(errNoAnswer, 1)
		if !closed(o.next(1, helloMore)[0]) {
			t.Error("a stream of the old session is still open")
		}
		for _, pause := range []time.Duration{retryMin, 2 * retryMin, 4 * retryMin, 8 * retryMin} {
			time.Sleep(pause - time.Millisecond)
			o.next(0, 0)
			time.Sleep(time.Millisecond)
			o.next(1, helloFirst)[0].Close()
		}
		o.want(errNoAnswer, 0)
		time.Sleep(retryMax) // not longer
		s = o.up()
		o.want(nil, 1)
		s[0].Close()
		time.Sleep(retryMin) // not the last pause
		o.next(1, helloMore)
	})
}

func TestGivesUp(t *testing.T) {
	testOpener(t, func(t *testing.T, o *openerTest) {
		time.Sleep(patience - 2*time.Second)
		o.next(1, helloFirst)
		o.want(errNoAnswer, 1)
		if len(o.ended) > 0 {
			t.Error("too early")
		}
		time.Sleep(3 * time.Second)
		o.isOver(errNoAnswer)
	})
	// The tunnel stands still, although all streams look alive.
	testOpener(t, func(t *testing.T, o *openerTest) {
		s := o.up()
		time.Sleep(10 * patience)
		ask(t, s[0], "web.example")
		web := <-o.targets
		o.next(1, helloMore)
		for range 10 { // it is only busy
			time.Sleep(patience / 2)
			s[0].Write([]byte{0, 1, 'x'})
		}
		time.Sleep(patience - 2*time.Second)
		o.want(nil, 2)
		if closed(web) {
			t.Error("too early")
		}
		time.Sleep(3 * time.Second)
		o.isOver(errNoAnswer)
	})
	// Another resolver cannot help against a wrong secret.
	testOpener(t, func(t *testing.T, o *openerTest) {
		for range 100 {
			for _, c := range o.next(1, helloFirst) {
				c.Write([]byte{refused})
			}
			time.Sleep(retryMax)
		}
		o.want(errRefused, 2)
	})
}

// At the end, the other server is told on every stream that waits, also if it
// has just made a request there, and everything else ends.
func TestSaysGoodbye(t *testing.T) {
	testOpener(t, func(t *testing.T, o *openerTest) {
		s := o.up()
		connected, asked, late := s[0], s[1], s[2]
		ask(t, connected, "web.example")
		web := <-o.targets
		asked.Write(requestFor("slow.example"))
		opening := o.next(2, helloMore)
		begin := time.Now()
		o.stop()
		synctest.Wait()
		if !closed(web) || !closed(connected) {
			t.Error("a connection is still open")
		}
		late.Write(requestFor("web.example"))
		waiting := append(append(s[2:], opening...), asked)
		for i, c := range waiting {
			if i >= Spare-2 && i < Spare {
				c.Write([]byte{version})
			}
			if len(o.ended) > 0 {
				t.Fatal("ended before all streams were closed")
			}
			wantByte(t, c, fmt.Sprintf("stream %d", i), replyGoodbye)
			c.Close()
			synctest.Wait()
		}
		if len(o.targets) > 0 || len(o.streams) > 0 {
			t.Error("served a request or opened a stream after the goodbye")
		}
		o.isOver(context.Canceled)
		if took := time.Since(begin); took > time.Second {
			t.Errorf("that took %v", took)
		}
		o.want(nil, 2)
	})
	testOpener(t, func(t *testing.T, o *openerTest) {
		o.up()[0].Close()
		o.stop()
		time.Sleep(goodbyeTimeout - time.Second)
		if len(o.ended) > 0 || len(o.streams) > 0 {
			t.Error("did not wait for the other server, or opened a stream")
		}
		time.Sleep(time.Second)
		o.isOver(context.Canceled)
	})
	testOpener(t, func(t *testing.T, o *openerTest) {
		o.stop()
		o.isOver(context.Canceled) // nobody is there
	})
}

// fakeClient is the environment variable that makes this program behave as
// vaydns-client, with the address of the inside server.
const fakeClient = "DNSTM_TEST_VAYDNS_CLIENT"

func TestMain(m *testing.M) {
	if inside := os.Getenv(fakeClient); inside != "" {
		runFakeClient(inside)
		return
	}
	os.Exit(m.Run())
}

// What the fake client does with these resolvers.
const (
	ends   = "ends"   // it ends at once
	silent = "silent" // it takes connections, but nothing works
	good   = "good"
	slowly = "slowly" // it works after some time
	short  = "short"  // it ends once it has worked
)

func runFakeClient(inside string) {
	arg := func(name string) string { return os.Args[slices.Index(os.Args, name)+1] }
	resolver := arg("-udp")
	if resolver == ends || arg("-domain") != "t.example.com" {
		os.Exit(3)
	}
	ln, err := net.Listen("tcp", arg("-listen"))
	if err != nil {
		os.Exit(4)
	}
	switch resolver {
	case silent:
		time.Sleep(time.Hour)
	case slowly:
		time.Sleep(500 * time.Millisecond)
	}
	for i := 0; ; i++ {
		a, err := ln.Accept()
		if err != nil {
			os.Exit(5)
		}
		// The second stream comes after the first was accepted.
		if i == 1 && resolver == short {
			os.Exit(3)
		}
		b, err := net.Dial("tcp", inside)
		if err != nil {
			os.Exit(6)
		}
		go func() { io.Copy(a, b); a.Close() }()
		go func() { io.Copy(b, a); b.Close() }()
	}
}

func shorten(t *testing.T, v *time.Duration, d time.Duration) {
	old := *v
	*v = d
	t.Cleanup(func() { *v = old })
}

// runOpener runs an Opener until the wanted changes have come in this order,
// with or without others between them. The start of each is enough. It reports
// whether the inside server got a goodbye in the end.
func runOpener(t *testing.T, resolvers []string, want ...string) bool {
	if _, err := os.Stat("/proc/net/tcp"); err != nil {
		t.Skip(err)
	}
	streams := listen(t)
	in := &Inside{Pool{Secret: secret, Logf: func(string, string, ...any) {}, Changed: func([]Server) {}}}
	t.Setenv(fakeClient, streams.Addr().String())
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	changes := make(chan string)
	ctx, cancel := context.WithCancel(t.Context())
	o := &Opener{Client: self, Secret: secret, Args: []string{"-domain", "t.example.com"},
		Changed: func(resolver string, problem error) {
			change := resolver + " works"
			if problem != nil {
				change = resolver + " " + problem.Error()
			}
			select {
			case changes <- change:
			case <-ctx.Done():
			}
		}}
	for _, r := range resolvers {
		o.Resolvers = append(o.Resolvers, Resolver{r, []string{"-udp", r}})
	}
	inside, outside := make(chan struct{}), make(chan struct{})
	go func() { in.Serve(streams); close(inside) }()
	go func() { o.Run(ctx); close(outside) }()
	limit := time.After(time.Minute)
	for i := 0; i < len(want); {
		select {
		case c := <-changes:
			t.Log(c)
			if strings.HasPrefix(c, want[i]) {
				i++
			}
		case <-limit:
			t.Errorf("no change to %q", want[i])
			i = len(want)
		}
	}
	cancel()
	<-outside
	if _, err := syscall.Wait4(-1, nil, syscall.WNOHANG, nil); err != syscall.ECHILD {
		t.Errorf("a client is left: %v", err)
	}
	streams.Close()
	<-inside
	return in.left == o.number
}

func TestGoesOnToTheNextResolver(t *testing.T) {
	shorten(t, &patience, 2*time.Second)
	shorten(t, &minTry, 0)
	if !runOpener(t, []string{ends, silent, good},
		ends+" vaydns-client has ended (exit status 3)", silent+" no answer", good+" works") {
		t.Error("the client ended before the goodbye had arrived")
	}
}

func TestSlowTunnel(t *testing.T) {
	runOpener(t, []string{slowly}, slowly+" no answer", slowly+" works")
}

func TestStartsTheClientAgain(t *testing.T) {
	shorten(t, &minTry, 0)
	runOpener(t, []string{short}, short+" works", short+" vaydns-client has ended", short+" works")
}

// If a program of another user listens on the port, it does not get the secret.
func TestPortOfAnotherUser(t *testing.T) {
	old := waitListening
	t.Cleanup(func() { waitListening = old })
	waitListening = func(netip.AddrPort, int, time.Duration) error { return errors.New("a program of another user") }
	shorten(t, &minTry, 0)
	streams := listen(t)
	t.Setenv(fakeClient, streams.Addr().String())
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	var tries atomic.Int32
	o := &Opener{Client: self, Secret: secret, Args: []string{"-domain", "t.example.com"}, Resolvers: []Resolver{{good, []string{"-udp", good}}},
		Changed: func(_ string, err error) {
			if err == nil {
				t.Error("it works")
			}
			if tries.Add(1) == 3 {
				cancel()
			}
		}}
	got := make(chan error, 1)
	go func() { _, err := streams.Accept(); got <- err }()
	o.Run(ctx)
	streams.Close()
	if err := <-got; err == nil {
		t.Error("a stream was opened")
	}
}

func TestOpenerWithoutClient(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var starts []time.Time
	shorten(t, &minTry, 100*time.Millisecond)
	o := &Opener{Client: "/nonexistent", Resolvers: []Resolver{{Name: good}}, Changed: func(_ string, err error) {
		if err == nil {
			t.Error("it works")
		}
		if starts = append(starts, time.Now()); len(starts) == 3 {
			cancel()
		}
	}}
	o.Run(ctx)
	if d := starts[2].Sub(starts[0]); d < minTry {
		t.Errorf("3 tries within %v", d)
	}
}
