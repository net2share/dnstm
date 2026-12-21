package dnsrouter

import (
	"testing"
)

func TestQuestionKeyName(t *testing.T) {
	tests := []struct {
		name     string
		packet   []byte
		expected string
		wantErr  bool
	}{
		{
			name: "simple domain",
			// DNS query for "example.com"
			// Header: 12 bytes (ID=0x1234, standard query, 1 question)
			// Question: 7example3com0 + QTYPE(1) + QCLASS(1)
			packet: []byte{
				0x12, 0x34, // ID
				0x01, 0x00, // Flags: standard query
				0x00, 0x01, // QDCOUNT: 1
				0x00, 0x00, // ANCOUNT: 0
				0x00, 0x00, // NSCOUNT: 0
				0x00, 0x00, // ARCOUNT: 0
				// Question section
				0x07, 'e', 'x', 'a', 'm', 'p', 'l', 'e', // 7 + "example"
				0x03, 'c', 'o', 'm', // 3 + "com"
				0x00,       // null terminator
				0x00, 0x01, // QTYPE: A
				0x00, 0x01, // QCLASS: IN
			},
			expected: "example.com",
			wantErr:  false,
		},
		{
			name: "subdomain",
			// DNS query for "test.example.com"
			packet: []byte{
				0x12, 0x34, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
				0x04, 't', 'e', 's', 't',
				0x07, 'e', 'x', 'a', 'm', 'p', 'l', 'e',
				0x03, 'c', 'o', 'm',
				0x00,
				0x00, 0x01, 0x00, 0x01,
			},
			expected: "test.example.com",
			wantErr:  false,
		},
		{
			name: "mixed case preserved as lowercase",
			// DNS query for "TeSt.ExAmPlE.CoM"
			packet: []byte{
				0x12, 0x34, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
				0x04, 'T', 'e', 'S', 't',
				0x07, 'E', 'x', 'A', 'm', 'P', 'l', 'E',
				0x03, 'C', 'o', 'M',
				0x00,
				0x00, 0x01, 0x00, 0x01,
			},
			expected: "test.example.com",
			wantErr:  false,
		},
		{
			name:    "packet too short",
			packet:  []byte{0x12, 0x34, 0x01, 0x00},
			wantErr: true,
		},
		{
			name: "no questions",
			packet: []byte{
				0x12, 0x34, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _, err := questionKey(tt.packet)
			if (err != nil) != tt.wantErr {
				t.Errorf("questionKey() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && got != tt.expected {
				t.Errorf("questionKey() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestMatchDomainSuffix(t *testing.T) {
	tests := []struct {
		query  string
		suffix string
		want   bool
	}{
		{"example.com", "example.com", true},
		{"test.example.com", "example.com", true},
		{"foo.bar.example.com", "example.com", true},
		{"Example.Com", "example.com", true},
		{"test.EXAMPLE.COM", "example.com", true},
		{"other.com", "example.com", false},
		{"notexample.com", "example.com", false},
		{"exampleXcom", "example.com", false},
		{"", "example.com", false},
		{"example.com", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.query+"_"+tt.suffix, func(t *testing.T) {
			got := MatchDomainSuffix(tt.query, tt.suffix)
			if got != tt.want {
				t.Errorf("MatchDomainSuffix(%q, %q) = %v, want %v",
					tt.query, tt.suffix, got, tt.want)
			}
		})
	}
}

func BenchmarkQuestionKey(b *testing.B) {
	packet := []byte{
		0x12, 0x34, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x04, 't', 'e', 's', 't',
		0x07, 'e', 'x', 'a', 'm', 'p', 'l', 'e',
		0x03, 'c', 'o', 'm',
		0x00,
		0x00, 0x01, 0x00, 0x01,
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		questionKey(packet)
	}
}

func BenchmarkMatchDomainSuffix(b *testing.B) {
	query := "test.foo.bar.example.com"
	suffix := "example.com"

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		MatchDomainSuffix(query, suffix)
	}
}

func TestParseNameLimits(t *testing.T) {
	header := []byte{0, 1, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0}
	// A pointer to itself, and two pointers to each other.
	self := append(append([]byte{}, header...), 0xC0, 12, 0, 1, 0, 1)
	pair := append(append([]byte{}, header...), 0xC0, 14, 0xC0, 12, 0, 1, 0, 1)
	// 5 labels of 63 bytes: 320 bytes on the wire.
	long := append([]byte{}, header...)
	for i := 0; i < 5; i++ {
		long = append(long, 63)
		long = append(long, make([]byte, 63)...)
	}
	long = append(long, 0, 0, 1, 0, 1)
	// 3 labels of 63 and one of 61: exactly 255 bytes.
	max := append([]byte{}, header...)
	for _, n := range []int{63, 63, 63, 61} {
		max = append(max, byte(n))
		max = append(max, make([]byte, n)...)
	}
	max = append(max, 0, 0, 1, 0, 1)

	for name, c := range map[string]struct {
		packet []byte
		want   error
	}{
		"self pointer":    {self, ErrPointerLoop},
		"pointer cycle":   {pair, ErrPointerLoop},
		"over 255 bytes":  {long, ErrNameTooLong},
		"exactly 255":     {max, nil},
		"label over 63":   {append(append([]byte{}, header...), 64, 'a', 0, 0, 1, 0, 1), ErrLabelTooLong},
		"truncated label": {append(append([]byte{}, header...), 5, 'a'), ErrPacketTooShort},
	} {
		if _, _, err := questionKey(c.packet); err != c.want {
			t.Errorf("%s: err = %v, want %v", name, err, c.want)
		}
	}
}
