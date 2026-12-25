// Package secretbox encrypts the few secrets SIRIUS has to be able to read
// back: a second factor's seed and a notification channel's token.
//
// Passwords, sessions and API keys are hashed, so a copy of the database gives
// none of them away. These cannot be: the server needs the value itself. Under
// a key that lives outside the database, a leaked backup is not a set of
// working authenticator apps.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// prefix marks a sealed value and the scheme it was sealed with, so values
// written before a key was set are told apart and still read.
const prefix = "enc:v1:"

const keyBytes = 32

var (
	// ErrNoKey is a sealed value read by a server that was given no key.
	ErrNoKey = errors.New("the stored secret is encrypted and SIRIUS_SECRETS_KEY is not set")
	// ErrWrongKey is a sealed value none of the given keys opens.
	ErrWrongKey = errors.New("the stored secret was encrypted with a key that is not in SIRIUS_SECRETS_KEY")
)

// Box seals with its first key and opens with any of them, which is how a key
// is replaced: put the new one in front, restart, drop the old one. The zero
// Box and a nil one have no key: they store values as they are.
type Box struct {
	keys []cipher.AEAD
}

// Parse reads a comma-separated list of base64 keys of 32 bytes each. An empty
// setting is a box with no key.
func Parse(setting string) (*Box, error) {
	box := &Box{}
	if strings.TrimSpace(setting) == "" {
		return box, nil
	}
	for i, part := range strings.Split(setting, ",") {
		// The value itself stays out of the error: it is the key.
		key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(part))
		if err != nil || len(key) != keyBytes {
			return nil, fmt.Errorf("key %d is not %d bytes of base64; make one with `openssl rand -base64 %d`",
				i+1, keyBytes, keyBytes)
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, fmt.Errorf("key %d: %w", i+1, err)
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, fmt.Errorf("key %d: %w", i+1, err)
		}
		box.keys = append(box.keys, aead)
	}
	return box, nil
}

// HasKey reports whether the box encrypts.
func (b *Box) HasKey() bool { return b != nil && len(b.keys) > 0 }

// Sealed reports whether a stored value is an encrypted one.
func Sealed(stored string) bool { return strings.HasPrefix(stored, prefix) }

// Seal encrypts a value for one place in the database. The place is
// authenticated with it, so a sealed value copied to another row does not open.
func (b *Box) Seal(place, plain string) (string, error) {
	if !b.HasKey() {
		return plain, nil
	}
	aead := b.keys[0]
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("read nonce: %w", err)
	}
	sealed := aead.Seal(nonce, nonce, []byte(plain), []byte(place))
	return prefix + base64.StdEncoding.EncodeToString(sealed), nil
}

// Open reads a stored value back. current is false when it should be written
// again: it is plain and the box has a key, or it was sealed with an older one.
func (b *Box) Open(place, stored string) (plain string, current bool, err error) {
	if !Sealed(stored) {
		return stored, !b.HasKey(), nil
	}
	if !b.HasKey() {
		return "", false, ErrNoKey
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, prefix))
	if err != nil {
		return "", false, fmt.Errorf("stored secret is damaged: %w", err)
	}
	for i, aead := range b.keys {
		if len(raw) < aead.NonceSize() {
			break
		}
		opened, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], []byte(place))
		if err == nil {
			return string(opened), i == 0, nil
		}
	}
	return "", false, ErrWrongKey
}
