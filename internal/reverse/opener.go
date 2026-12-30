package reverse

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/net2share/dnstm/internal/proxy"
)

// Spare is how many streams wait at the other server for a use, so that a
// connection there does not need another trip through the tunnel. More at once
// wait for new streams. Idle ones send nothing, but each costs about ten DNS
// queries to open, which takes seconds with a resolver that allows few.
const Spare = 16

var (
	// ErrNoAnswer is also the state before the first answer could come.
	ErrNoAnswer = errors.New("no answer from the other server")
	errRefused  = errors.New("the other server refuses this one: the secret is wrong")
)

const (
	// retryMin and retryMax are the pauses after streams that did not work.
	retryMin = time.Second
	retryMax = 15 * time.Second
	// goodbyeTimeout is how long the other server has to take a goodbye.
	goodbyeTimeout = 3 * time.Second
)

// Limits for vaydns-client; variables so tests can shorten them.
var (
	// patience is how long a client goes on although nothing comes through the
	// tunnel. Then the next resolver gets its turn, or the only one a new
	// client.
	patience = 45 * time.Second
	// minTry is the shortest time between two starts.
	minTry = 5 * time.Second
)

// waitListening is a seam for tests.
var waitListening = proxy.WaitListening

// Resolver is one that the tunnel can use.
type Resolver struct {
	Name string   // for messages
	Args []string // vaydns-client's options for it
}

// Opener runs vaydns-client, through one resolver after the other, and keeps
// streams open at the other end of its tunnel.
type Opener struct {
	Client    string   // path of vaydns-client
	Args      []string // its options besides -listen and the resolver
	Resolvers []Resolver
	Secret    []byte
	// Changed is called with the resolver in use, and with nil once the
	// tunnel works or with what is wrong.
	Changed func(resolver string, problem error)
	// Use serves a stream on which the other server has made a request, whose
	// first byte it gets. The stream ends when it returns. When ctx ends, it
	// ends connections, and says goodbye if it has not replied yet.
	Use func(ctx context.Context, s *stream, request byte)

	number uint64
	traffic

	mu    sync.Mutex
	spare map[*stream]bool // the streams that wait at the other server
}

// Number returns the number that the other server knows this one by. It is
// for Changed: Run chooses it.
func (o *Opener) Number() uint64 { return o.number }

// Run keeps the tunnel open until ctx ends. Then it says goodbye.
func (o *Opener) Run(ctx context.Context) {
	o.number = rand.Uint64()
	for i := 0; ; i++ {
		resolver := o.Resolvers[i%len(o.Resolvers)]
		next := time.After(minTry)
		err := o.try(ctx, resolver)
		if ctx.Err() != nil {
			return
		}
		o.Changed(resolver.Name, err)
		select {
		case <-next:
		case <-ctx.Done():
			return
		}
	}
}

// try runs vaydns-client with this resolver until it does not work, or until
// stop ends.
func (o *Opener) try(stop context.Context, resolver Resolver) error {
	// The client must outlive stop, for the goodbye.
	ctx, cancel := context.WithCancelCause(context.WithoutCancel(stop))
	defer cancel(nil)
	port, err := proxy.FindAvailablePort()
	if err != nil {
		return err
	}
	listen := netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), uint16(port))
	args := append(append([]string{"-listen", listen.String()}, resolver.Args...), o.Args...)
	cmd := exec.CommandContext(ctx, o.Client, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	ended := make(chan struct{})
	go func() {
		cmd.Wait()
		cancel(fmt.Errorf("vaydns-client has ended (%v), see its messages in the log", cmd.ProcessState))
		close(ended)
	}()
	defer func() { cancel(nil); <-ended }()

	// Nobody else may get the secret, if another program took the port.
	listening, wait := make(chan error, 1), waitListening
	go func() { listening <- wait(listen, os.Geteuid(), 10*time.Second) }()
	select {
	case err := <-listening:
		if err != nil {
			return fmt.Errorf("vaydns-client does not listen on %s", listen)
		}
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-stop.Done():
		return stop.Err()
	}

	err = o.keep(ctx, stop, func(ctx context.Context) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", listen.String())
	}, func(problem error) { o.Changed(resolver.Name, problem) })
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
}

type event struct {
	kind eventKind
	err  error
}

type eventKind int

const (
	streamAccepted eventKind = iota
	streamFailed             // before it was accepted
	streamTaken              // for a request
	streamLost               // while it was idle
	streamDone               // after its use
)

// keep keeps streams open until ctx ends, until nothing has come through the
// tunnel for the time of patience, or, with a goodbye, until stop ends. All
// streams have ended when it returns.
func (o *Opener) keep(ctx, stop context.Context, dial func(context.Context) (net.Conn, error), changed func(error)) error {
	ctx, cancel := context.WithCancel(ctx)
	var streams sync.WaitGroup
	defer streams.Wait()
	defer cancel()
	events := make(chan event)
	tell := func(k eventKind, err error) {
		select {
		case events <- event{k, err}:
		case <-ctx.Done():
		}
	}

	// The streams of one session of the tunnel end together.
	var session context.Context
	endSession := func() {}
	newSession := func() {
		endSession()
		session, endSession = context.WithCancel(ctx)
	}
	newSession()
	opening, idle, used := 0, 0, 0
	broken := false        // whether a stream has failed since one was accepted
	problem := ErrNoAnswer // nil while the tunnel works
	changed(problem)
	pause := time.Duration(0)
	var resume, leave <-chan time.Time
	stopped := stop.Done()
	waiting := time.Now() // since when something must come through the tunnel; zero if nothing must
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		// The first stream tries whether the tunnel works, before the others.
		first := problem != nil
		want := Spare
		if first {
			want = 1
		}
		for resume == nil && leave == nil && opening+idle < want {
			opening++
			ctx := session
			streams.Go(func() { o.open(ctx, stop, dial, first, tell) })
		}
		if opening == 0 && idle > 0 {
			waiting = time.Time{}
		} else if waiting.IsZero() {
			waiting = time.Now()
		}

		select {
		case e := <-events:
			switch e.kind {
			case streamAccepted:
				opening--
				idle++
				pause, broken = 0, false
				if problem != nil {
					problem = nil
					changed(nil)
				}
			case streamTaken:
				idle--
				used++
			case streamDone:
				used--
			case streamFailed, streamLost:
				if e.kind == streamFailed {
					opening--
				} else {
					idle--
				}
				broken = true
				if resume == nil {
					pause = min(max(retryMin, 2*pause), retryMax)
					resume = time.After(pause)
				}
				if first && e.err != nil && e.err.Error() != problem.Error() {
					problem = e.err
					changed(problem)
				}
			}
			switch {
			case leave != nil:
				if opening+idle+used == 0 {
					return stop.Err()
				}
			case broken && problem == nil && idle+used == 0:
				problem = ErrNoAnswer
				changed(problem)
				newSession() // ends the streams that are still being opened
			}
		case <-resume:
			resume = nil
		case <-tick.C:
			last := o.heard.get()
			if last.After(o.sent.get()) {
				o.showAlive()
			}
			if waiting.After(last) {
				last = waiting
			}
			if !waiting.IsZero() && time.Since(last) >= patience {
				return ErrNoAnswer
			}
		case <-stopped:
			if problem != nil {
				return stop.Err()
			}
			stopped = nil // each stream says goodbye
			leave = time.After(goodbyeTimeout)
		case <-leave:
			return stop.Err()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// open opens a stream and waits until the other server uses it.
func (o *Opener) open(ctx, stop context.Context, dial func(context.Context) (net.Conn, error), first bool, tell func(eventKind, error)) {
	c, err := dial(ctx)
	if err != nil {
		tell(streamFailed, err)
		return
	}
	defer c.Close()
	// Its use ends with the tunnel, too. The stream is closed first: this is no
	// goodbye.
	use, cancel := context.WithCancel(stop)
	defer cancel()
	defer context.AfterFunc(ctx, func() { c.Close(); cancel() })()
	s := &stream{c, &o.traffic}
	if err := o.hello(s, first); err != nil {
		tell(streamFailed, err)
		return
	}
	tell(streamAccepted, nil)

	o.setSpare(s, true)
	stay := context.AfterFunc(stop, func() { s.Write([]byte{replyGoodbye}) })
	request := byte(askThere)
	for request == askThere {
		request, err = s.readByte()
		if errors.Is(err, os.ErrDeadlineExceeded) { // see showAlive
			s.SetReadDeadline(time.Time{})
			_, err = s.Write([]byte{replyAlive})
		} else if err == nil && request == askThere {
			_, err = s.Write([]byte{replyYes})
		}
		if err != nil {
			o.setSpare(s, false)
			tell(streamLost, nil)
			return
		}
	}
	o.setSpare(s, false)
	s.SetReadDeadline(time.Time{})
	if !stay() {
		// The goodbye was faster. This request goes to another server.
		io.Copy(io.Discard, c)
		tell(streamLost, nil)
		return
	}
	tell(streamTaken, nil)
	o.Use(use, s, request)
	tell(streamDone, nil)
}

func (o *Opener) setSpare(s *stream, is bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.spare == nil {
		o.spare = make(map[*stream]bool)
	}
	if is {
		o.spare[s] = true
	} else {
		delete(o.spare, s)
	}
}

// showAlive sends a sign of life. While the other server only sends, nothing
// else tells it that this one is there, and its questions wait behind its
// data.
func (o *Opener) showAlive() {
	o.mu.Lock()
	defer o.mu.Unlock()
	for s := range o.spare {
		// open writes it: from here it could come after the reply to a
		// request, and the other server would take it for data.
		s.SetReadDeadline(time.Now())
		return
	}
}

// hello asks the other server to accept a stream. It has no deadline: while
// there is no tunnel, vaydns-client keeps streams until there is one, and
// they get through at once then. It closes them if the tunnel breaks.
func (o *Opener) hello(s *stream, first bool) error {
	kind := byte(helloMore)
	if first {
		kind = helloFirst
	}
	hello := append([]byte{version, kind}, o.Secret...)
	if _, err := s.Write(binary.BigEndian.AppendUint64(hello, o.number)); err != nil {
		return ErrNoAnswer
	}
	switch answer, err := s.readByte(); {
	case err != nil:
		return ErrNoAnswer
	case answer != version:
		return errRefused
	}
	return nil
}
