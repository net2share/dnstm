package keys

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/net2share/dnstm/internal/config"
)

// Default key file names inside a tunnel directory.
const (
	PrivateKeyFile = "server.key"
	PublicKeyFile  = "server.pub"
)

// KeyInfo holds key information.
type KeyInfo struct {
	PrivateKeyPath string
	PublicKeyPath  string
	PublicKey      string
}

// GetOrCreateInDir returns the key pair in dir, generating one only if no
// private key exists there.
//
// An existing private key is never overwritten: the public key is derived from
// it (and server.pub rewritten if it is missing or does not match). If the
// existing private key is unreadable or malformed, an error is returned rather
// than replacing it, because replacing it would invalidate every client.
func GetOrCreateInDir(dir string) (*KeyInfo, error) {
	privPath := filepath.Join(dir, PrivateKeyFile)
	pubPath := filepath.Join(dir, PublicKeyFile)

	if _, err := os.Stat(privPath); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("failed to check private key: %w", err)
		}
		return GenerateInDir(dir)
	}

	priv, err := ReadPrivateKey(privPath)
	if err != nil {
		return nil, fmt.Errorf("%w (refusing to overwrite the existing key)", err)
	}
	pubKey, err := PublicKeyFromPrivate(priv)
	if err != nil {
		return nil, err
	}

	if current, err := ReadPublicKey(pubPath); err != nil || current != pubKey {
		if err := config.WriteFileAtomic(pubPath, []byte(pubKey+"\n"), 0644); err != nil {
			return nil, fmt.Errorf("failed to write public key: %w", err)
		}
		chownKeyFiles(privPath, pubPath)
	}

	return &KeyInfo{
		PrivateKeyPath: privPath,
		PublicKeyPath:  pubPath,
		PublicKey:      pubKey,
	}, nil
}

// GetFromDir reads the existing key pair from dir. It returns nil if there is
// no valid private key. The public key is derived from the private key.
func GetFromDir(dir string) *KeyInfo {
	privPath := filepath.Join(dir, PrivateKeyFile)
	priv, err := ReadPrivateKey(privPath)
	if err != nil {
		return nil
	}
	pubKey, err := PublicKeyFromPrivate(priv)
	if err != nil {
		return nil
	}
	return &KeyInfo{
		PrivateKeyPath: privPath,
		PublicKeyPath:  filepath.Join(dir, PublicKeyFile),
		PublicKey:      pubKey,
	}
}

// GenerateInDir generates keys into dir/server.key and dir/server.pub.
func GenerateInDir(dir string) (*KeyInfo, error) {
	privPath := filepath.Join(dir, PrivateKeyFile)
	pubPath := filepath.Join(dir, PublicKeyFile)

	pubKey, err := Generate(privPath, pubPath)
	if err != nil {
		return nil, err
	}

	return &KeyInfo{
		PrivateKeyPath: privPath,
		PublicKeyPath:  pubPath,
		PublicKey:      pubKey,
	}, nil
}
