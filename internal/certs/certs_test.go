package certs

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestGenerateCertificate(t *testing.T) {
	tmpDir := t.TempDir()
	certPath := filepath.Join(tmpDir, "test_cert.pem")
	keyPath := filepath.Join(tmpDir, "test_key.pem")
	domain := "test.example.com"

	fingerprint, err := GenerateCertificate(certPath, keyPath, domain)
	if err != nil {
		t.Fatalf("GenerateCertificate failed: %v", err)
	}

	// Fingerprint should be 64 hex characters (SHA256)
	if len(fingerprint) != 64 {
		t.Errorf("fingerprint length = %d, want 64", len(fingerprint))
	}

	// Should be valid hex
	_, err = hex.DecodeString(fingerprint)
	if err != nil {
		t.Errorf("fingerprint is not valid hex: %v", err)
	}

	// Files should exist
	if _, err := os.Stat(certPath); err != nil {
		t.Errorf("certificate file not found: %v", err)
	}
	if _, err := os.Stat(keyPath); err != nil {
		t.Errorf("key file not found: %v", err)
	}

	// Key file should have restricted permissions
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("failed to stat key file: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Errorf("key file permissions = %o, want 0600", info.Mode().Perm())
	}
}

func TestGenerateCertificate_CertContent(t *testing.T) {
	tmpDir := t.TempDir()
	certPath := filepath.Join(tmpDir, "test_cert.pem")
	keyPath := filepath.Join(tmpDir, "test_key.pem")
	domain := "test.example.com"

	_, err := GenerateCertificate(certPath, keyPath, domain)
	if err != nil {
		t.Fatalf("GenerateCertificate failed: %v", err)
	}

	// Read and parse certificate
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatalf("failed to read cert: %v", err)
	}

	block, _ := pem.Decode(certPEM)
	if block == nil {
		t.Fatal("failed to decode PEM block")
	}
	if block.Type != "CERTIFICATE" {
		t.Errorf("PEM type = %q, want 'CERTIFICATE'", block.Type)
	}

	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatalf("failed to parse certificate: %v", err)
	}

	// Verify certificate properties
	if cert.Subject.CommonName != domain {
		t.Errorf("CommonName = %q, want %q", cert.Subject.CommonName, domain)
	}

	// Check SAN
	if len(cert.DNSNames) != 1 || cert.DNSNames[0] != domain {
		t.Errorf("DNSNames = %v, want [%q]", cert.DNSNames, domain)
	}

	// Check validity period (10 years)
	expectedExpiry := time.Now().AddDate(10, 0, 0)
	daysDiff := int(cert.NotAfter.Sub(expectedExpiry).Hours() / 24)
	if daysDiff < -1 || daysDiff > 1 {
		t.Errorf("NotAfter = %v, expected ~%v", cert.NotAfter, expectedExpiry)
	}

	// Check key usage
	if cert.KeyUsage&x509.KeyUsageDigitalSignature == 0 {
		t.Error("expected KeyUsageDigitalSignature")
	}

	// Check extended key usage
	hasServerAuth := false
	for _, usage := range cert.ExtKeyUsage {
		if usage == x509.ExtKeyUsageServerAuth {
			hasServerAuth = true
			break
		}
	}
	if !hasServerAuth {
		t.Error("expected ExtKeyUsageServerAuth")
	}

	// Verify it's ECDSA P-256
	if cert.PublicKeyAlgorithm != x509.ECDSA {
		t.Errorf("PublicKeyAlgorithm = %v, want ECDSA", cert.PublicKeyAlgorithm)
	}
}

func TestGenerateCertificate_KeyContent(t *testing.T) {
	tmpDir := t.TempDir()
	certPath := filepath.Join(tmpDir, "test_cert.pem")
	keyPath := filepath.Join(tmpDir, "test_key.pem")
	domain := "test.example.com"

	_, err := GenerateCertificate(certPath, keyPath, domain)
	if err != nil {
		t.Fatalf("GenerateCertificate failed: %v", err)
	}

	// Read and parse key
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("failed to read key: %v", err)
	}

	block, _ := pem.Decode(keyPEM)
	if block == nil {
		t.Fatal("failed to decode PEM block")
	}
	if block.Type != "EC PRIVATE KEY" {
		t.Errorf("PEM type = %q, want 'EC PRIVATE KEY'", block.Type)
	}

	key, err := x509.ParseECPrivateKey(block.Bytes)
	if err != nil {
		t.Fatalf("failed to parse EC private key: %v", err)
	}

	// Verify it's P-256
	if key.Curve.Params().Name != "P-256" {
		t.Errorf("curve = %q, want 'P-256'", key.Curve.Params().Name)
	}
}

func TestGenerateCertificate_Uniqueness(t *testing.T) {
	tmpDir := t.TempDir()

	fingerprints := make(map[string]bool)
	for i := 0; i < 5; i++ {
		certPath := filepath.Join(tmpDir, "cert"+string(rune('0'+i))+".pem")
		keyPath := filepath.Join(tmpDir, "key"+string(rune('0'+i))+".pem")

		fingerprint, err := GenerateCertificate(certPath, keyPath, "test.example.com")
		if err != nil {
			t.Fatalf("GenerateCertificate failed: %v", err)
		}

		if fingerprints[fingerprint] {
			t.Errorf("duplicate fingerprint generated: %s", fingerprint)
		}
		fingerprints[fingerprint] = true
	}
}

func TestReadCertificateFingerprint(t *testing.T) {
	tmpDir := t.TempDir()
	certPath := filepath.Join(tmpDir, "test_cert.pem")
	keyPath := filepath.Join(tmpDir, "test_key.pem")
	domain := "test.example.com"

	expectedFingerprint, err := GenerateCertificate(certPath, keyPath, domain)
	if err != nil {
		t.Fatalf("GenerateCertificate failed: %v", err)
	}

	fingerprint, err := ReadCertificateFingerprint(certPath)
	if err != nil {
		t.Fatalf("ReadCertificateFingerprint failed: %v", err)
	}

	if fingerprint != expectedFingerprint {
		t.Errorf("fingerprint = %q, want %q", fingerprint, expectedFingerprint)
	}
}

func TestReadCertificateFingerprint_NotFound(t *testing.T) {
	_, err := ReadCertificateFingerprint("/nonexistent/path")
	if err == nil {
		t.Error("expected error for nonexistent file")
	}
}

func TestReadCertificateFingerprint_InvalidPEM(t *testing.T) {
	tmpDir := t.TempDir()
	certPath := filepath.Join(tmpDir, "invalid.pem")

	if err := os.WriteFile(certPath, []byte("not valid pem"), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	_, err := ReadCertificateFingerprint(certPath)
	if err == nil {
		t.Error("expected error for invalid PEM")
	}
}

func TestGetOrCreateInDir(t *testing.T) {
	tmpDir := t.TempDir()
	domain := "test.example.com"

	// First call should create
	info1, err := GetOrCreateInDir(tmpDir, domain)
	if err != nil {
		t.Fatalf("GetOrCreateInDir failed: %v", err)
	}
	if info1 == nil {
		t.Fatal("expected non-nil CertInfo")
	}
	if info1.Fingerprint == "" {
		t.Error("expected non-empty fingerprint")
	}
	if info1.CertPath != filepath.Join(tmpDir, "cert.pem") {
		t.Errorf("cert path = %q, want %q", info1.CertPath, filepath.Join(tmpDir, "cert.pem"))
	}

	// Second call should return same cert
	info2, err := GetOrCreateInDir(tmpDir, domain)
	if err != nil {
		t.Fatalf("GetOrCreateInDir (second call) failed: %v", err)
	}
	if info2.Fingerprint != info1.Fingerprint {
		t.Errorf("fingerprint changed: %q -> %q", info1.Fingerprint, info2.Fingerprint)
	}
}

func TestGetFromDir(t *testing.T) {
	tmpDir := t.TempDir()
	domain := "test.example.com"

	// Before generation
	info := GetFromDir(tmpDir)
	if info != nil {
		t.Error("expected nil before cert generation")
	}

	// After generation
	_, err := GenerateInDir(tmpDir, domain)
	if err != nil {
		t.Fatalf("GenerateInDir failed: %v", err)
	}

	info = GetFromDir(tmpDir)
	if info == nil {
		t.Fatal("expected non-nil after generation")
	}
	if info.CertPath != filepath.Join(tmpDir, "cert.pem") {
		t.Errorf("cert path = %q, want %q", info.CertPath, filepath.Join(tmpDir, "cert.pem"))
	}
}

func TestGenerateInDir(t *testing.T) {
	tmpDir := t.TempDir()
	domain := "test.example.com"

	info, err := GenerateInDir(tmpDir, domain)
	if err != nil {
		t.Fatalf("GenerateInDir failed: %v", err)
	}

	if info == nil {
		t.Fatal("expected non-nil CertInfo")
	}
	if len(info.Fingerprint) != 64 {
		t.Errorf("fingerprint length = %d, want 64", len(info.Fingerprint))
	}

	// Verify file paths
	if info.CertPath != filepath.Join(tmpDir, "cert.pem") {
		t.Errorf("cert path = %q, want %q", info.CertPath, filepath.Join(tmpDir, "cert.pem"))
	}
	if info.KeyPath != filepath.Join(tmpDir, "key.pem") {
		t.Errorf("key path = %q, want %q", info.KeyPath, filepath.Join(tmpDir, "key.pem"))
	}
}

func TestFormatFingerprint(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{
			input:    "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			expected: "01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF",
		},
		{
			input:    "invalid",
			expected: "invalid",
		},
		{
			input:    "",
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			result := FormatFingerprint(tt.input)
			if result != tt.expected {
				t.Errorf("FormatFingerprint(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestFormatFingerprint_UpperCase(t *testing.T) {
	input := "aabbccdd" + strings.Repeat("00", 28)
	result := FormatFingerprint(input)

	// Should be uppercase
	if strings.ContainsAny(result, "abcdef") {
		t.Errorf("FormatFingerprint should return uppercase, got %q", result)
	}
}

func TestGetOrCreateInDir_MissingCertKeepsKey(t *testing.T) {
	dir := t.TempDir()
	orig, err := GenerateInDir(dir, "t.example.com")
	if err != nil {
		t.Fatalf("GenerateInDir: %v", err)
	}
	keyBefore, _ := os.ReadFile(orig.KeyPath)
	if err := os.Remove(orig.CertPath); err != nil {
		t.Fatal(err)
	}

	info, err := GetOrCreateInDir(dir, "t.example.com")
	if err != nil {
		t.Fatalf("GetOrCreateInDir: %v", err)
	}
	keyAfter, _ := os.ReadFile(orig.KeyPath)
	if string(keyAfter) != string(keyBefore) {
		t.Error("existing key.pem was overwritten")
	}
	if info.Fingerprint == "" {
		t.Error("no certificate issued")
	}
	// The new certificate must be for the existing key.
	if _, err := tls.LoadX509KeyPair(info.CertPath, info.KeyPath); err != nil {
		t.Errorf("certificate does not match key: %v", err)
	}
}

func TestGetOrCreateInDir_InvalidKeyIsNotOverwritten(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, KeyFile)
	if err := os.WriteFile(keyPath, []byte("garbage"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := GetOrCreateInDir(dir, "t.example.com"); err == nil {
		t.Fatal("expected an error for a malformed existing key")
	}
	if data, _ := os.ReadFile(keyPath); string(data) != "garbage" {
		t.Error("malformed key.pem was replaced")
	}
}

// A pair that does not belong together, or an empty key next to a valid
// certificate, is an error; nothing is replaced.
func TestGetOrCreateInDir_BrokenPairIsRefused(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	if _, err := GenerateInDir(a, "a.example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := GenerateInDir(b, "b.example.com"); err != nil {
		t.Fatal(err)
	}
	keyB, _ := os.ReadFile(filepath.Join(b, KeyFile))
	certA, _ := os.ReadFile(filepath.Join(a, CertFile))

	for name, key := range map[string][]byte{"another key": keyB, "empty key": nil} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, CertFile), certA, 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, KeyFile), key, 0600); err != nil {
			t.Fatal(err)
		}
		if GetFromDir(dir) != nil {
			t.Errorf("%s: GetFromDir reused the pair", name)
		}
		if _, err := GetOrCreateInDir(dir, "a.example.com"); err == nil {
			t.Errorf("%s: GetOrCreateInDir accepted the pair", name)
		}
		gotCert, _ := os.ReadFile(filepath.Join(dir, CertFile))
		gotKey, _ := os.ReadFile(filepath.Join(dir, KeyFile))
		if string(gotCert) != string(certA) || string(gotKey) != string(key) {
			t.Errorf("%s: a file was replaced", name)
		}
	}
}

// The fingerprint is the certificate's, even when its key comes first in
// the file.
func TestReadCertificateFingerprint_KeyFirst(t *testing.T) {
	dir := t.TempDir()
	info, err := GenerateInDir(dir, "a.example.com")
	if err != nil {
		t.Fatal(err)
	}
	key, _ := os.ReadFile(info.KeyPath)
	cert, _ := os.ReadFile(info.CertPath)
	combined := filepath.Join(dir, "combined.pem")
	if err := os.WriteFile(combined, append(key, cert...), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadCertificateFingerprint(combined)
	if err != nil || got != info.Fingerprint {
		t.Errorf("fingerprint = %q, %v; want %q", got, err, info.Fingerprint)
	}
	if _, err := ReadCertificateFingerprint(info.KeyPath); err == nil {
		t.Error("a key file gave a certificate fingerprint")
	}
}

// Pairs made outside dnstm are reused as they are, whatever the key type or
// form, as slipstream accepts them: RSA (slipstream's own docs use openssl
// req -newkey rsa), Ed25519, PKCS #8 EC, a key after an EC PARAMETERS
// block, and a certificate followed by its chain.
func TestGetOrCreateInDir_ReusesOtherPairs(t *testing.T) {
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	_, edKey, _ := ed25519.GenerateKey(rand.Reader)
	ecKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	pkcs8 := func(k any) *pem.Block {
		der, err := x509.MarshalPKCS8PrivateKey(k)
		if err != nil {
			t.Fatal(err)
		}
		return &pem.Block{Type: "PRIVATE KEY", Bytes: der}
	}
	ecDER, _ := x509.MarshalECPrivateKey(ecKey)
	cases := map[string]struct {
		signer crypto.Signer
		key    []*pem.Block
		chain  bool
	}{
		"rsa pkcs1":        {rsaKey, []*pem.Block{{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsaKey)}}, false},
		"ed25519":          {edKey, []*pem.Block{pkcs8(edKey)}, false},
		"ec pkcs8 + chain": {ecKey, []*pem.Block{pkcs8(ecKey)}, true},
		"ec parameters":    {ecKey, []*pem.Block{{Type: "EC PARAMETERS", Bytes: []byte{0x06, 0x08, 0x2a, 0x86, 0x48, 0xce, 0x3d, 0x03, 0x01, 0x07}}, {Type: "EC PRIVATE KEY", Bytes: ecDER}}, false},
	}
	for name, c := range cases {
		dir := t.TempDir()
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, c.signer.Public(), c.signer)
		if err != nil {
			t.Fatal(err)
		}
		certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
		if c.chain {
			certPEM = append(certPEM, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("issuer")})...)
		}
		var keyPEM []byte
		for _, b := range c.key {
			keyPEM = append(keyPEM, pem.EncodeToMemory(b)...)
		}
		os.WriteFile(filepath.Join(dir, CertFile), certPEM, 0644)
		os.WriteFile(filepath.Join(dir, KeyFile), keyPEM, 0600)
		info, err := GetOrCreateInDir(dir, "a.example.com")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if want := fingerprintOf(der); info.Fingerprint != want {
			t.Errorf("%s: fingerprint %s, want %s", name, info.Fingerprint, want)
		}
		if got, _ := os.ReadFile(filepath.Join(dir, CertFile)); string(got) != string(certPEM) {
			t.Errorf("%s: cert.pem was replaced", name)
		}
	}
}

// A FIFO in place of cert.pem is an error, not a hang.
func TestGetOrCreateInDir_FIFO(t *testing.T) {
	dir := t.TempDir()
	if _, err := GenerateInDir(dir, "a.example.com"); err != nil {
		t.Fatal(err)
	}
	certPath := filepath.Join(dir, CertFile)
	os.Remove(certPath)
	if err := syscall.Mkfifo(certPath, 0644); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := GetOrCreateInDir(dir, "a.example.com"); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a FIFO cert.pem was accepted")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("GetOrCreateInDir blocked on a FIFO")
	}
}

// A certificate block Go cannot parse is kept, with its key; a key that is
// encrypted, or an RSA or Ed25519 key without a certificate, gets a clear
// error or a new certificate.
func TestGetOrCreateInDir_KeyForms(t *testing.T) {
	ecKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ecDER, _ := x509.MarshalECPrivateKey(ecKey)
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: ecDER})

	dir := t.TempDir()
	garbage := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("not DER")})
	os.WriteFile(filepath.Join(dir, CertFile), garbage, 0644)
	os.WriteFile(filepath.Join(dir, KeyFile), keyPEM, 0600)
	if info, err := GetOrCreateInDir(dir, "a.example.com"); err != nil || info.Fingerprint != fingerprintOf([]byte("not DER")) {
		t.Errorf("unparseable cert: %v, %v", info, err)
	}

	dir = t.TempDir()
	os.WriteFile(filepath.Join(dir, KeyFile), pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: []byte{1}}), 0600)
	if _, err := GetOrCreateInDir(dir, "a.example.com"); err == nil || !strings.Contains(err.Error(), "encrypted") {
		t.Errorf("encrypted key: %v", err)
	}

	for name, signer := range map[string]crypto.Signer{"rsa": mustRSA(t), "ed25519": mustEd25519(t)} {
		dir := t.TempDir()
		der, _ := x509.MarshalPKCS8PrivateKey(signer)
		os.WriteFile(filepath.Join(dir, KeyFile), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0600)
		info, err := GetOrCreateInDir(dir, "a.example.com")
		if err != nil {
			t.Errorf("%s key without a cert: %v", name, err)
			continue
		}
		if again := GetFromDir(dir); again == nil || again.Fingerprint != info.Fingerprint {
			t.Errorf("%s: the new certificate does not match its key", name)
		}
	}

	// A symlinked key.pem is followed.
	dir = t.TempDir()
	target := filepath.Join(t.TempDir(), "key.pem")
	os.WriteFile(target, keyPEM, 0600)
	os.Symlink(target, filepath.Join(dir, KeyFile))
	if _, err := GetOrCreateInDir(dir, "a.example.com"); err != nil {
		t.Errorf("symlinked key: %v", err)
	}
}

func mustRSA(t *testing.T) crypto.Signer {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func mustEd25519(t *testing.T) crypto.Signer {
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}
