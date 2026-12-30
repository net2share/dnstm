package dnsrouter

import (
	"encoding/binary"
	"net"
	"slices"
	"strings"
)

// Queries for a domain without a route are answered with REFUSED, as other DNS
// servers do. Without an answer, some resolvers stop asking for the domain for
// up to 15 minutes, also when its tunnel is there again, and hold it against
// the other tunnels of this server.
const rcodeRefused = 5

// ownAnswer is what the router answers to a query that is for no tunnel.
type ownAnswer int

const (
	drop   ownAnswer = iota // nothing
	refuse                  // REFUSED
	// noData says that the name exists, without a record of the type. A strict
	// resolver first asks for the names above a tunnel's domain, and one refusal
	// there would be the end for all tunnels below.
	noData
)

// ownPerSecond is the most answers of the router itself sent over UDP per
// second. Further queries are dropped, so a flood costs little more than
// reading it, and one of unknown names leaves the answers that a strict
// resolver needs. Over TCP all are answered: Knot Resolver asks again there,
// and gives up on the server, with all its tunnels, if answers are missing.
var ownPerSecond = [...]int64{refuse: 1000, noData: 10000}

// ownQueue is the most answers of the router itself waiting to be sent over
// UDP. More are lost.
const ownQueue = 1024

// allowOwnAnswers starts a new second.
func (r *Router) allowOwnAnswers() {
	for own, n := range ownPerSecond {
		r.mayAnswer[own].Store(n)
	}
}

// isAboveTunnel reports whether a tunnel's domain is below name. The root and
// top-level domains do not count: no resolver is sent here for them.
func (r *Router) isAboveTunnel(name string) bool {
	return strings.Contains(name, ".") && slices.ContainsFunc(r.routes, func(rt Route) bool {
		return MatchDomainSuffix(rt.Domain, name)
	})
}

// ownUDPAnswer is an answer to a client that asked over UDP.
type ownUDPAnswer struct {
	client *net.UDPAddr
	answer []byte
}

// to returns the answer to a standard query, or nil if the query is too odd for
// one. It is never larger than the query, so that a query with a forged source
// gains nothing.
func (own ownAnswer) to(query []byte) []byte {
	if binary.BigEndian.Uint16(query[4:]) != 1 {
		return nil
	}
	_, end, err := parseName(query, dnsHeaderSize)
	if err != nil || end+4 > len(query) {
		return nil
	}
	for i := dnsHeaderSize; query[i] != 0; i += 1 + int(query[i]) {
		if query[i]&0xC0 != 0 { // it points elsewhere, which may not be in the answer
			return nil
		}
	}
	end += 4 // type and class
	answer := make([]byte, end, end+11)
	copy(answer, query)
	answer[2] = 0x80 | query[2]&0x01 // an answer; RD as in the query
	answer[3] = query[3] & 0x10      // CD as in the query
	if own == refuse {
		answer[3] |= rcodeRefused
	} else {
		answer[2] |= 0x04 // authoritative
	}
	copy(answer[6:], []byte{0, 0, 0, 0, 0, 0}) // nothing but the question
	if opt := findOPT(query); opt >= 0 {       // RFC 6891: with EDNS only if the query has it
		answer[11] = 1
		do := query[opt+6] & 0x80 // RFC 3225: as in the query
		answer = append(answer, 0, 0, typeOPT, 1232>>8, 1232&0xff, 0, 0, do, 0, 0, 0)
	}
	return answer
}

// answerUDP answers a query that came over UDP.
func (r *Router) answerUDP(query []byte, own ownAnswer, client *net.UDPAddr) {
	if r.mayAnswer[own].Add(-1) < 0 {
		return
	}
	if answer := own.to(query); answer != nil {
		select {
		case r.ownAnswers <- ownUDPAnswer{client, answer}:
		default:
		}
	}
}

// sendOwnAnswers sends the answers over UDP, so that a full send buffer does
// not keep serve from reading queries.
func (r *Router) sendOwnAnswers() {
	defer r.wg.Done()
	for {
		select {
		case <-r.done:
			return
		case a := <-r.ownAnswers:
			r.conn.WriteToUDP(a.answer, a.client)
		}
	}
}
