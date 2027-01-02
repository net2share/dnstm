package clientcfg

import (
	"encoding/base64"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/keys"
)

var secret = strings.Repeat("7c", 32)

func reverseLink() *ClientConfig {
	return &ClientConfig{Tag: "way out", // a tag that the URL must escape
		Transport: TransportConfig{Type: "vaydns", Domain: "r.example.com", PubKey: pubkey, RecordType: "cname", IdleTimeout: "20s", KeepAlive: "3s"},
		Backend:   BackendConfig{Type: "reverse", Secret: secret}}
}

func TestReverseLink(t *testing.T) {
	want := reverseLink()
	encoded, err := Encode(want)
	if err != nil {
		t.Fatal(err)
	}
	readable, err := EncodeReadable(want)
	if err != nil {
		t.Fatal(err)
	}
	if text := "dnst://r.example.com/vaydns/reverse?pubkey=" + pubkey + "&record-type=cname&idle-timeout=20s&keepalive=3s&secret=" + secret + "#way%20out"; readable != text {
		t.Errorf("readable form\n%s\nwant\n%s", readable, text)
	}
	for _, link := range []string{encoded, readable, " " + encoded + "\n", encoded + "==",
		// Unknown parameters and fields are for newer versions.
		strings.Replace(readable, "?", "?new=1&", 1),
		urlPrefix + base64.RawURLEncoding.EncodeToString([]byte(`{"tag":"way out","new":[1],"transport":{"type":"vaydns","domain":"r.example.com","pubkey":"`+pubkey+
			`","record_type":"cname","idle_timeout":"20s","keepalive":"3s","new":{}},"backend":{"type":"reverse","secret":"`+secret+`"}}`)),
	} {
		if got, err := DecodeReverse(link); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, %v", link, got, err)
		}
	}
}

// Further domains are in a field of their own, so that older clients use the
// first one.
func TestLinkWithDomains(t *testing.T) {
	want := reverseLink()
	want.Transport.Domains = []string{"r.example.net", "r.example.org"}
	encoded, err := Encode(want)
	if err != nil {
		t.Fatal(err)
	}
	readable, err := EncodeReadable(want)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(readable, "dnst://r.example.com/vaydns/reverse?domains=r.example.net,r.example.org&pubkey=") {
		t.Errorf("readable form: %s", readable)
	}
	if tr := decodeJSONForm(t, encoded)["transport"].(map[string]any); tr["domain"] != "r.example.com" || !reflect.DeepEqual(tr["domains"], []any{"r.example.net", "r.example.org"}) {
		t.Errorf("JSON form: %v", tr)
	}
	for _, link := range []string{encoded, readable, strings.Replace(readable, ",", "%2C", 1)} {
		if got, err := DecodeReverse(link); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, %v", link, got, err)
		}
	}
}

func TestDecodeReverseRefuses(t *testing.T) {
	encoded, _ := Encode(reverseLink())
	for _, link := range []string{encoded[:len(encoded)-9], "dnst://", "dnst://x", "dnst://r.example.com/vaydns", "dnst://r.example.com/vaydns/reverse/x", "dnst://r.example.com/vaydns/reverse?a=%zz"} {
		if c, err := DecodeReverse(link); !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: %+v, %v", link, c, err)
		}
	}
	for _, link := range []string{"", "https://r.example.com/vaydns/reverse", encoded[7:]} {
		if c, err := DecodeReverse(link); err == nil || errors.Is(err, ErrDamaged) {
			t.Errorf("%s: %+v, %v", link, c, err)
		}
	}
	// The caller refuses other kinds, and names them.
	if c, err := DecodeReverse("dnst://t.example.com/dnstt/ssh?pubkey=" + pubkey); err != nil || c.Transport.Type != "dnstt" || c.Backend.Type != "ssh" {
		t.Errorf("another kind: %+v, %v", c, err)
	}
}

func TestGenerateReverse(t *testing.T) {
	key, err := keys.GetOrCreateInDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tunnel := &config.TunnelConfig{Tag: "way-out", Transport: config.TransportVayDNS, Domain: "r.example.com", VayDNS: &config.VayDNSConfig{PrivateKey: key.PrivateKeyPath}}
	c, err := Generate(tunnel, &config.BackendConfig{Type: config.BackendReverse, Reverse: &config.ReverseConfig{Secret: secret, Proxy: "127.0.0.1:1080"}}, GenerateOptions{})
	if err != nil || c.Backend != (BackendConfig{Type: "reverse", Secret: secret}) || c.Transport.ClientIDSize != 0 || c.Transport.DnsttCompat {
		t.Errorf("%+v, %v", c, err)
	}
	if _, err := Generate(tunnel, &config.BackendConfig{Type: config.BackendReverse}, GenerateOptions{}); err == nil {
		t.Error("a backend without a secret")
	}
}
