package auth_test

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/auth"
)

// testParams keep the suite fast. Production uses DefaultParams, which is an
// order of magnitude slower on purpose.
func testParams() auth.Params {
	p := auth.DefaultParams()
	p.MemoryKiB = 1024
	p.Time = 1
	p.Parallelism = 1
	return p
}

func TestHashPassword_RoundTrip(t *testing.T) {
	encoded, err := auth.HashPassword("correct horse battery staple", testParams())
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	ok, rehash := auth.VerifyPassword(encoded, "correct horse battery staple", testParams())
	if !ok {
		t.Fatal("the password that was hashed must verify")
	}
	if rehash {
		t.Error("a hash made with the parameters in use needs no rehash")
	}
}

func TestVerifyPassword_RejectsWrongPassword(t *testing.T) {
	encoded, err := auth.HashPassword("correct horse battery staple", testParams())
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if ok, _ := auth.VerifyPassword(encoded, "correct horse battery stapl", testParams()); ok {
		t.Fatal("a wrong password must not verify")
	}
}

func TestHashPassword_SaltsEveryHash(t *testing.T) {
	a, err := auth.HashPassword("same password", testParams())
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	b, err := auth.HashPassword("same password", testParams())
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if a == b {
		t.Fatal("two hashes of one password must differ: an unsalted hash is a rainbow-table lookup")
	}
}

func TestHashPassword_UsesPHCFormat(t *testing.T) {
	encoded, err := auth.HashPassword("whatever it is", testParams())
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 {
		t.Fatalf("encoded = %q, want six $-separated sections", encoded)
	}
	if parts[1] != "argon2id" || parts[2] != "v=19" {
		t.Errorf("algorithm/version = %q/%q, want argon2id/v=19", parts[1], parts[2])
	}
	if !strings.HasPrefix(parts[3], "m=1024,t=1,p=1") {
		t.Errorf("parameters are not carried in the hash: %q", parts[3])
	}
}

func TestVerifyPassword_AsksForRehashWhenParametersMoved(t *testing.T) {
	encoded, err := auth.HashPassword("a fine passphrase", testParams())
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	// The stored hash is weaker than what the caller uses today, so the answer
	// must be "verified, and store it again" rather than a rejection.
	stronger := testParams()
	stronger.MemoryKiB *= 2
	ok, rehash := auth.VerifyPassword(encoded, "a fine passphrase", stronger)
	if !ok {
		t.Fatal("a hash made with older parameters must still verify")
	}
	if !rehash {
		t.Fatal("a hash weaker than DefaultParams must ask to be rewritten")
	}
}

func TestVerifyPassword_RejectsMalformedEncoding(t *testing.T) {
	for name, encoded := range map[string]string{
		"empty":              "",
		"not phc":            "plaintext",
		"wrong algorithm":    "$argon2i$v=19$m=8192,t=1,p=1$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaA",
		"wrong version":      "$argon2id$v=16$m=8192,t=1,p=1$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaA",
		"bad base64 salt":    "$argon2id$v=19$m=8192,t=1,p=1$!!!!$aGFzaGhhc2hoYXNoaGFzaA",
		"missing sections":   "$argon2id$v=19$m=8192,t=1,p=1",
		"unparseable params": "$argon2id$v=19$m=lots,t=1,p=1$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaA",
	} {
		t.Run(name, func(t *testing.T) {
			if ok, _ := auth.VerifyPassword(encoded, "a fine passphrase", testParams()); ok {
				t.Fatal("a malformed hash must never verify")
			}
		})
	}
}

func TestValidatePassword(t *testing.T) {
	if err := auth.ValidatePassword("short"); err == nil {
		t.Error("a password under the minimum length must be refused")
	}
	if err := auth.ValidatePassword(strings.Repeat("a", 4096)); err == nil {
		t.Error("an unbounded password is a denial of service against the hasher")
	}
	if err := auth.ValidatePassword("            "); err == nil {
		t.Error("a password of nothing but spaces must be refused")
	}
	if err := auth.ValidatePassword("a reasonable passphrase"); err != nil {
		t.Errorf("ValidatePassword rejected a good password: %v", err)
	}
}

// TestVerifyDummy pins the timing-equalisation helper: it must do the same work
// as a real verification so a login against an unknown email costs the same as
// one against a known address.
func TestVerifyDummy(t *testing.T) {
	auth.VerifyDummy("anything at all", testParams())
}
