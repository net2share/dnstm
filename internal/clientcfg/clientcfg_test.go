package clientcfg

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/net2share/dnstm/internal/config"
	"github.com/net2share/dnstm/internal/keys"
	"golang.org/x/crypto/ssh"
)

const pubkey = "ab3f00112233445566778899aabbccddeeff00112233445566778899aabbccc8"

// testCertPEM returns a real self-signed certificate and its key, as PEM.
func testCertPEM(t *testing.T) (certPEM, keyPEM string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "a.example.com"}, NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
}

// decodeJSONForm parses the base64-JSON form as a spec client would.
func decodeJSONForm(t *testing.T, u string) map[string]any {
	t.Helper()
	payload, ok := strings.CutPrefix(u, "dnst://")
	if !ok || strings.Contains(payload, "/") {
		t.Fatalf("not the base64-JSON form: %s", u)
	}
	data, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestEncodeJSONForm(t *testing.T) {
	_, keyPEM := testCertPEM(t)
	u, err := Encode(&ClientConfig{
		Tag:       "my-tunnel",
		Transport: TransportConfig{Type: "vaydns", Domain: "t.example.com", PubKey: pubkey, RecordType: "txt", ClientIDSize: 2},
		Backend:   BackendConfig{Type: "ssh", User: "tunnel", PK: keyPEM},
	})
	if err != nil {
		t.Fatal(err)
	}
	m := decodeJSONForm(t, u)
	if _, ok := m["v"]; ok {
		t.Error(`the spec has no "v" field`)
	}
	tr, be := m["transport"].(map[string]any), m["backend"].(map[string]any)
	if be["pk"] != keyPEM || be["key"] != nil {
		t.Errorf(`backend = %v, want the PEM key as "pk"`, be)
	}
	if tr["record_type"] != "txt" || tr["clientid_size"] != 2.0 || tr["dnstt_compat"] != nil || tr["cert"] != nil {
		t.Errorf("transport = %v: wrong or inapplicable fields", tr)
	}

	u, _ = Encode(&ClientConfig{Transport: TransportConfig{Type: "slipstream", Domain: "a.example.com"}, Backend: BackendConfig{Type: "socks"}})
	if _, ok := decodeJSONForm(t, u)["tag"]; ok {
		t.Error("an empty tag must be omitted")
	}
	if _, err := Encode(nil); err == nil {
		t.Error("Encode(nil) succeeded")
	}
}

func TestEncodeReadable(t *testing.T) {
	certPEM, keyPEM := testCertPEM(t)
	certBlock, _ := pem.Decode([]byte(certPEM))
	keyBlock, _ := pem.Decode([]byte(keyPEM))
	b64 := base64.RawURLEncoding.EncodeToString

	tests := []struct {
		name string
		cfg  ClientConfig
		want string
	}{
		{"dnstt socks", ClientConfig{Tag: "my-tunnel",
			Transport: TransportConfig{Type: "dnstt", Domain: "t.example.com", PubKey: pubkey},
			Backend:   BackendConfig{Type: "socks"}},
			"dnst://t.example.com/dnstt/socks?pubkey=" + pubkey + "#my-tunnel"},
		{"vaydns tuned, socks auth", ClientConfig{Tag: "my-tunnel",
			Transport: TransportConfig{Type: "vaydns", Domain: "t.example.com", PubKey: pubkey, RecordType: "txt", ClientIDSize: 2, IdleTimeout: "60s", KeepAlive: "10s"},
			Backend:   BackendConfig{Type: "socks", User: "foo", Password: "bar"}},
			"dnst://t.example.com/vaydns/socks?pubkey=" + pubkey + "&record-type=txt&clientid-size=2&idle-timeout=60s&keepalive=10s&user=foo&password=bar#my-tunnel"},
		{"vaydns dnstt-compat", ClientConfig{
			Transport: TransportConfig{Type: "vaydns", Domain: "t.example.com", PubKey: pubkey, DnsttCompat: true, IdleTimeout: "2m", KeepAlive: "10s"},
			Backend:   BackendConfig{Type: "socks"}},
			"dnst://t.example.com/vaydns/socks?pubkey=" + pubkey + "&dnstt-compat=true&idle-timeout=2m&keepalive=10s"},
		{"slipstream without cert", ClientConfig{Tag: "my-tunnel",
			Transport: TransportConfig{Type: "slipstream", Domain: "a.example.com"},
			Backend:   BackendConfig{Type: "socks"}},
			"dnst://a.example.com/slipstream/socks#my-tunnel"},
		{"slipstream shadowsocks with cert", ClientConfig{Tag: "my-tunnel",
			Transport: TransportConfig{Type: "slipstream", Domain: "a.example.com", Cert: certPEM},
			Backend:   BackendConfig{Type: "shadowsocks", Password: "secret", Method: "aes-256-gcm"}},
			"dnst://a.example.com/slipstream/shadowsocks?cert=" + b64(certBlock.Bytes) + "&password=secret&method=aes-256-gcm#my-tunnel"},
		{"ssh with key", ClientConfig{Tag: "my-tunnel",
			Transport: TransportConfig{Type: "dnstt", Domain: "t.example.com", PubKey: pubkey},
			Backend:   BackendConfig{Type: "ssh", User: "tunnel", PK: keyPEM}},
			"dnst://t.example.com/dnstt/ssh?pubkey=" + pubkey + "&user=tunnel&pk=" + b64(keyBlock.Bytes) + "#my-tunnel"},
		{"custom", ClientConfig{Transport: TransportConfig{Type: "slipstream", Domain: "a.example.com"}, Backend: BackendConfig{Type: "custom"}},
			"dnst://a.example.com/slipstream/custom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := EncodeReadable(&tt.cfg)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

// A spec client splits the URL with a standard parser and gets every value
// back, whatever characters it has.
func TestEncodeReadableParsesBack(t *testing.T) {
	password := "p@ss w&rd+=#?/%é"
	u, err := EncodeReadable(&ClientConfig{Tag: "my-tunnel",
		Transport: TransportConfig{Type: "dnstt", Domain: "t.example.com", PubKey: pubkey},
		Backend:   BackendConfig{Type: "ssh", User: "tunnel", Password: password}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(u, "+") {
		t.Errorf("%s: a space must be %%20, and a plus %%2B", u)
	}
	p, err := url.Parse(u)
	if err != nil {
		t.Fatal(err)
	}
	q := p.Query()
	if p.Scheme != "dnst" || p.Host != "t.example.com" || p.Path != "/dnstt/ssh" || p.Fragment != "my-tunnel" ||
		q.Get("password") != password || q.Get("user") != "tunnel" || q.Get("pubkey") != pubkey {
		t.Errorf("parsed back as %s %s %s %s %v", p.Scheme, p.Host, p.Path, p.Fragment, q)
	}
	if _, err := EncodeReadable(&ClientConfig{Transport: TransportConfig{Type: "slipstream", Domain: "a.example.com", Cert: "not pem"}}); err == nil {
		t.Error("a certificate that is not PEM was accepted")
	}
}

// Generate embeds only the certificate from a file that also holds its key,
// and only the private key from a key file.
func TestGenerateEmbedsOnlyTheWantedBlock(t *testing.T) {
	dir := t.TempDir()
	certPEM, keyPEM := testCertPEM(t)
	combined := filepath.Join(dir, "combined.pem")
	if err := os.WriteFile(combined, []byte(keyPEM+certPEM), 0600); err != nil {
		t.Fatal(err)
	}
	tunnel := &config.TunnelConfig{Tag: "slip", Transport: config.TransportSlipstream, Domain: "a.example.com",
		Slipstream: &config.SlipstreamConfig{Cert: combined}}
	cfg, err := Generate(tunnel, &config.BackendConfig{Tag: "socks", Type: config.BackendSOCKS}, GenerateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Transport.Cert != certPEM {
		t.Errorf("cert = %q, want only the certificate", cfg.Transport.Cert)
	}

	// An OpenSSH key, the usual kind, with text around it.
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	opensshPEM := string(pem.EncodeToMemory(block))
	sshKey := filepath.Join(dir, "id_ed25519")
	if err := os.WriteFile(sshKey, []byte("comment line\n"+opensshPEM+"trailing\n"), 0600); err != nil {
		t.Fatal(err)
	}
	backend := &config.BackendConfig{Tag: "ssh", Type: config.BackendSSH}
	cfg, err = Generate(tunnel, backend, GenerateOptions{NoCert: true, User: "tunnel", PrivateKey: sshKey})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Backend.PK != opensshPEM || cfg.Transport.Cert != "" {
		t.Errorf("pk = %q, cert = %q; want only the key, and no cert", cfg.Backend.PK, cfg.Transport.Cert)
	}
	u, err := EncodeReadable(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(u, "&pk="+base64.RawURLEncoding.EncodeToString(block.Bytes)+"#") {
		t.Errorf("%s: pk is not base64url of the key body", u)
	}
	if _, err := ssh.ParseRawPrivateKey([]byte(cfg.Backend.PK)); err != nil {
		t.Errorf("the shared key does not parse: %v", err)
	}

	if err := os.WriteFile(sshKey, []byte(certPEM), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Generate(tunnel, backend, GenerateOptions{NoCert: true, User: "tunnel", PrivateKey: sshKey}); err == nil {
		t.Error("a key file without a private key was accepted")
	}
}

// Generate leaves out what does not apply to the transport and backend
// (spec §5), as each form shows it.
func TestGenerateFields(t *testing.T) {
	old := config.TunnelsDir
	config.TunnelsDir = t.TempDir()
	t.Cleanup(func() { config.TunnelsDir = old })
	tunnel := func(tag string, tr config.TransportType, vay *config.VayDNSConfig) *config.TunnelConfig {
		tc := &config.TunnelConfig{Tag: tag, Transport: tr, Domain: tag + ".example.com", VayDNS: vay}
		if err := os.MkdirAll(tc.Dir(), 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := keys.GenerateInDir(tc.Dir()); err != nil {
			t.Fatal(err)
		}
		return tc
	}
	socks := &config.BackendConfig{Tag: "socks", Type: config.BackendSOCKS}
	tests := []struct {
		name    string
		tunnel  *config.TunnelConfig
		backend *config.BackendConfig
		want    string // the readable form, with the public key as PK
	}{
		{"dnstt ignores a stray vaydns block", tunnel("d", config.TransportDNSTT, &config.VayDNSConfig{RecordType: "cname"}), socks,
			"dnst://d.example.com/dnstt/socks?pubkey=PK#d"},
		{"vaydns defaults, no record type", tunnel("v", config.TransportVayDNS, &config.VayDNSConfig{}), socks,
			"dnst://v.example.com/vaydns/socks?pubkey=PK&idle-timeout=10s&keepalive=2s#v"},
		{"vaydns with txt, which the menu stores as the default", tunnel("t", config.TransportVayDNS, &config.VayDNSConfig{RecordType: "txt"}), socks,
			"dnst://t.example.com/vaydns/socks?pubkey=PK&idle-timeout=10s&keepalive=2s#t"},
		{"vaydns with another record type", tunnel("r", config.TransportVayDNS, &config.VayDNSConfig{RecordType: "a"}), socks,
			"dnst://r.example.com/vaydns/socks?pubkey=PK&record-type=a&idle-timeout=10s&keepalive=2s#r"},
		{"vaydns with a size of 2, which clients need not set", tunnel("two", config.TransportVayDNS, &config.VayDNSConfig{ClientIDSize: 2}), socks,
			"dnst://two.example.com/vaydns/socks?pubkey=PK&idle-timeout=10s&keepalive=2s#two"},
		{"vaydns with another size", tunnel("four", config.TransportVayDNS, &config.VayDNSConfig{ClientIDSize: 4}), socks,
			"dnst://four.example.com/vaydns/socks?pubkey=PK&clientid-size=4&idle-timeout=10s&keepalive=2s#four"},
		{"vaydns dnstt-compat answers only txt, and has no clientid-size", tunnel("c", config.TransportVayDNS, &config.VayDNSConfig{DnsttCompat: true}), socks,
			"dnst://c.example.com/vaydns/socks?pubkey=PK&record-type=txt&dnstt-compat=true&idle-timeout=2m&keepalive=10s#c"},
		{"socks without auth has no user", tunnel("s", config.TransportDNSTT, nil),
			&config.BackendConfig{Tag: "socks", Type: config.BackendSOCKS, Socks: &config.SocksConfig{User: "u"}},
			"dnst://s.example.com/dnstt/socks?pubkey=PK#s"},
		{"socks with auth", tunnel("a", config.TransportDNSTT, nil),
			&config.BackendConfig{Tag: "socks", Type: config.BackendSOCKS, Socks: &config.SocksConfig{User: "u", Password: "p"}},
			"dnst://a.example.com/dnstt/socks?pubkey=PK&user=u&password=p#a"},
		{"shadowsocks", tunnel("ss", config.TransportDNSTT, nil),
			&config.BackendConfig{Tag: "ss", Type: config.BackendShadowsocks, Shadowsocks: &config.ShadowsocksConfig{Method: "aes-256-gcm", Password: "p"}},
			"dnst://ss.example.com/dnstt/shadowsocks?pubkey=PK&password=p&method=aes-256-gcm#ss"},
		{"custom", tunnel("cu", config.TransportDNSTT, nil),
			&config.BackendConfig{Tag: "fwd", Type: config.BackendCustom, Address: "127.0.0.1:9000"},
			"dnst://cu.example.com/dnstt/custom?pubkey=PK#cu"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Generate(tt.tunnel, tt.backend, GenerateOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if len(cfg.Transport.PubKey) != 64 {
				t.Fatalf("pubkey = %q", cfg.Transport.PubKey)
			}
			u, err := EncodeReadable(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if want := strings.Replace(tt.want, "PK", cfg.Transport.PubKey, 1); u != want {
				t.Errorf("got  %s\nwant %s", u, want)
			}
			encoded, err := Encode(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if _, named := decodeJSONForm(t, encoded)["transport"].(map[string]any)["record_type"]; named != strings.Contains(tt.want, "record-type") {
				t.Errorf("the JSON form names a record type: %v", named)
			}
		})
	}
}
