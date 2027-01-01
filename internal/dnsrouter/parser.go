package dnsrouter

import (
	"errors"
	"hash/fnv"
	"strings"
)

// DNS header is 12 bytes, followed by the question section
const dnsHeaderSize = 12

// typeOPT is the record type of EDNS.
const typeOPT = 41

var (
	ErrPacketTooShort    = errors.New("packet too short")
	ErrLabelTooLong      = errors.New("DNS label too long")
	ErrNameTooLong       = errors.New("DNS name too long")
	ErrPointerLoop       = errors.New("DNS pointer loop detected")
	ErrNoQuestionSection = errors.New("no question section")
)

const (
	// maxNameLength is the longest name on the wire (RFC 1035 section
	// 2.3.4); resolvers on the way to a tunnel refuse longer ones.
	maxNameLength = 255
	// maxPointers bounds compression pointers followed while reading a name.
	maxPointers = 127
)

// parseName reads the name at offset, following compression pointers. It
// returns the name and the offset just past it in the packet.
func parseName(packet []byte, offset int) (string, int, error) {
	var buf [maxNameLength]byte
	name := buf[:0] // in one piece: every query and answer comes through here
	end := -1       // offset after the name, once a pointer was followed
	length := 1
	for pointers := 0; ; {
		if offset >= len(packet) {
			return "", 0, ErrPacketTooShort
		}
		n := int(packet[offset])
		switch {
		case n == 0:
			if end < 0 {
				end = offset + 1
			}
			return string(name), end, nil
		case n&0xC0 == 0xC0:
			if offset+1 >= len(packet) {
				return "", 0, ErrPacketTooShort
			}
			if pointers++; pointers > maxPointers {
				return "", 0, ErrPointerLoop
			}
			if end < 0 {
				end = offset + 2
			}
			offset = int(packet[offset]&0x3F)<<8 | int(packet[offset+1])
		case n > 63:
			return "", 0, ErrLabelTooLong
		default:
			if length += n + 1; length > maxNameLength {
				return "", 0, ErrNameTooLong
			}
			offset++
			if offset+n > len(packet) {
				return "", 0, ErrPacketTooShort
			}
			if len(name) > 0 {
				name = append(name, '.')
			}
			name = append(name, packet[offset:offset+n]...)
			offset += n
		}
	}
}

// questionKey returns the lowercased name of a packet's first question and
// a key for the whole question (name, type and class). The key ignores case
// and name compression, so a response's question matches its query's even if
// the server re-encoded it. It is never 0.
func questionKey(packet []byte) (string, uint64, error) {
	if len(packet) < dnsHeaderSize+1 {
		return "", 0, ErrPacketTooShort
	}
	if packet[4] == 0 && packet[5] == 0 {
		return "", 0, ErrNoQuestionSection
	}
	name, end, err := parseName(packet, dnsHeaderSize)
	if err != nil {
		return "", 0, err
	}
	if end+4 > len(packet) {
		return "", 0, ErrPacketTooShort
	}
	name = strings.ToLower(name)
	h := fnv.New64a()
	h.Write([]byte(name))
	h.Write([]byte{0})
	h.Write(packet[end : end+4])
	key := h.Sum64()
	if key == 0 {
		key = 1
	}
	return name, key, nil
}

// MatchDomainSuffix checks if the query name matches a domain suffix.
// For example, "test.example.com" matches suffix "example.com".
func MatchDomainSuffix(queryName, suffix string) bool {
	queryName = strings.ToLower(queryName)
	suffix = strings.ToLower(suffix)

	// Exact match
	if queryName == suffix {
		return true
	}

	// Check if queryName ends with ".suffix"
	if strings.HasSuffix(queryName, "."+suffix) {
		return true
	}

	return false
}
