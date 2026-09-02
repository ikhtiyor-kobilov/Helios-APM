// Package auth is HELIOS identity: who is calling, and what they may do.
//
// The pure halves — password hashing, the role matrix, token minting — have no
// store behind them, so most of what protects the API is testable without a
// database. The store-backed half lives in service.go and depends on an
// interface this package declares, the way internal/api declares its Store.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"unicode"

	"golang.org/x/crypto/argon2"
)

// argonVersion is the only Argon2 version this build accepts. A hash carrying
// any other version was written by something else and is not ours to trust.
const argonVersion = argon2.Version

// Password length bounds. The floor is a policy choice; the ceiling is a
// defence, since the hasher's cost is linear in the input it must copy and an
// unbounded password is a cheap way to make the server do expensive work.
const (
	minPasswordLength = 12
	maxPasswordLength = 1024
)

// ErrWeakPassword is returned by ValidatePassword. It is a single error rather
// than one per rule so a caller can test for it; the message names the rule.
var ErrWeakPassword = errors.New("auth: password rejected")

// Params are the Argon2id cost parameters.
//
// They travel with the hash rather than being assumed, so raising them later
// re-hashes each password on its next login instead of invalidating the table.
type Params struct {
	MemoryKiB   uint32
	Time        uint32
	Parallelism uint8
	SaltLength  uint32
	KeyLength   uint32
}

// DefaultParams is what this build writes today: 64 MiB, three passes, four
// lanes. About 60ms on the reference host — slow enough to matter to an
// attacker with the table, fast enough that a login does not feel broken.
//
// The API overrides the first three from configuration; the salt and key
// lengths are not configurable because nothing is gained by moving them.
func DefaultParams() Params {
	return Params{
		MemoryKiB:   65536,
		Time:        3,
		Parallelism: 4,
		SaltLength:  16,
		KeyLength:   32,
	}
}

// weakerThan reports whether a hash written with p should be rewritten now that
// current is what the build uses.
func (p Params) weakerThan(current Params) bool {
	return p.MemoryKiB < current.MemoryKiB ||
		p.Time < current.Time ||
		p.Parallelism < current.Parallelism ||
		p.KeyLength < current.KeyLength
}

// ValidatePassword applies the password policy.
//
// The policy is length and non-emptiness, deliberately: composition rules
// ("one digit, one symbol") push people towards short passwords that satisfy a
// checker, and a long passphrase beats them all.
func ValidatePassword(plain string) error {
	if len(plain) < minPasswordLength {
		return fmt.Errorf("%w: at least %d characters", ErrWeakPassword, minPasswordLength)
	}
	if len(plain) > maxPasswordLength {
		return fmt.Errorf("%w: at most %d bytes", ErrWeakPassword, maxPasswordLength)
	}
	if strings.TrimFunc(plain, unicode.IsSpace) == "" {
		return fmt.Errorf("%w: it is only whitespace", ErrWeakPassword)
	}
	return nil
}

// HashPassword returns the PHC-encoded Argon2id hash of plain.
func HashPassword(plain string, p Params) (string, error) {
	salt := make([]byte, p.SaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: read salt: %w", err)
	}

	key := argon2.IDKey([]byte(plain), salt, p.Time, p.MemoryKiB, p.Parallelism, p.KeyLength)

	// PHC uses unpadded standard base64, not the URL alphabet.
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argonVersion, p.MemoryKiB, p.Time, p.Parallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

// VerifyPassword reports whether plain produced encoded, and whether the stored
// hash is weaker than current.
//
// The parameters in use are passed in rather than read from DefaultParams
// because they are configurable: an operator who raised HELIOS_ARGON2_MEMORY_KIB
// wants existing passwords rewritten at that setting, not at the built-in one.
//
// It never returns an error. A malformed hash and a wrong password are the same
// answer to the caller — no — and giving them separate paths is how a login
// endpoint ends up telling an attacker which accounts exist.
func VerifyPassword(encoded, plain string, current Params) (ok bool, needsRehash bool) {
	p, salt, want, err := decodeHash(encoded)
	if err != nil {
		return false, false
	}

	got := argon2.IDKey([]byte(plain), salt, p.Time, p.MemoryKiB, p.Parallelism, p.KeyLength)
	if subtle.ConstantTimeCompare(got, want) != 1 {
		return false, false
	}
	return true, p.weakerThan(current)
}

// dummySalt stands in for a stored user's salt when a login names an address
// with no account. Its value does not matter — the derived key is discarded —
// only that the work is really done.
var dummySalt = mustRandomSalt()

func mustRandomSalt() []byte {
	salt := make([]byte, DefaultParams().SaltLength)
	if _, err := rand.Read(salt); err != nil {
		// A process that cannot read randomness cannot mint session tokens
		// either; failing at boot beats failing later with a weak one.
		panic("auth: no entropy for the dummy salt: " + err.Error())
	}
	return salt
}

// VerifyDummy spends what a verification costs and discards the answer. The
// login path calls it when the email is unknown.
//
// Without it the response time says whether an email has an account, which
// turns the login form into an account enumerator.
func VerifyDummy(plain string, p Params) {
	runtime.KeepAlive(argon2.IDKey([]byte(plain), dummySalt, p.Time, p.MemoryKiB, p.Parallelism, p.KeyLength))
}

// decodeHash parses the PHC encoding back into its parts.
func decodeHash(encoded string) (Params, []byte, []byte, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" {
		return Params{}, nil, nil, errors.New("auth: hash is not in PHC form")
	}
	if parts[1] != "argon2id" {
		return Params{}, nil, nil, fmt.Errorf("auth: unsupported algorithm %q", parts[1])
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil {
		return Params{}, nil, nil, fmt.Errorf("auth: unreadable version %q", parts[2])
	}
	if version != argonVersion {
		return Params{}, nil, nil, fmt.Errorf("auth: unsupported argon2 version %d", version)
	}

	var p Params
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.MemoryKiB, &p.Time, &p.Parallelism); err != nil {
		return Params{}, nil, nil, fmt.Errorf("auth: unreadable parameters %q", parts[3])
	}

	salt, err := base64.RawStdEncoding.Strict().DecodeString(parts[4])
	if err != nil {
		return Params{}, nil, nil, fmt.Errorf("auth: unreadable salt: %w", err)
	}
	key, err := base64.RawStdEncoding.Strict().DecodeString(parts[5])
	if err != nil {
		return Params{}, nil, nil, fmt.Errorf("auth: unreadable hash: %w", err)
	}

	p.SaltLength = uint32(len(salt))
	p.KeyLength = uint32(len(key))
	if p.SaltLength == 0 || p.KeyLength == 0 {
		return Params{}, nil, nil, errors.New("auth: hash carries an empty salt or key")
	}

	return p, salt, key, nil
}
