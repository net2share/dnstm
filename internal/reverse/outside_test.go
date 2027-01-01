package reverse

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/net2share/dnstm/internal/config"
)

func TestMaxConns(t *testing.T) {
	testOpener(t, func(t *testing.T, o *openerTest) {
		s := o.up()
		for i := range o.MaxConns {
			if code := ask(t, s[i], "web.example"); code != replyYes {
				t.Errorf("reply %d", code)
			}
		}
		if code := ask(t, s[o.MaxConns], "web.example"); code != 1 {
			t.Errorf("one more: reply %d", code)
		}
		s[0].Close()
		synctest.Wait()
		if code := ask(t, s[o.MaxConns+1], "web.example"); code != replyYes {
			t.Errorf("after one has ended: reply %d", code)
		}
	})
}

// What this version does not know is refused, not left without a reply.
func TestUnknownRequests(t *testing.T) {
	testOpener(t, func(t *testing.T, o *openerTest) {
		s := o.up()
		for i, request := range []byte{2, 3} {
			s[i].Write([]byte{request})
			wantByte(t, s[i], "another request", 1)
		}
		request := requestFor("web.example")
		request[9] = 1
		s[2].Write(request)
		wantByte(t, s[2], "answer in another place", 1)
		if len(o.targets) > 0 {
			t.Error("connected")
		}
	})
}

// Half a request does not keep a place for long.
func TestHalfRequest(t *testing.T) {
	testOpener(t, func(t *testing.T, o *openerTest) {
		c := o.up()[0]
		c.Write([]byte{askConnect})
		time.Sleep(requestTimeout - time.Millisecond)
		if closed(c) {
			t.Error("too early")
		}
		time.Sleep(time.Millisecond)
		wantByte(t, c, "half a request", 4)
		if !closed(c) || o.conns.Load() != 0 {
			t.Errorf("it is still open, %d connections", o.conns.Load())
		}
		// The time is not for what follows, such as a goodbye much later.
		s := o.next(1, helloMore)[0]
		s.Write([]byte{version})
		s.Write(requestFor("slow.example"))
		time.Sleep(2 * requestTimeout)
		o.stop()
		wantByte(t, s, "at the end", replyGoodbye)
		if closed(s) {
			t.Error("it did not wait for the other server")
		}
	})
}

// A destination that takes no data does not hold up the end.
func TestStopsStalledConnections(t *testing.T) {
	testOpener(t, func(t *testing.T, o *openerTest) {
		s := o.up()
		ask(t, s[0], "stuck.example")
		<-o.targets
		s[0].Write([]byte{0, 1, 'x'})
		waiting := append(s[1:], o.next(1, helloMore)...)
		o.stop()
		for _, c := range waiting {
			c.Close()
		}
		o.isOver(context.Canceled)
	})
}

// Data that the tunnel's client has not taken yet would delay the goodbye.
func TestStopsWithoutTheRest(t *testing.T) {
	ln := listen(t)
	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	c, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	web, target := net.Pipe()
	defer web.Close()
	o := &Outside{MaxConns: 1, Dial: func(context.Context, string, string) (net.Conn, error) { return target, nil }}
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() { o.connect(ctx, &stream{c, new(traffic)}, askConnect); close(ended) }()
	client.Write(requestFor("web.example")[1:])
	wantByte(t, client, "reply", replyYes)
	web.Write(make([]byte, 10_000))
	web.Write(make([]byte, 1)) // so the relay has passed on what was before
	cancel()
	<-ended
	if _, err := io.ReadAll(client); !errors.Is(err, syscall.ECONNRESET) {
		t.Errorf("got %v, want a reset", err)
	}
}

func TestNewOutside(t *testing.T) {
	key := strings.Repeat("07", 32)
	for want, c := range map[string]config.ExitConfig{
		"-pubkey KEY -domain t.example.com -max-qname-len 253 -udp-queries-per-socket 50 -udp 8.8.8.8:53 -udp 1.1.1.1:53 -rps-per-resolver 700": {},
		"-pubkey KEY -domain t.example.com -max-qname-len 101 -udp-queries-per-socket 50 -record-type cname -idle-timeout 30s -keepalive 5s -udp 9.9.9.9:53 -dot 1.1.1.1:853": {
			MaxQnameLen: 101, RecordType: "cname", IdleTimeout: "30s", KeepAlive: "5s", Resolvers: []string{"9.9.9.9", "tls://1.1.1.1"}},
		// Google's need not be the first one.
		"-pubkey KEY -domain t.example.com -max-qname-len 253 -udp-queries-per-socket 50 -tcp 9.9.9.9:53 -doh https://dns.google/dns-query -rps-per-resolver 700": {
			Resolvers: []string{"tcp://9.9.9.9", "https://dns.google/dns-query"}},
		"-pubkey KEY -domain t.example.com -max-qname-len 253 -udp-queries-per-socket 50 -udp 8.8.8.8:53 -rps 700": {Resolvers: []string{"8.8.8.8"}},
		// Two of Google's have one limit in common.
		"-pubkey KEY -domain t.example.com -max-qname-len 253 -udp-queries-per-socket 50 -tcp 9.9.9.9:53 -udp 8.8.8.8:53 -doh https://dns.google/dns-query -udp 1.1.1.1:53 -rps 700": {
			Resolvers: []string{"tcp://9.9.9.9", "8.8.8.8", "https://dns.google/dns-query", "1.1.1.1"}},
	} {
		c.Domain, c.PubKey, c.Secret = "t.example.com", key, key
		o, err := NewOutside(&c, "/client")
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.ReplaceAll(strings.Join(o.Args, " "), key, "KEY"); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
		if o.Client != "/client" || string(o.Secret) != string(secret) || o.MaxConns <= 0 || o.Use == nil {
			t.Errorf("%+v", o)
		}
	}
	if _, err := NewOutside(&config.ExitConfig{Resolvers: []string{"quic://1.1.1.1"}}, ""); err == nil {
		t.Error("an unknown kind of resolver was accepted")
	}
}

func TestIsGoogle(t *testing.T) {
	for resolver, want := range map[string]bool{
		"8.8.8.8": true, "tcp://8.8.4.4": true, "tls://dns.google": true, "2001:4860:4860::8888": true, "[2001:4860:4860::8844]:53": true,
		"https://dns.google/dns-query": true, "https://DNS.google:443/dns-query": true, "https://8.8.8.8/dns-query": true,
		"[2001:4860:4860:0:0:0:0:8888]:53": true, "https://[2001:4860:4860:0::8888]/dns-query": true, "::ffff:8.8.8.8": true, "dns.google.": true, "https://DNS.google./dns-query": true,
		"https://8888.google/dns-query": true, "tls://dns.google.com": true, "2001:4860:4860:0::64": true,
		"1.1.1.1": false, "8.8.8.80": false, "2001:4860:4860::8889": false, "::ffff:1.1.1.1": false, "https://cloudflare-dns.com/dns-query": false, "https://dns.example/dns.google": false,
	} {
		_, address, err := config.ParseResolver(resolver)
		if err != nil {
			t.Fatal(err)
		}
		if got := isGoogle(address); got != want {
			t.Errorf("%s: %v", resolver, got)
		}
	}
}

// Without a Dial of a test, the rules of the SOCKS proxy apply.
func TestRulesOfTheProxy(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	go (&Outside{MaxConns: 1}).connect(t.Context(), &stream{b, new(traffic)}, askConnect)
	a.Write(requestFor("127.0.0.1")[1:])
	if code := make([]byte, 1); !reads(a, code) || code[0] != 2 {
		t.Errorf("the outside server itself: reply %d, want 2", code[0])
	}
}
