// Package secrets seals what CoDNA keeps for someone else and must not show
// again: a connection's URL and its header (docs/adr/0023). AES-256-GCM, with
// a random nonce before each sealed value, under CODNA_SECRETS_KEY.
//
// What is sealed is read back only to be used, at the moment of use. Nothing
// here can print, log or return it to a caller of the API.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
)

// ErrNoKey means the instance has no CODNA_SECRETS_KEY, so there is nothing
// to seal with.
var ErrNoKey = errors.New("this instance has no CODNA_SECRETS_KEY, so it cannot keep a secret")

// Box seals and opens. A nil Box has no key: every call answers ErrNoKey.
type Box struct {
	aead cipher.AEAD
}

// New makes a Box from the key as configured: 64 hex characters. Empty is no
// key, and answers a nil Box.
func New(hexKey string) (*Box, error) {
	if hexKey == "" {
		return nil, nil
	}
	key, err := hex.DecodeString(hexKey)
	if err != nil || len(key) != 32 {
		return nil, errors.New("the secrets key must be 32 bytes as 64 hex characters")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("secrets key: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("secrets key: %w", err)
	}
	return &Box{aead: aead}, nil
}

// Seal encrypts plaintext under a fresh nonce.
func (b *Box) Seal(plaintext []byte) ([]byte, error) {
	if b == nil {
		return nil, ErrNoKey
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("nonce: %w", err)
	}
	return b.aead.Seal(nonce, nonce, plaintext, nil), nil
}

// Open decrypts what Seal made. A value sealed under another key, or changed
// since, does not open: the key was replaced without the values being entered
// again, and that is said rather than guessed around.
func (b *Box) Open(sealed []byte) ([]byte, error) {
	if b == nil {
		return nil, ErrNoKey
	}
	n := b.aead.NonceSize()
	if len(sealed) < n {
		return nil, errors.New("a sealed value is too short to have been sealed here")
	}
	plain, err := b.aead.Open(nil, sealed[:n], sealed[n:], nil)
	if err != nil {
		return nil, errors.New("a sealed value does not open with this instance's CODNA_SECRETS_KEY")
	}
	return plain, nil
}
