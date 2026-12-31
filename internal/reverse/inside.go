package reverse

import (
	"context"
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"net"
	"strconv"
	"time"

	"github.com/net2share/dnstm/internal/socks"
)

const (
	// noStream is how long a connection waits for a stream. Usually there is
	// one; after an interruption the outside server first has to notice, or
	// another one has to take its place.
	noStream = 30 * time.Second
	// DialTimeout is how long a connection may take in all: that, and the
	// time that the outside server has for the destination.
	DialTimeout = 60 * time.Second
)

var errNoOutside = errors.New("no server that is a way out is connected, or it is too busy")

// Inside is the restricted server's side. The outside servers' streams come
// to its Pool.
type Inside struct{ Pool }

// Dial connects to host:port through the main outside server. It is for a
// socks.Server.
func (in *Inside) Dial(ctx context.Context, host, port string) (net.Conn, error) {
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || host == "" || len(host) > 255 {
		return nil, errors.New("not a destination")
	}
	target := binary.BigEndian.AppendUint64([]byte{askConnect}, rand.Uint64())
	target = append(append(target, onThisStream, byte(len(host))), host...)
	target = binary.BigEndian.AppendUint16(target, uint16(n))
	r := in.begin()
	defer in.end(r)
	for {
		s, err := in.wait(ctx)
		if err != nil {
			return nil, err
		}
		s.Write(target) // an error ends the stream, and so the wait for the reply
		select {
		case code, ok := <-s.reply:
			if !ok {
				continue // it broke, or its server is gone: nothing was sent to the destination
			}
			if code != replyYes {
				in.drop(s)
				return nil, socks.ReplyError(code)
			}
			return &connection{stream: &s.stream, from: &s.stream, done: func() { in.drop(s) }}, nil
		case <-ctx.Done():
			in.drop(s)
			return nil, ctx.Err()
		}
	}
}

// wait returns a stream of the main server, and waits for one if there is
// none.
func (in *Inside) wait(ctx context.Context) (*pooled, error) {
	timeout := time.NewTimer(noStream)
	defer timeout.Stop()
	for {
		s, news := in.take()
		if s != nil {
			return s, nil
		}
		select {
		case <-news:
		case <-timeout.C:
			in.Logf("none", "a connection was refused: %v", errNoOutside)
			return nil, errNoOutside
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
