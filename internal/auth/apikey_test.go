package auth_test

import (
	"strings"
	"testing"

	"github.com/sirius-io/sirius/internal/auth"
)

func TestNewAPIKey(t *testing.T) {
	plain, prefix, hash, err := auth.NewAPIKey()
	if err != nil {
		t.Fatalf("NewAPIKey: %v", err)
	}
	if !strings.HasPrefix(plain, auth.APIKeyPrefix+"_") {
		t.Fatalf("key %q does not carry the literal prefix", plain)
	}
	if len(prefix) != 8 {
		t.Fatalf("prefix = %q, want eight characters for the revocation list", prefix)
	}
	if !strings.Contains(plain, prefix) {
		t.Fatal("the stored prefix must be a substring of the key so a key can be identified without recovering it")
	}
	if hash != auth.HashAPIKey(plain) {
		t.Fatal("NewAPIKey must return the hash of the key it minted")
	}
	if strings.Contains(hash, plain) {
		t.Fatal("the hash must not carry the secret")
	}
}

func TestParseAPIKey(t *testing.T) {
	plain, prefix, _, err := auth.NewAPIKey()
	if err != nil {
		t.Fatalf("NewAPIKey: %v", err)
	}
	got, ok := auth.ParseAPIKey(plain)
	if !ok || got != prefix {
		t.Fatalf("ParseAPIKey(%q) = %q, %v; want %q", plain, got, ok, prefix)
	}

	for name, bad := range map[string]string{
		"empty":            "",
		"wrong literal":    "sirius_abcdefgh_" + strings.Repeat("a", 43),
		"too few segments": "srsk_abcdefgh",
		"short prefix":     "srsk_abc_" + strings.Repeat("a", 43),
		"short secret":     "srsk_abcdefgh_tooshort",
		"session token":    "not-an-api-key-at-all",
	} {
		t.Run(name, func(t *testing.T) {
			if _, ok := auth.ParseAPIKey(bad); ok {
				t.Fatalf("ParseAPIKey(%q) accepted a malformed key", bad)
			}
		})
	}
}

// A key from before the rename is in somebody's collector.
func TestParseAPIKey_AcceptsAKeyFromBeforeTheRename(t *testing.T) {
	prefix, ok := auth.ParseAPIKey("hlsk_0011aabb_" + strings.Repeat("a", 43))
	if !ok || prefix != "0011aabb" {
		t.Fatalf("ParseAPIKey = %q, %v; an old key must keep working", prefix, ok)
	}
	if plain, _, _, _ := auth.NewAPIKey(); !strings.HasPrefix(plain, "srsk_") {
		t.Errorf("a new key starts with %q", plain[:5])
	}
}

func TestParseScopes(t *testing.T) {
	got, err := auth.ParseScopes([]string{"ingest", "read"})
	if err != nil {
		t.Fatalf("ParseScopes: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("ParseScopes returned %d scopes", len(got))
	}
	if _, err := auth.ParseScopes([]string{"root"}); err == nil {
		t.Error("an unknown scope must not parse")
	}
	if _, err := auth.ParseScopes(nil); err == nil {
		t.Error("a key with no scope can do nothing and is a mistake, not a valid key")
	}
}

func TestScopesGrant(t *testing.T) {
	cases := []struct {
		scope auth.Scope
		perm  auth.Permission
		want  bool
	}{
		{auth.ScopeIngest, auth.PermIngestWrite, true},
		{auth.ScopeIngest, auth.PermTelemetryRead, false},

		{auth.ScopeRead, auth.PermTelemetryRead, true},
		{auth.ScopeRead, auth.PermRCARun, true},
		{auth.ScopeRead, auth.PermChangesRead, true},
		{auth.ScopeRead, auth.PermChangesWrite, false},
		{auth.ScopeRead, auth.PermUsersRead, false},

		{auth.ScopeWrite, auth.PermChangesWrite, true},
		{auth.ScopeWrite, auth.PermTelemetryRead, true},
		{auth.ScopeWrite, auth.PermIngestWrite, true},
		{auth.ScopeWrite, auth.PermUsersWrite, false},
		{auth.ScopeWrite, auth.PermSettingsWrite, false},

		{auth.ScopeAdmin, auth.PermUsersWrite, true},
		{auth.ScopeAdmin, auth.PermSettingsWrite, true},
		{auth.ScopeAdmin, auth.PermOwnerTransfer, false},
	}
	for _, c := range cases {
		if got := auth.ScopesGrant([]auth.Scope{c.scope}, c.perm); got != c.want {
			t.Errorf("ScopesGrant(%s, %s) = %v, want %v", c.scope, c.perm, got, c.want)
		}
	}

	if !auth.ScopesGrant([]auth.Scope{auth.ScopeIngest, auth.ScopeRead}, auth.PermTelemetryRead) {
		t.Error("scopes are a union: one of them granting the permission is enough")
	}
	if auth.ScopesGrant(nil, auth.PermTelemetryRead) {
		t.Error("no scopes grants nothing")
	}
}

// TestScopeAdminStopsShortOfOwnership pins the one thing no key may do: an API
// key is a machine credential, and handing the instance to someone else is not
// a machine's decision.
func TestScopeAdminStopsShortOfOwnership(t *testing.T) {
	if auth.ScopesGrant([]auth.Scope{auth.ScopeAdmin}, auth.PermOwnerTransfer) {
		t.Fatal("no scope may transfer ownership")
	}
}
