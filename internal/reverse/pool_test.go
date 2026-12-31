package reverse

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/net2share/dnstm/internal/socks"
)

var secret = bytes.Repeat([]byte{7}, SecretSize)

// memListener takes connections in memory.
type memListener chan net.Conn

func (l memListener) Accept() (net.Conn, error) {
	if c, ok := <-l; ok {
		return c, nil
	}
	return nil, net.ErrClosed
}
func (l memListener) Close() error   { close(l); return nil }
func (l memListener) Addr() net.Addr { return nil }

type insideTest struct {
	*Inside
	ln memListener

	mu     sync.Mutex
	events []string // what was logged, and the servers when they changed
}

func (in *insideTest) event(s string) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.events = append(in.events, s)
}

// testInside runs f with an inside server, and closes its listener then.
func testInside(t *testing.T, f func(t *testing.T, in *insideTest)) {
	synctest.Test(t, func(t *testing.T) {
		in := &insideTest{ln: make(memListener)}
		in.Inside = &Inside{Pool{
			Secret: secret,
			Logf: func(kind, format string, args ...any) {
				t.Logf(kind+": "+format, args...)
				in.event(kind)
			},
			Changed: func(servers []Server) {
				var s []string // such as "1* 2"
				for _, srv := range servers {
					s = append(s, fmt.Sprint(srv.Number)+map[bool]string{true: "*"}[srv.Main])
				}
				in.event(strings.Join(s, " "))
			},
		}}
		ended := make(chan struct{})
		go func() { in.Serve(in.ln); close(ended) }()
		f(t, in)
		in.ln.Close()
		<-ended
		synctest.Wait()
		streams := 0
		for _, s := range in.servers {
			streams += len(s.streams) + len(s.idle)
		}
		if len(in.hellos)+streams+len(in.requests) > 0 || len(in.servers) > 1 {
			t.Errorf("left at the end: %d hellos, %d streams, %d requests, %d servers", len(in.hellos), streams, len(in.requests), len(in.servers))
		}
	})
}

// check checks what has happened since the last time.
func (in *insideTest) check(t *testing.T, what string, want ...string) {
	t.Helper()
	synctest.Wait()
	in.mu.Lock()
	defer in.mu.Unlock()
	if !slices.Equal(in.events, want) {
		t.Errorf("%s: %q, want %q", what, in.events, want)
	}
	in.events = nil
}

func (in *insideTest) dial() net.Conn {
	a, b := memPipe()
	in.ln <- a
	return b
}

func helloOf(number uint64, kind byte) []byte {
	return binary.BigEndian.AppendUint64(append([]byte{version, kind}, secret...), number)
}

// open opens a stream as an outside server does.
func (in *insideTest) open(t *testing.T, number uint64, kind byte) net.Conn {
	t.Helper()
	c := in.dial()
	c.Write(helloOf(number, kind))
	wantByte(t, c, "answer to the hello", version)
	synctest.Wait()
	return c
}

type dialed struct {
	net.Conn
	err  error
	took time.Duration
}

func (in *insideTest) dialHost(host string) chan dialed {
	d := make(chan dialed, 1)
	ctx, cancel := context.WithTimeout(context.Background(), DialTimeout)
	go func() {
		defer cancel()
		begin := time.Now()
		c, err := in.Dial(ctx, host, "443")
		d <- dialed{c, err, time.Since(begin)}
	}()
	synctest.Wait()
	return d
}

// wantTarget reads a request for a destination.
func wantTarget(t *testing.T, c net.Conn, want string) {
	t.Helper()
	wantByte(t, c, "request", askConnect)
	c.SetReadDeadline(time.Now().Add(time.Hour))
	defer c.SetReadDeadline(time.Time{})
	if host, port, err := readRequest(c, askConnect); host != want || port != "443" || err != nil {
		t.Fatalf("asked for %q, %q, %v; want %q", host, port, err, want)
	}
}

// answerQuestion answers "are you there", which the main server is asked when
// another one comes.
func answerQuestion(t *testing.T, c net.Conn) {
	t.Helper()
	wantByte(t, c, "question", askThere)
	c.Write([]byte{replyYes})
	synctest.Wait()
}

// nothing checks that nothing has come.
func nothing(t *testing.T, what string, conns ...net.Conn) {
	t.Helper()
	synctest.Wait()
	for i, c := range conns {
		if n := len(c.(*memConn).in); n > 0 || closed(c) {
			t.Errorf("%s: stream %d got something or was closed", what, i)
		}
	}
}

func wantDialed(t *testing.T, d chan dialed) net.Conn {
	t.Helper()
	synctest.Wait()
	select {
	case c := <-d:
		if c.err != nil {
			t.Fatal(c.err)
		}
		return c.Conn
	default:
		t.Fatal("not connected yet")
		return nil
	}
}

func TestHello(t *testing.T) {
	testInside(t, func(t *testing.T, in *insideTest) {
		wrong, wrongEnd := helloOf(1, helloMore), helloOf(1, helloMore)
		wrong[2]++
		wrongEnd[2+SecretSize-1]++
		for what, hello := range map[string][]byte{
			"wrong secret":  wrong,
			"wrong end":     wrongEnd,
			"unknown kind":  helloOf(1, 3),
			"no version":    append([]byte{0}, helloOf(1, helloMore)[1:]...),
			"other program": append([]byte("GET / HTTP/1.1\r\n"), secret...)[:helloSize],
		} {
			c := in.dial()
			c.Write(hello)
			wantByte(t, c, what, refused)
			if !closed(c) {
				t.Errorf("%s: still open", what)
			}
			in.check(t, what, "secret")
		}
		c := in.dial()
		c.Write(append([]byte{version + 1}, helloOf(1, helloMore)[1:]...))
		wantByte(t, c, "a newer version", version)
		in.check(t, "the right secret", "1*")
		c.Close()
		in.check(t, "the end of the last stream", "")
	})
}

func TestManyHellos(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in := &Inside{Pool{Logf: func(string, string, ...any) {}}}
		var c []net.Conn
		for range maxHellos + 2 {
			a, b := memPipe()
			in.addHello(a)
			c = append(c, b)
		}
		if len(in.hellos) != maxHellos || !closed(c[0]) || !closed(c[1]) || closed(c[2]) {
			t.Errorf("%d are open, want the newest %d", len(in.hellos), maxHellos)
		}
	})
}

// Servers that know the secret cannot use up everything here.
func TestManyStreams(t *testing.T) {
	testInside(t, func(t *testing.T, in *insideTest) {
		var c []net.Conn
		for range maxIdle + 2 {
			c = append(c, in.open(t, 1, helloMore))
		}
		if !closed(c[0]) || !closed(c[1]) || closed(c[2]) || len(in.servers[0].streams) != maxIdle {
			t.Errorf("%d streams, want the newest %d", len(in.servers[0].streams), maxIdle)
		}
		for n := range maxServers + 1 {
			in.open(t, uint64(n+2), helloFirst)
		}
		if len(in.servers) != maxServers || in.main != in.servers[0] {
			t.Errorf("%d servers, want %d", len(in.servers), maxServers)
		}
		in.mu.Lock()
		in.events = nil
		in.mu.Unlock()
	})
}

// Without the secret, streams last neither long nor crowd out others.
func TestStrangers(t *testing.T) {
	testInside(t, func(t *testing.T, in *insideTest) {
		var c []net.Conn
		for range maxHellos {
			c = append(c, in.dial())
		}
		in.check(t, "enough of them")
		c = append(c, in.dial())
		in.check(t, "one more", "full")
		if !closed(c[0]) || closed(c[1]) || closed(c[maxHellos]) {
			t.Error("not the oldest one was closed")
		}
		in.open(t, 1, helloMore) // closes c[1]
		in.check(t, "the right one among them", "full", "1*")

		time.Sleep(helloTimeout + time.Second)
		for i, c := range c {
			if !closed(c) {
				t.Errorf("stream %d is still open", i)
			}
		}
		in.check(t, "later") // the accepted one is still there
		for range maxHellos {
			in.dial()
		}
		in.check(t, "new ones")
	})
}

// All requests go to the server that came first, also if only another one
// has a stream.
func TestOneMainServer(t *testing.T) {
	testInside(t, func(t *testing.T, in *insideTest) {
		a, b := in.open(t, 1, helloFirst), in.open(t, 2, helloFirst)
		in.check(t, "two servers", "1*", "1* 2")
		answerQuestion(t, a)

		first := in.dialHost("a.example")
		wantTarget(t, a, "a.example")
		a.Write([]byte{replyYes})
		conn := wantDialed(t, first)
		second := in.dialHost("b.example")
		time.Sleep(askAfter / 2)
		nothing(t, "waiting for a stream", b)
		a2 := in.open(t, 1, helloMore)
		wantTarget(t, a2, "b.example")
		a2.Write([]byte{replyYes})
		conn2 := wantDialed(t, second)
		conn.Close()
		conn2.Close()
		b.Close()
		in.check(t, "all closed", "2", "")
	})
}

// A server that ends says so, and another one gets the requests without a
// reply at once. Connections stay.
func TestGoodbye(t *testing.T) {
	testInside(t, func(t *testing.T, in *insideTest) {
		idle2, idle3, used := in.open(t, 1, helloFirst), in.open(t, 1, helloMore), in.open(t, 1, helloMore)
		asked, idle := in.open(t, 1, helloMore), in.open(t, 1, helloMore)
		d := in.dialHost("used.example")
		wantTarget(t, idle, "used.example")
		used, idle = idle, used
		used.Write([]byte{replyYes})
		conn := wantDialed(t, d)
		waiting := in.dialHost("waiting.example")
		wantTarget(t, asked, "waiting.example")
		b := in.open(t, 2, helloFirst)
		in.check(t, "before", "1*", "1* 2")
		if b := make([]byte, 1); !reads(idle, b) {
			t.Error("not asked")
		}

		idle.Write([]byte{replyGoodbye}) // two at once
		idle3.Write([]byte{replyGoodbye})
		wantTarget(t, b, "waiting.example")
		in.check(t, "the main server ends", "main", "2*")
		b.Write([]byte{replyYes})
		if d := <-waiting; d.err != nil || d.took != 0 {
			t.Errorf("after %v: %v", d.took, d.err)
		} else {
			defer d.Close()
		}
		if !closed(asked) || !closed(idle) || !closed(idle2) || closed(used) {
			t.Error("want the streams closed that are not connected, and only those")
		}
		if !closed(in.open(t, 1, helloMore)) {
			t.Error("a stream that was on its way is still open")
		}
		in.check(t, "a late stream")
		go used.Write([]byte{0, 2, 'h', 'i'})
		if b := make([]byte, 2); !reads(conn, b) || string(b) != "hi" {
			t.Errorf("the old connection got %q", b)
		}
		conn.Close()

		// As the reply to a request, and without another server.
		c := in.open(t, 2, helloMore)
		late := in.dialHost("late.example")
		wantTarget(t, c, "late.example")
		c.Write([]byte{replyGoodbye})
		in.check(t, "the last one ends", "")
		time.Sleep(noStream / 2)
		again := in.open(t, 3, helloFirst)
		wantTarget(t, again, "late.example")
		again.Write([]byte{replyYes})
		wantDialed(t, late).Close()
		in.check(t, "a new one", "3*", "")
	})
}

// A standby server that ends changes nothing for the main one.
func TestStandbyEnds(t *testing.T) {
	testInside(t, func(t *testing.T, in *insideTest) {
		a, b := in.open(t, 1, helloFirst), in.open(t, 2, helloFirst)
		answerQuestion(t, a)
		b.Write([]byte{replyGoodbye})
		in.check(t, "goodbye", "1*", "1* 2", "1*")
		d := in.dialHost("a.example")
		wantTarget(t, a, "a.example")
		a.Write([]byte{replyYes})
		wantDialed(t, d).Close()
	})
}

func TestNoStreamLeft(t *testing.T) {
	testInside(t, func(t *testing.T, in *insideTest) {
		a, b := in.open(t, 1, helloFirst), in.open(t, 2, helloFirst)
		a.Close()
		in.check(t, "no stream", "1*", "1* 2", "2")
		time.Sleep(emptyAfter / 2)
		a = in.open(t, 1, helloMore)
		time.Sleep(time.Hour)
		in.check(t, "only for a moment", "1* 2")
		a.Close()
		d := in.dialHost("a.example")
		wantTarget(t, b, "a.example")
		b.Write([]byte{replyYes})
		if d := <-d; d.took < emptyAfter || d.took > emptyAfter+checkEvery {
			t.Errorf("waited %v", d.took)
		} else {
			defer d.Close()
		}
		in.check(t, "gone", "2", "main", "2*")
		in.open(t, 1, helloFirst)
		time.Sleep(time.Hour)
		in.check(t, "it is back, and stands by", "2* 1")
	})
}

// All servers were away, because the network of this one was. The main one may
// return a bit later than another.
func TestAllAway(t *testing.T) {
	testInside(t, func(t *testing.T, in *insideTest) {
		a, b := in.open(t, 1, helloFirst), in.open(t, 2, helloFirst)
		a.Close()
		synctest.Wait()
		b.Close()
		time.Sleep(time.Minute)
		b = in.open(t, 2, helloFirst)
		time.Sleep(goneAfter - time.Millisecond)
		in.open(t, 1, helloFirst).Close()
		in.check(t, "it stays the main one", "1*", "1* 2", "2", "", "2", "1* 2", "2")
		time.Sleep(emptyAfter + checkEvery)
		in.check(t, "it ends again", "main", "2*")
		b.Close()
		time.Sleep(time.Minute)
		in.open(t, 3, helloFirst)
		time.Sleep(goneAfter - time.Millisecond)
		in.check(t, "too early for another one", "", "3")
		time.Sleep(2 * checkEvery)
		in.check(t, "it did not come back", "main", "3*")
	})
}

// The reply of the old main server comes at the moment of the change. The
// request must get a connection that works, from either of them.
func TestReplyAtTheChange(t *testing.T) {
	for range 100 {
		testInside(t, func(t *testing.T, in *insideTest) {
			a, b := in.open(t, 1, helloFirst), in.open(t, 2, helloFirst)
			answerQuestion(t, a)
			b2 := in.open(t, 2, helloMore)
			d := in.dialHost("a.example")
			wantTarget(t, a, "a.example")
			for _, c := range []net.Conn{b, b2} {
				go func() {
					for request, buf := byte(askThere), make([]byte, 100); request == askThere; request = buf[0] {
						if _, err := c.Read(buf); err != nil {
							return
						}
						c.Write([]byte{replyYes})
					}
				}()
			}
			time.Sleep(askAfter + goneAfter + checkEvery)
			a.Write([]byte{replyYes})
			if d := <-d; d.err != nil {
				t.Error(d.err)
			} else {
				if _, err := d.Write([]byte("x")); err != nil {
					t.Error("got a connection that the pool had closed")
				}
				d.Close()
			}
		})
	}
}

// The main server is silent, for example because it was killed: the tunnel
// server notices that only later.
func TestSilentServer(t *testing.T) {
	testInside(t, func(t *testing.T, in *insideTest) {
		a, a2 := in.open(t, 1, helloFirst), in.open(t, 1, helloMore)
		b, b2 := in.open(t, 2, helloFirst), in.open(t, 2, helloMore)
		answerQuestion(t, a2)
		in.check(t, "before", "1*", "1* 2")
		time.Sleep(time.Hour)
		in.check(t, "silent, but nobody needs it")
		nothing(t, "without a request", a, a2, b, b2)

		d := in.dialHost("a.example")
		wantTarget(t, a2, "a.example")
		time.Sleep(askAfter - time.Millisecond)
		nothing(t, "too early for a question", a, b, b2)
		time.Sleep(checkEvery)
		synctest.Wait()
		wantByte(t, a, "question", askThere)
		wantByte(t, b2, "question", askThere)
		time.Sleep(goneAfter - checkEvery)
		nothing(t, "too early for the next question", b)
		time.Sleep(2 * checkEvery)
		wantByte(t, b, "question", askThere)
		time.Sleep(time.Minute / 4)
		in.check(t, "the other one is silent, too")
		b2.Write([]byte{replyYes})
		b.Write([]byte{replyYes})
		time.Sleep(goneAfter - time.Millisecond)
		in.check(t, "too early for a change")
		time.Sleep(2 * checkEvery)
		in.check(t, "gone", "main", "1 2*")
		synctest.Wait()
		if len(b.(*memConn).in) == 0 {
			b, b2 = b2, b // which one is asked first is open
		}
		wantTarget(t, b, "a.example")
		b.Write([]byte{replyYes})
		wantDialed(t, d).Close()
		if !closed(a2) || closed(a) {
			t.Error("want the stream closed that waited for a reply, and only that")
		}

		// It was only the network, but there is no way back.
		a.Write([]byte{replyYes})
		time.Sleep(time.Hour)
		in.check(t, "it is back")
		d = in.dialHost("b.example")
		wantTarget(t, b2, "b.example")
		b2.Write([]byte{replyYes})
		wantDialed(t, d).Close()
	})
}

// Any data from the main server shows that it is there, but not data that
// came before the question.
func TestBusyServer(t *testing.T) {
	testInside(t, func(t *testing.T, in *insideTest) {
		used, asked, a := in.open(t, 1, helloFirst), in.open(t, 1, helloMore), in.open(t, 1, helloMore)
		b := in.open(t, 2, helloFirst)
		answerQuestion(t, a)
		d := in.dialHost("used.example")
		wantTarget(t, a, "used.example")
		a, used = used, a
		used.Write([]byte{replyYes})
		conn := wantDialed(t, d)
		defer conn.Close()
		in.check(t, "before", "1*", "1* 2")

		waiting := in.dialHost("slow.example")
		wantTarget(t, asked, "slow.example")
		go func() {
			for b := make([]byte, 100); reads(conn, b[:1]); {
			}
		}()
		data := func(every, during time.Duration) {
			for end := time.Now().Add(during); time.Now().Before(end); time.Sleep(every) {
				used.Write([]byte{0, 1, 'x'})
			}
		}
		data(askAfter-checkEvery, 20*time.Second)
		nothing(t, "data all the time", a, b)
		data(askAfter+goneAfter/2, 20*time.Second) // so there are questions
		wantByte(t, a, "question", askThere)
		answerQuestion(t, b)
		in.check(t, "no answer to the question, but data")
		asked.Write([]byte{replyYes})
		wantDialed(t, waiting).Close()

		// Now it is gone.
		waiting = in.dialHost("b.example")
		answerQuestion(t, b)
		time.Sleep(goneAfter + 3*checkEvery)
		in.check(t, "gone", "main", "1 2*")
		wantTarget(t, b, "b.example")
		b.Write([]byte{replyYes})
		wantDialed(t, waiting).Close()
	})
}

// A sign of life counts, and is no reply.
func TestSignOfLife(t *testing.T) {
	testInside(t, func(t *testing.T, in *insideTest) {
		a, a2, b := in.open(t, 1, helloFirst), in.open(t, 1, helloMore), in.open(t, 2, helloFirst)
		answerQuestion(t, a2)
		d := in.dialHost("a.example")
		wantTarget(t, a2, "a.example")
		for range 20 {
			time.Sleep(time.Second)
			a.Write([]byte{replyAlive})
			a2.Write([]byte{replyAlive})
		}
		nothing(t, "alive all the time", a, a2, b)
		a2.Write([]byte{replyYes})
		wantDialed(t, d).Close()
		d = in.dialHost("b.example")
		wantTarget(t, a, "b.example") // it is still idle
		a.Write([]byte{replyYes})
		wantDialed(t, d).Close()
		in.check(t, "in the end", "1*", "1* 2", "2")
	})
}

// A slow destination is not the server's fault.
func TestSlowDestination(t *testing.T) {
	testInside(t, func(t *testing.T, in *insideTest) {
		for _, c := range []net.Conn{in.open(t, 1, helloFirst), in.open(t, 1, helloMore), in.open(t, 2, helloFirst)} {
			go func() { // answers questions, but not the request
				for b := make([]byte, 1); reads(c, b) && b[0] == askThere; {
					c.Write([]byte{replyYes})
				}
			}()
		}
		synctest.Wait()
		d := in.dialHost("slow.example")
		time.Sleep(DialTimeout / 2)
		in.check(t, "the main server stays", "1*", "1* 2")
		d2 := <-d
		if d2.err != context.DeadlineExceeded || d2.took != DialTimeout {
			t.Errorf("%v after %v", d2.err, d2.took)
		}
	})
}

// If the network of the inside server was away, the main server gets time to
// answer after another one has.
func TestMainServerAnswersLater(t *testing.T) {
	testInside(t, func(t *testing.T, in *insideTest) {
		a, a2 := in.open(t, 1, helloFirst), in.open(t, 1, helloMore)
		b := in.open(t, 2, helloFirst)
		answerQuestion(t, a2)
		d := in.dialHost("a.example")
		wantTarget(t, a2, "a.example")
		time.Sleep(10 * time.Second)
		answerQuestion(t, b)
		time.Sleep(goneAfter - checkEvery)
		answerQuestion(t, a)
		time.Sleep(goneAfter)
		in.check(t, "it stays", "1*", "1* 2")
		a2.Write([]byte{replyYes})
		wantDialed(t, d).Close()
	})
}

// The main server was started again and has a new number, but the tunnel
// server has not noticed that the old one is dead.
func TestRestartedServer(t *testing.T) {
	testInside(t, func(t *testing.T, in *insideTest) {
		old, old2 := in.open(t, 1, helloFirst), in.open(t, 1, helloMore)
		d := in.dialHost("old.example")
		wantTarget(t, old2, "old.example")
		time.Sleep(time.Second)
		c := in.open(t, 2, helloFirst)
		wantByte(t, old, "question, when the new one comes", askThere)
		time.Sleep(goneAfter - time.Millisecond)
		in.check(t, "before", "1*", "1* 2")
		in.open(t, 9, helloFirst).Close() // one more makes no difference
		time.Sleep(2 * checkEvery)
		in.check(t, "the new one takes its place", "1* 2 9", "1* 2", "main", "1 2*")
		wantTarget(t, c, "old.example")
		c.Write([]byte{replyYes})
		in.open(t, 2, helloMore)
		wantDialed(t, d).Close()

		// Nobody needs one this time. The next request does not wait.
		time.Sleep(time.Second)
		c = in.open(t, 3, helloFirst)
		time.Sleep(time.Hour)
		in.check(t, "without a request", "1 2* 3")
		d = in.dialHost("new.example")
		wantTarget(t, c, "new.example")
		c.Write([]byte{replyYes})
		in.check(t, "with one", "main", "1 2 3*")
		wantDialed(t, d).Close()
	})
}

// The tunnel broke, and the server has opened it again.
func TestFirstStreamReplacesDeadOnes(t *testing.T) {
	testInside(t, func(t *testing.T, in *insideTest) {
		used, asked, idle := in.open(t, 1, helloFirst), in.open(t, 1, helloMore), in.open(t, 1, helloMore)
		d := in.dialHost("used.example")
		wantTarget(t, idle, "used.example")
		used, idle = idle, used
		used.Write([]byte{replyYes})
		conn := wantDialed(t, d)
		waiting := in.dialHost("waiting.example")
		wantTarget(t, asked, "waiting.example")

		b := in.open(t, 2, helloFirst)
		c := in.open(t, 1, helloFirst)
		wantTarget(t, c, "waiting.example")
		c.Write([]byte{replyYes})
		wantDialed(t, waiting).Close()
		wantByte(t, idle, "question", askThere) // when the other server came
		if !closed(used) || !closed(asked) || !closed(idle) || closed(b) {
			t.Error("want all of its streams closed, and no others")
		}
		if _, err := conn.Read(make([]byte, 1)); err != socks.ErrCut {
			t.Errorf("the old connection: %v", err)
		}
		conn.Close()
		in.check(t, "it is still the main server", "1*", "1* 2", "2")
	})
}

// Behind overloaded resolvers, answers come late. If a main server that was
// replaced was only slow, the next one gets more time. That goes back in quiet
// times. A server that is gone or was away does not count.
func TestSlowServers(t *testing.T) {
	testInside(t, func(t *testing.T, in *insideTest) {
		// How late a server answers a request, and the questions that come
		// askAfter later, and how many of those it got.
		var delay, questions [30]atomic.Int64
		open := func(number uint64, kind byte) {
			c := in.open(t, number, kind)
			go func() {
				for ask := make([]byte, 1); ; {
					if _, err := c.Read(ask); err != nil {
						return
					}
					after := time.Duration(delay[number].Load())
					if ask[0] == askConnect {
						readRequest(c, askConnect)
					} else {
						questions[number].Add(1)
						after = max(after-askAfter, 0)
					}
					time.AfterFunc(after, func() { c.Write([]byte{replyYes}) })
				}
			}()
		}
		main, other := uint64(1), uint64(2)
		// request makes one while the main server answers so much later than the
		// other one, and returns how much later the reply comes.
		request := func(later time.Duration) time.Duration {
			t.Helper()
			for range 3 {
				open(main, helloMore)
				open(other, helloMore)
			}
			delay[main].Store(int64(askAfter + later))
			d := <-in.dialHost("a.example")
			if d.err != nil {
				t.Fatalf("%v later: %v", later, d.err)
			}
			d.Close()
			return d.took - askAfter
		}
		stays := func(later time.Duration) {
			t.Helper()
			if took := request(later); took != later {
				t.Errorf("reply of the main server after %v, want %v", took, later)
			}
			time.Sleep(2 * askAfter) // for the rest of its answers
			delay[main].Store(0)
		}
		// replaced wants the other one to take the place of the main server
		// after that time.
		replaced := func(when string, later, after time.Duration) {
			t.Helper()
			if took := request(later); (took - after).Abs() > 5*checkEvery {
				t.Errorf("%s: replaced after %v, want %v", when, took, after)
			}
			if main, other = other, main; later < time.Hour {
				time.Sleep(later)
				delay[other].Store(0)
			} else {
				other = max(main, other) + 1
			}
		}
		const never = 24 * time.Hour
		open(main, helloFirst)
		open(other, helloFirst)

		// The other one may be better: a slow main server gets no more time.
		for range 3 {
			stays(goneAfter - 2*checkEvery)
		}
		replaced("gone", never, goneAfter)
		replaced("the one before was gone", goneAfter+time.Second, goneAfter)
		replaced("the one before was only slow", 10*time.Second, 2*(goneAfter+time.Second))
		replaced("the one before was slower", 20*time.Second, goneAtMost)

		// If the network here was away, no server answers. One question is enough.
		before := questions[other].Load()
		delay[other].Store(int64(askAfter + goneAtMost*2/3))
		stays(goneAtMost * 2 / 3)
		if n := questions[other].Load() - before; n != 1 {
			t.Errorf("asked %d times, want 1", n)
		}
		delay[other].Store(0)

		time.Sleep(calmAfter / 4)
		stays(goneAtMost / 3)
		time.Sleep(calmAfter / 2)
		replaced("still slow", never, goneAtMost)
		stays(goneAtMost / 5)
		time.Sleep(calmAfter / 2)
		replaced("after a quiet minute", never, goneAtMost/2)
		time.Sleep(2 * calmAfter)
		was := main
		replaced("after some more", never, goneAfter)
		time.Sleep(time.Minute)
		open(was, helloFirst)
		time.Sleep(checkEvery)
		replaced("the one before was away", never, goneAfter)
	})
}
