package keys

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/net2share/dnstm/internal/system"
	"golang.org/x/crypto/curve25519"
)

// keyHexLen is the length of a hex-encoded Curve25519 key (32 bytes).
const keyHexLen = 64

// Generate creates a new Curve25519 key pair for dnstt.
// Keys are stored as 64-character hex strings (32 bytes).
func Generate(privateKeyPath, publicKeyPath string) (publicKey string, err error) {
	if err := os.MkdirAll(filepath.Dir(privateKeyPath), 0750); err != nil {
		return "", fmt.Errorf("failed to create key directory: %w", err)
	}

	// Generate 32 random bytes for private key
	var privateKey [32]byte
	if _, err := rand.Read(privateKey[:]); err != nil {
		return "", fmt.Errorf("failed to generate private key: %w", err)
	}

	// Clamp the private key for Curve25519
	privateKey[0] &= 248
	privateKey[31] &= 127
	privateKey[31] |= 64

	publicKeyHex, err := PublicKeyFromPrivate(privateKey)
	if err != nil {
		return "", err
	}

	if err := writeFileAtomic(privateKeyPath, []byte(hex.EncodeToString(privateKey[:])+"\n"), 0600); err != nil {
		return "", fmt.Errorf("failed to write private key: %w", err)
	}
	if err := writeFileAtomic(publicKeyPath, []byte(publicKeyHex+"\n"), 0644); err != nil {
		return "", fmt.Errorf("failed to write public key: %w", err)
	}

	chownKeyFiles(privateKeyPath, publicKeyPath)

	return publicKeyHex, nil
}

// PublicKeyFromPrivate derives the hex-encoded public key for a private key.
func PublicKeyFromPrivate(privateKey [32]byte) (string, error) {
	pub, err := curve25519.X25519(privateKey[:], curve25519.Basepoint)
	if err != nil {
		return "", fmt.Errorf("failed to derive public key: %w", err)
	}
	return hex.EncodeToString(pub), nil
}

// ReadPrivateKey reads and parses a hex-encoded private key file.
func ReadPrivateKey(privateKeyPath string) ([32]byte, error) {
	var key [32]byte
	data, err := os.ReadFile(privateKeyPath)
	if err != nil {
		return key, err
	}
	raw, err := parseHexKey(string(data))
	if err != nil {
		return key, fmt.Errorf("invalid private key in %s: %w", privateKeyPath, err)
	}
	copy(key[:], raw)
	return key, nil
}

// PublicKeyForFile derives the public key for a private key file. It works for
// user-provided keys that have no server.pub beside them.
func PublicKeyForFile(privateKeyPath string) (string, error) {
	priv, err := ReadPrivateKey(privateKeyPath)
	if err != nil {
		return "", err
	}
	return PublicKeyFromPrivate(priv)
}

// ReadPublicKey reads and validates a hex-encoded public key file.
func ReadPublicKey(publicKeyPath string) (string, error) {
	data, err := os.ReadFile(publicKeyPath)
	if err != nil {
		return "", err
	}
	if _, err := parseHexKey(string(data)); err != nil {
		return "", fmt.Errorf("invalid public key in %s: %w", publicKeyPath, err)
	}
	return strings.ToLower(strings.TrimSpace(string(data))), nil
}

// KeysExist reports whether both key files exist.
func KeysExist(privateKeyPath, publicKeyPath string) bool {
	_, err1 := os.Stat(privateKeyPath)
	_, err2 := os.Stat(publicKeyPath)
	return err1 == nil && err2 == nil
}

// parseHexKey validates a 64-character hex key, ignoring surrounding whitespace.
func parseHexKey(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if len(s) != keyHexLen {
		return nil, fmt.Errorf("expected %d hex characters, got %d", keyHexLen, len(s))
	}
	raw, err := hex.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("not valid hex: %w", err)
	}
	return raw, nil
}

// writeFileAtomic writes data to a temporary file in the same directory and
// renames it into place, so a crash never leaves a truncated key file.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// chownKeyFiles hands key files and their directory to the dnstm user so the
// service can read them. Failure is tolerated: the user may not exist yet
// (for example in tests), and the builder chowns the tunnel directory again
// when the service is created.
func chownKeyFiles(privateKeyPath, publicKeyPath string) {
	for _, p := range []string{privateKeyPath, publicKeyPath, filepath.Dir(privateKeyPath)} {
		_ = system.ChownToDnstm(p)
	}
}
