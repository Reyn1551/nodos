package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Vault handles AES-256-GCM encryption using domain-separated subkeys.
type Vault struct {
	masterKey []byte
	aesKey    []byte
}

// LoadOrCreateVault loads NODOS_MASTER_KEY from environment or persists a local key in dataDir.
func LoadOrCreateVault(dataDir string) (*Vault, error) {
	if raw := strings.TrimSpace(os.Getenv("NODOS_MASTER_KEY")); raw != "" {
		key, err := parseKey(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid NODOS_MASTER_KEY: %w", err)
		}
		return NewVault(key)
	}

	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	keyPath := filepath.Join(dataDir, ".master.key")
	if data, err := os.ReadFile(keyPath); err == nil {
		key, err := parseKey(strings.TrimSpace(string(data)))
		if err == nil {
			return NewVault(key)
		}
	}

	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.WriteFile(keyPath, []byte(hex.EncodeToString(key)), 0o600); err != nil {
		return nil, err
	}
	return NewVault(key)
}

func parseKey(raw string) ([]byte, error) {
	if len(raw) == 64 {
		if b, err := hex.DecodeString(raw); err == nil && len(b) == 32 {
			return b, nil
		}
	}
	if b, err := base64.StdEncoding.DecodeString(raw); err == nil && len(b) == 32 {
		return b, nil
	}
	if len(raw) >= 16 {
		sum := sha256.Sum256([]byte(raw))
		return sum[:], nil
	}
	return nil, errors.New("key must be 32-byte hex/base64 or at least 16 characters")
}

// NewVault creates a Vault from an exact 32-byte master key and derives a dedicated AES subkey.
func NewVault(key []byte) (*Vault, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("expected 32-byte key, got %d", len(key))
	}
	cp := make([]byte, 32)
	copy(cp, key)
	v := &Vault{masterKey: cp}
	v.aesKey = v.DeriveSubkey("nodos-vault-aes-v1")
	return v, nil
}

// DeriveSubkey derives a domain-separated 32-byte key using HMAC-SHA256.
func (v *Vault) DeriveSubkey(label string) []byte {
	mac := hmac.New(sha256.New, v.masterKey)
	mac.Write([]byte(label))
	return mac.Sum(nil)
}

// SigningKey returns a domain-separated subkey for JWT HMAC token signing.
func (v *Vault) SigningKey() []byte {
	return v.DeriveSubkey("nodos-jwt-hmac-v1")
}

// Encrypt seals plaintext using AES-256-GCM and encodes nonce+ciphertext as base64.
func (v *Vault) Encrypt(plaintext string) (string, error) {
	block, err := aes.NewCipher(v.aesKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// Decrypt opens base64-encoded AES-256-GCM ciphertext.
func (v *Vault) Decrypt(encoded string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(v.aesKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("ciphertext too short")
	}
	nonce := raw[:gcm.NonceSize()]
	ciphertext := raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// GenerateToken creates a cryptographically random prefixed token.
func GenerateToken(prefix string, numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(buf), nil
}

// HashToken produces the hex-encoded SHA-256 hash of a raw token.
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
