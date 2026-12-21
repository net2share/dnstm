package certs

import (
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

	"github.com/net2share/dnstm/internal/system"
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
// unreadable, a new certificate is issued for the existing key. A key.pem that
// cannot be parsed is an error rather than being replaced.
func GetOrCreateInDir(dir, domain string) (*CertInfo, error) {
	info := GetFromDir(dir)
	if info != nil && info.Fingerprint != "" {
		return info, nil
	}

	certPath := filepath.Join(dir, CertFile)
	keyPath := filepath.Join(dir, KeyFile)
	if _, err := os.Stat(keyPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("failed to check existing key: %w", err)
	} else if err == nil {
		key, err := readECPrivateKey(keyPath)
		if err != nil {
			return nil, fmt.Errorf("%w (refusing to overwrite the existing key)", err)
		}
		fingerprint, err := issueCertificate(certPath, key, domain)
		if err != nil {
			return nil, err
		}
		chownCertFiles(certPath, keyPath)
		return &CertInfo{CertPath: certPath, KeyPath: keyPath, Fingerprint: fingerprint}, nil
	}

	return GenerateInDir(dir, domain)
}

// GetFromDir reads existing cert info from dir, returns nil if not found.
func GetFromDir(dir string) *CertInfo {
	certPath := filepath.Join(dir, CertFile)
	keyPath := filepath.Join(dir, KeyFile)

	if !CertsExist(certPath, keyPath) {
		return nil
	}

	fingerprint, err := ReadCertificateFingerprint(certPath)
	if err != nil {
		return nil
	}

	return &CertInfo{
		CertPath:    certPath,
		KeyPath:     keyPath,
		Fingerprint: fingerprint,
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
	chownCertFiles(certPath, keyPath)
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

// readECPrivateKey reads a PEM-encoded ECDSA private key (SEC 1 or PKCS #8).
func readECPrivateKey(path string) (*ecdsa.PrivateKey, error) {
	data, err := os.ReadFile(path)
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

// chownCertFiles hands the certificate, key and their directory to the dnstm
// user so the service can read them. Failure is tolerated: the user may not
// exist yet (for example in tests).
func chownCertFiles(certPath, keyPath string) {
	for _, p := range []string{certPath, keyPath, filepath.Dir(certPath)} {
		_ = system.ChownToDnstm(p)
	}
}

// ReadCertificateFingerprint reads a certificate and returns its SHA256 fingerprint.
func ReadCertificateFingerprint(certPath string) (string, error) {
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return "", err
	}

	block, _ := pem.Decode(certPEM)
	if block == nil {
		return "", fmt.Errorf("failed to decode PEM block")
	}

	hash := sha256.Sum256(block.Bytes)
	return hex.EncodeToString(hash[:]), nil
}

// CertsExist checks if both certificate files exist.
func CertsExist(certPath, keyPath string) bool {
	_, err1 := os.Stat(certPath)
	_, err2 := os.Stat(keyPath)
	return err1 == nil && err2 == nil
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
