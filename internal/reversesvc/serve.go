package reversesvc

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"time"

	"github.com/net2share/dnstm/internal/binary"
	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/ratelog"
	"github.com/net2share/dnstm/internal/reverse"
	"github.com/net2share/dnstm/internal/socks"
)

// Serve runs the reverse tunnel tag of cfg until ctx ends.
func Serve(ctx context.Context, cfg *config.Config, tag string) error {
	if err := cfg.CheckReverse(tag); err != nil {
		return err
	}
	logf := newLogf()
	save := func(s *State) {
		if err := s.write(tag); err != nil {
			logf("state", "cannot save the state for 'reverse status': %v", err)
		}
	}
	if e := cfg.GetExitByTag(tag); e != nil {
		return serveOutside(ctx, e, logf, save)
	}
	return serveInside(ctx, cfg.GetBackendByTag(cfg.GetTunnelByTag(tag).Backend), logf, save)
}

type logFunc = func(kind, format string, args ...any)

// newLogf returns a function that limits most messages, but not those about
// changes of the state.
func newLogf() logFunc {
	logs := &ratelog.Logger{}
	return func(kind, format string, args ...any) {
		format = "[reverse] " + format
		if kind == change || kind == reverse.LogMain {
			logs.Change(format, args...)
		} else {
			logs.Printf(kind, format, args...)
		}
	}
}

// change is the kind of message for a change of what 'reverse status' shows.
const change = "change"

// serveInside takes the streams that the tunnel server delivers at the
// backend's address, and serves the proxy for this server's programs.
func serveInside(ctx context.Context, b *config.BackendConfig, logf logFunc, save func(*State)) error {
	programs, err := net.Listen("tcp", b.Reverse.Proxy)
	if err != nil {
		return err
	}
	defer programs.Close()
	// Last, when nothing can fail any more: the tunnel's service starts once
	// this listens, and a short moment is enough for that.
	streams, err := net.Listen("tcp", b.Address)
	if err != nil {
		return err
	}
	defer streams.Close()
	save(&State{})
	in := &reverse.Inside{Pool: reverse.Pool{Secret: b.Reverse.SecretBytes(), Logf: logf, Changed: func(servers []reverse.Server) {
		text := "no server is connected"
		for _, s := range servers {
			if s.Main {
				text = fmt.Sprintf("servers connected: %d, in use: %s", len(servers), Number(s.Number))
			}
		}
		logf(change, "%s", text)
		save(&State{Servers: servers})
	}}}
	s := &socks.Server{User: b.Reverse.User, Password: b.Reverse.Password, Dial: in.Dial, DialTimeout: reverse.DialTimeout, Logf: logf}
	defer context.AfterFunc(ctx, func() { s.Close() })()
	go in.Serve(streams)
	auth := "on"
	if b.Reverse.User == "" {
		auth = "off"
	}
	log.Printf("Reverse tunnel: SOCKS5 proxy listening on %s (authentication %s)", b.Reverse.Proxy, auth)
	return s.Serve(programs)
}

// serveOutside opens the tunnel, and connects to the destinations.
func serveOutside(ctx context.Context, e *config.ExitConfig, logf logFunc, save func(*State)) error {
	client, err := binary.NewDefaultManager().GetPath(binary.BinaryVayDNSClient)
	if err != nil {
		return fmt.Errorf("%w; 'dnstm reverse start -t %s' installs it", err, e.Tag)
	}
	o, err := reverse.NewOutside(e, client)
	if err != nil {
		return err
	}
	o.Logf = logf
	state := &State{Since: time.Now(), Problem: "starting"}
	last := ""
	say := func(text string) {
		if text != last {
			logf(change, "%s", text)
		}
		last = text
	}
	o.Changed = func(resolver string, problem error) {
		text := ""
		state.First = problem != nil && state.Resolver == ""
		if problem != nil {
			text = problem.Error()
		}
		switch {
		case problem == nil:
			say("the tunnel works, through " + resolver)
		case resolver != state.Resolver && errors.Is(problem, reverse.ErrNoAnswer):
			say("trying " + resolver)
		default:
			say("through " + resolver + ": " + text)
		}
		if (text == "") != (state.Problem == "") {
			state.Since = time.Now()
		}
		state.Number, state.Resolver, state.Problem = o.Number(), resolver, text
		save(state)
	}
	log.Printf("Reverse tunnel: this server is a way out for %s", e.Domain)
	o.Run(ctx)
	return nil
}
