// Package secretbox encrypts small secrets (forge OAuth tokens) at rest with AES-256-GCM,
// and generates/hashes opaque bearer tokens.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"strings"
)

// Box encrypts and decrypts with a fixed 32-byte key.
type Box struct{ aead cipher.AEAD }

// New creates a Box. key must be 32 bytes.
func New(key []byte) (*Box, error) {
	if len(key) != 32 {
		return nil, errors.New("encryption key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Seal encrypts plaintext. Empty input yields nil.
func (b *Box) Seal(plaintext string) []byte {
	if plaintext == "" {
		return nil
	}
	nonce := make([]byte, b.aead.NonceSize())
	_, _ = rand.Read(nonce) // never fails (crypto/rand, Go 1.24+)
	return b.aead.Seal(nonce, nonce, []byte(plaintext), nil)
}

// Open decrypts ciphertext produced by Seal. Nil input yields "".
func (b *Box) Open(ciphertext []byte) (string, error) {
	if len(ciphertext) == 0 {
		return "", nil
	}
	n := b.aead.NonceSize()
	if len(ciphertext) < n {
		return "", errors.New("ciphertext too short")
	}
	pt, err := b.aead.Open(nil, ciphertext[:n], ciphertext[n:], nil)
	if err != nil {
		return "", errors.New("decrypting stored secret failed (was the encryption key changed?)")
	}
	return string(pt), nil
}

var enc = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewToken returns a random token with the given prefix, e.g. "fps_…".
func NewToken(prefix string) string {
	b := make([]byte, 20)
	_, _ = rand.Read(b) // never fails (crypto/rand, Go 1.24+)
	return prefix + strings.ToLower(enc.EncodeToString(b))
}

// RandomID returns a random hex identifier of n bytes.
func RandomID(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // never fails (crypto/rand, Go 1.24+)
	return hex.EncodeToString(b)
}

// Hash returns the SHA-256 hex digest used to store tokens.
func Hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
