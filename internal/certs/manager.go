package certs

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/net2share/dnstm/internal/fsutil"
)

// Default certificate file names inside a tunnel directory.
const (
	CertFile = "cert.pem"
	KeyFile  = "key.pem"
)

// CertInfo holds certificate information.
type CertInfo struct {
	CertPath    string
	KeyPath     string
	Fingerprint string
}

// GetOrCreateInDir returns existing certificate info from dir, or generates a new one.
//
// An existing key.pem is never overwritten: if the certificate is missing or
// has no certificate in it, a new certificate is issued for the existing key.
// A key.pem that cannot be parsed, or a certificate for another key, is an
// error rather than being replaced.
func GetOrCreateInDir(dir, domain string) (*CertInfo, error) {
	if info := GetFromDir(dir); info != nil {
		return info, nil
	}

	certPath := filepath.Join(dir, CertFile)
	keyPath := filepath.Join(dir, KeyFile)
	for _, p := range []string{certPath, keyPath} {
		if fi, err := os.Lstat(p); err == nil && !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular file", p)
		}
	}
	if _, err := os.Lstat(keyPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("failed to check existing key: %w", err)
	} else if err == nil {
		if _, err := readPrivateKey(keyPath); err != nil {
			return nil, fmt.Errorf("%w (refusing to overwrite the existing key)", err)
		}
		if _, _, err := readCertificate(certPath); err == nil {
			return nil, fmt.Errorf("%s is not the certificate for %s (refusing to replace either)", certPath, keyPath)
		}
		key, err := readECPrivateKey(keyPath)
		if err != nil {
			return nil, fmt.Errorf("%w (refusing to overwrite the existing key)", err)
		}
		fingerprint, err := issueCertificate(certPath, key, domain)
		if err != nil {
			return nil, err
		}
		return &CertInfo{CertPath: certPath, KeyPath: keyPath, Fingerprint: fingerprint}, nil
	}

	return GenerateInDir(dir, domain)
}

// GetFromDir returns the certificate and key in dir when the key parses and
// belongs to the certificate, or nil. A certificate Go cannot parse (OpenSSL
// is more lenient) is kept as it is, with only its key checked.
func GetFromDir(dir string) *CertInfo {
	certPath := filepath.Join(dir, CertFile)
	keyPath := filepath.Join(dir, KeyFile)

	der, cert, err := readCertificate(certPath)
	if err != nil {
		return nil
	}
	key, err := readPrivateKey(keyPath)
	if err != nil {
		return nil
	}
	if cert != nil {
		pub, ok := key.Public().(interface{ Equal(crypto.PublicKey) bool })
		if !ok || !pub.Equal(cert.PublicKey) {
			return nil
		}
	}

	return &CertInfo{
		CertPath:    certPath,
		KeyPath:     keyPath,
		Fingerprint: fingerprintOf(der),
	}
}

// GenerateInDir generates a certificate into dir/cert.pem and dir/key.pem.
func GenerateInDir(dir, domain string) (*CertInfo, error) {
	certPath := filepath.Join(dir, CertFile)
	keyPath := filepath.Join(dir, KeyFile)

	fingerprint, err := GenerateCertificate(certPath, keyPath, domain)
	if err != nil {
		return nil, err
	}

	return &CertInfo{
		CertPath:    certPath,
		KeyPath:     keyPath,
		Fingerprint: fingerprint,
	}, nil
}

// GenerateCertificate creates a new ECDSA P-256 key and a self-signed
// certificate for it.
func GenerateCertificate(certPath, keyPath, domain string) (fingerprint string, err error) {
	if err := os.MkdirAll(filepath.Dir(certPath), 0750); err != nil {
		return "", fmt.Errorf("failed to create cert directory: %w", err)
	}

	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", fmt.Errorf("failed to generate private key: %w", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(privateKey)
	if err != nil {
		return "", fmt.Errorf("failed to marshal private key: %w", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(keyPath, keyPEM, 0600); err != nil {
		return "", fmt.Errorf("failed to write private key: %w", err)
	}

	fingerprint, err = issueCertificate(certPath, privateKey, domain)
	if err != nil {
		return "", err
	}
	return fingerprint, nil
}

// issueCertificate writes a self-signed certificate for key to certPath and
// returns its SHA-256 fingerprint.
func issueCertificate(certPath string, key *ecdsa.PrivateKey, domain string) (string, error) {
	serialNumber, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return "", fmt.Errorf("failed to generate serial number: %w", err)
	}

	template := x509.Certificate{
		SerialNumber: serialNumber,
		Subject: pkix.Name{
			CommonName:   domain,
			Organization: []string{"DNSTM Router"},
		},
		NotBefore:             time.Now(),
		NotAfter:              time.Now().AddDate(10, 0, 0), // 10 years validity
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{domain},
	}

	certDER, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		return "", fmt.Errorf("failed to create certificate: %w", err)
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	if err := os.WriteFile(certPath, certPEM, 0644); err != nil {
		return "", fmt.Errorf("failed to write certificate: %w", err)
	}

	hash := sha256.Sum256(certDER)
	return hex.EncodeToString(hash[:]), nil
}

// readPrivateKey returns the first private key in a PEM file, of any type
// and in PKCS #1, SEC 1 or PKCS #8 form, skipping other blocks (such as the
// EC PARAMETERS block openssl ecparam writes first).
func readPrivateKey(path string) (crypto.Signer, error) {
	data, err := fsutil.ReadRegularFile(path)
	if err != nil {
		return nil, err
	}
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			return nil, fmt.Errorf("invalid private key in %s: no private key", path)
		}
		if !strings.HasSuffix(block.Type, "PRIVATE KEY") {
			continue
		}
		var key any
		if key, err = x509.ParsePKCS8PrivateKey(block.Bytes); err != nil {
			if key, err = x509.ParseECPrivateKey(block.Bytes); err != nil {
				key, err = x509.ParsePKCS1PrivateKey(block.Bytes)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("invalid private key in %s: %w", path, err)
		}
		signer, ok := key.(crypto.Signer)
		if !ok {
			return nil, fmt.Errorf("invalid private key in %s: unsupported key type", path)
		}
		return signer, nil
	}
}

// readECPrivateKey reads a PEM-encoded ECDSA private key (SEC 1 or PKCS #8),
// the kind dnstm issues certificates for.
func readECPrivateKey(path string) (*ecdsa.PrivateKey, error) {
	data, err := fsutil.ReadRegularFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, fmt.Errorf("invalid private key in %s: no PEM block", path)
	}
	if key, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("invalid private key in %s: %w", path, err)
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("invalid private key in %s: not an ECDSA key", path)
	}
	return key, nil
}

// ReadCertificateFingerprint returns the SHA-256 fingerprint of the first
// certificate in certPath, which is the one clients pin.
func ReadCertificateFingerprint(certPath string) (string, error) {
	der, _, err := readCertificate(certPath)
	if err != nil {
		return "", err
	}
	return fingerprintOf(der), nil
}

// readCertificate returns the DER bytes of the first CERTIFICATE block in
// path, skipping any other block (such as a key stored in the same file),
// and the parsed certificate, or nil if Go cannot parse it.
func readCertificate(path string) ([]byte, *x509.Certificate, error) {
	data, err := fsutil.ReadRegularFile(path)
	if err != nil {
		return nil, nil, err
	}
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			return nil, nil, fmt.Errorf("no certificate in %s", path)
		}
		if block.Type == "CERTIFICATE" {
			cert, _ := x509.ParseCertificate(block.Bytes)
			return block.Bytes, cert, nil
		}
	}
}

func fingerprintOf(der []byte) string {
	hash := sha256.Sum256(der)
	return hex.EncodeToString(hash[:])
}

// FormatFingerprint formats a fingerprint for display (with colons).
func FormatFingerprint(fingerprint string) string {
	if len(fingerprint) != 64 {
		return fingerprint
	}

	result := ""
	for i := 0; i < len(fingerprint); i += 2 {
		if i > 0 {
			result += ":"
		}
		result += strings.ToUpper(fingerprint[i : i+2])
	}
	return result
}
