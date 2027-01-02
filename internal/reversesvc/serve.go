package reversesvc

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/url"
	"strings"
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

// severalResolvers is the first version of vaydns-client that takes more than
// one resolver.
const severalResolvers = "v0.4.1"

// severalDomains is the first version of vaydns-client that uses more than one
// domain. Older ones take only the last one.
const severalDomains = "v0.4.3"

// serveOutside opens the tunnel, and connects to the destinations.
func serveOutside(ctx context.Context, e *config.ExitConfig, logf logFunc, save func(*State)) error {
	client, err := binary.NewDefaultManager().GetPath(binary.BinaryVayDNSClient)
	if err != nil {
		return fmt.Errorf("%w; 'dnstm reverse start -t %s' installs it", err, e.Tag)
	}
	state := &State{Since: time.Now(), Problem: "starting"}
	used := *e
	used.Resolvers = nil
	var names, hints []string
	for _, r := range e.ResolvedResolvers() {
		// With such a one, vaydns-client would not start.
		if err := config.CheckResolverPort(r); err != nil {
			hints = append(hints, fmt.Sprintf("the resolver %s is not used: %v", resolverName(r), err))
			continue
		}
		used.Resolvers, names = append(used.Resolvers, r), append(names, resolverName(r))
	}
	if len(names) == 0 {
		// If it ended, systemd would start it again and again.
		state.Problem = strings.Join(hints, "; ")
		log.Printf("[reverse] %s", state.Problem)
		save(state)
		<-ctx.Done()
		return nil
	}
	if len(names) > 1 && !binary.IsAtLeast(client, severalResolvers) {
		// An older one, left by an update of dnstm alone, takes only one.
		used.Resolvers, names = used.Resolvers[:1], names[:1]
		hints = append(hints, fmt.Sprintf("vaydns-client is older than %s and uses only %s. For a newer one: 'dnstm reverse start -t %s'", severalResolvers, names[0], e.Tag))
	}
	if len(e.Domains) > 0 && !binary.IsAtLeast(client, severalDomains) {
		used.Domains = nil
		hints = append(hints, fmt.Sprintf("vaydns-client is older than %s and uses only %s. For a newer one: 'dnstm reverse start -t %s'", severalDomains, e.Domain, e.Tag))
	}
	state.Hint = strings.Join(hints, "; ")
	o, err := reverse.NewOutside(&used, client)
	if err != nil {
		return err
	}
	o.Logf = logf
	last := ""
	say := func(text string) {
		if text != last {
			logf(change, "%s", text)
		}
		last = text
	}
	o.Changed = func(problem error) {
		text := ""
		if problem != nil {
			text = problem.Error()
		}
		state.First = problem != nil && state.Number == 0
		switch {
		case problem == nil:
			say("the tunnel works")
		case state.First:
			say("connecting")
		default:
			say("the tunnel does not work: " + text)
		}
		if (text == "") != (state.Problem == "") {
			state.Since = time.Now()
		}
		state.Number, state.Problem = o.Number(), text
		save(state)
	}
	log.Printf("Reverse tunnel: this server is a way out for %s, through %s", strings.Join(used.AllDomains(), ", "), strings.Join(names, ", "))
	if state.Hint != "" {
		log.Printf("[reverse] %s", state.Hint)
	}
	o.Run(ctx)
	return nil
}

// resolverName returns a resolver for the log. The rest of a URL may identify
// the user.
func resolverName(r string) string {
	if u, err := url.Parse(r); err == nil && u.Scheme == "https" {
		return "https://" + u.Host
	}
	return r
}
