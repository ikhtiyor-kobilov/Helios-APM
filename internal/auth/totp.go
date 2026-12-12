package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238 is HMAC-SHA1; every authenticator app speaks only it.
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/model"
)

/*
 * Two-step sign-in: a six-digit code from an authenticator app (RFC 6238,
 * thirty-second steps) after the password, or one of ten recovery codes when
 * the phone is gone.
 *
 * A secret is pending until a code from it has been typed back, so an account
 * is never switched to "needs a code" by a scan that did not work. A code is
 * accepted once: the step it came from is remembered, and a code from that
 * step or an older one is refused, so one read over a shoulder signs in once.
 * Recovery codes are random enough that SHA-256 is the right hash for them —
 * argon2 is for passwords people choose — and each is spent on use.
 */

var (
	// ErrSecondFactorRequired is a right password on an account that also
	// needs a code: the login form asks for it and sends both again.
	ErrSecondFactorRequired = errors.New("auth: a sign-in code is required")
	// ErrInvalidSecondFactor is a wrong, reused or expired code.
	ErrInvalidSecondFactor = errors.New("auth: the sign-in code is wrong")
	// ErrTOTPAlreadyOn refuses a new secret over a working one: turning it off
	// first needs the password, so a borrowed session cannot swap the phone.
	ErrTOTPAlreadyOn = errors.New("auth: two-step sign-in is already on")
	// ErrTOTPNotPending is an enable without a setup in front of it.
	ErrTOTPNotPending = errors.New("auth: start two-step setup first")
)

const (
	totpStep          = 30 * time.Second
	totpDigits        = 6
	recoveryCodeCount = 10
)

// TOTP is one account's second factor. EnabledAt is nil while the secret is
// pending confirmation.
type TOTP struct {
	UserID         int64
	Secret         string
	EnabledAt      *time.Time
	RecoveryHashes []string
	// LastStep is the newest thirty-second step a code was accepted from.
	LastStep int64
}

// TOTPStatus is what the account page shows.
type TOTPStatus struct {
	Enabled      bool `json:"enabled"`
	RecoveryLeft int  `json:"recovery_left"`
}

// NewTOTPSecret is 160 random bits in unpadded base32, the form the apps take.
func NewTOTPSecret() (string, error) {
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("auth: totp secret: %w", err)
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw), nil
}

// TOTPCode is the code for one step.
func TOTPCode(secret string, step int64) (string, error) {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(secret))
	if err != nil {
		return "", fmt.Errorf("auth: totp secret: %w", err)
	}
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	// RFC 4226 dynamic truncation.
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, value%1_000_000), nil
}

func stepAt(t time.Time) int64 { return t.Unix() / int64(totpStep/time.Second) }

// matchTOTP returns the step a code belongs to, allowing one step either side
// for a phone clock that drifts, and refusing any step not newer than last.
func matchTOTP(secret, code string, now time.Time, last int64) (int64, bool) {
	code = strings.TrimSpace(code)
	if len(code) != totpDigits {
		return 0, false
	}
	current := stepAt(now)
	for _, step := range []int64{current, current - 1, current + 1} {
		if step <= last {
			continue
		}
		want, err := TOTPCode(secret, step)
		if err == nil && subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// normalizeRecovery lets a code be typed with or without its dash, in any case.
func normalizeRecovery(code string) string {
	return strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(code))
}

func hashRecovery(code string) string {
	sum := sha256.Sum256([]byte(normalizeRecovery(code)))
	return hex.EncodeToString(sum[:])
}

// newRecoveryCodes returns the codes to show once and their hashes to keep.
func newRecoveryCodes() (codes, hashes []string, err error) {
	for range recoveryCodeCount {
		raw := make([]byte, 5)
		if _, err := rand.Read(raw); err != nil {
			return nil, nil, fmt.Errorf("auth: recovery code: %w", err)
		}
		text := hex.EncodeToString(raw)
		code := text[:5] + "-" + text[5:]
		codes = append(codes, code)
		hashes = append(hashes, hashRecovery(code))
	}
	return codes, hashes, nil
}

// checkSecondFactor accepts a TOTP code or spends a recovery code, and
// returns the record as it must be saved afterwards.
func checkSecondFactor(t TOTP, code string, now time.Time) (TOTP, bool) {
	if step, ok := matchTOTP(t.Secret, code, now, t.LastStep); ok {
		t.LastStep = step
		return t, true
	}
	want := hashRecovery(code)
	for i, hash := range t.RecoveryHashes {
		if subtle.ConstantTimeCompare([]byte(hash), []byte(want)) == 1 {
			t.RecoveryHashes = append(append([]string{}, t.RecoveryHashes[:i]...), t.RecoveryHashes[i+1:]...)
			return t, true
		}
	}
	return t, false
}

// TOTPStatus says whether an account has two-step sign-in on.
func (a *Authenticator) TOTPStatus(ctx context.Context, userID int64) (TOTPStatus, error) {
	t, err := a.store.TOTPForUser(ctx, userID)
	if errors.Is(err, model.ErrNotFound) {
		return TOTPStatus{}, nil
	}
	if err != nil {
		return TOTPStatus{}, err
	}
	return TOTPStatus{Enabled: t.EnabledAt != nil, RecoveryLeft: len(t.RecoveryHashes)}, nil
}

// BeginTOTP stores a new pending secret and returns it with the otpauth URI
// an authenticator app reads.
func (a *Authenticator) BeginTOTP(ctx context.Context, userID int64, email string) (secret, uri string, err error) {
	existing, err := a.store.TOTPForUser(ctx, userID)
	if err == nil && existing.EnabledAt != nil {
		return "", "", ErrTOTPAlreadyOn
	}
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		return "", "", err
	}
	if secret, err = NewTOTPSecret(); err != nil {
		return "", "", err
	}
	if err := a.store.SaveTOTP(ctx, TOTP{UserID: userID, Secret: secret}); err != nil {
		return "", "", err
	}
	label := url.PathEscape("HELIOS:" + email)
	query := url.Values{"secret": {secret}, "issuer": {"HELIOS"}, "digits": {"6"}, "period": {"30"}}
	return secret, "otpauth://totp/" + label + "?" + query.Encode(), nil
}

// EnableTOTP confirms the pending secret with a code from it and returns the
// recovery codes, which exist in this response and nowhere else.
func (a *Authenticator) EnableTOTP(ctx context.Context, userID int64, code string) ([]string, error) {
	t, err := a.store.TOTPForUser(ctx, userID)
	if errors.Is(err, model.ErrNotFound) {
		return nil, ErrTOTPNotPending
	}
	if err != nil {
		return nil, err
	}
	if t.EnabledAt != nil {
		return nil, ErrTOTPAlreadyOn
	}
	step, ok := matchTOTP(t.Secret, code, a.now(), t.LastStep)
	if !ok {
		return nil, ErrInvalidSecondFactor
	}
	codes, hashes, err := newRecoveryCodes()
	if err != nil {
		return nil, err
	}
	now := a.now()
	t.EnabledAt, t.RecoveryHashes, t.LastStep = &now, hashes, step
	if err := a.store.SaveTOTP(ctx, t); err != nil {
		return nil, err
	}
	return codes, nil
}

// DisableTOTP turns two-step sign-in off for the account's owner, who proves
// it with the password: a session left open on someone's desk is not enough.
func (a *Authenticator) DisableTOTP(ctx context.Context, userID int64, password string) error {
	user, err := a.store.UserByID(ctx, userID)
	if err != nil {
		return err
	}
	if ok, _ := VerifyPassword(user.PasswordHash, password, a.params); !ok {
		return ErrInvalidCredentials
	}
	return a.store.DeleteTOTP(ctx, userID)
}
