// Package vault encrypts the secrets of the companies before they are stored.
package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
)

// Errors of the vault. None of them has what was being encrypted.
var (
	ErrKey     = errors.New("vault: the encryption key must have 64 hexadecimal characters")
	ErrNoKey   = errors.New("vault: there is no encryption key")
	ErrDamaged = errors.New("vault: the stored secret does not open with this encryption key")
)

// Vault encrypts with AES-256-GCM. Each secret is tied to its company, so it does not open as if it were of another.
// A nil Vault has no key: it seals and opens nothing.
type Vault struct{ aead cipher.AEAD }

// New takes 32 bytes in hexadecimal.
func New(key string) (*Vault, error) {
	raw, err := hex.DecodeString(key)
	if err != nil || len(raw) != 32 {
		return nil, ErrKey
	}

	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}

	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	return &Vault{aead}, nil
}

// Seal returns what can be stored of a secret.
func (v *Vault) Seal(companyID, secret string) ([]byte, error) {
	if v == nil {
		return nil, ErrNoKey
	}

	nonce := make([]byte, v.aead.NonceSize())
	_, _ = rand.Read(nonce) // never fails

	return v.aead.Seal(nonce, nonce, []byte(secret), []byte(companyID)), nil
}

// Open returns what was sealed for the company.
func (v *Vault) Open(companyID string, sealed []byte) (string, error) {
	if v == nil {
		return "", ErrNoKey
	}

	size := v.aead.NonceSize()
	if len(sealed) < size {
		return "", ErrDamaged
	}

	secret, err := v.aead.Open(nil, sealed[:size], sealed[size:], []byte(companyID))
	if err != nil {
		return "", ErrDamaged
	}

	return string(secret), nil
}
