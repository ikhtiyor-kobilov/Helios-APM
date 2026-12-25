package auth

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
)

// APIKeyPrefix is the literal every SIRIUS key starts with. It exists so a key
// pasted into a chat message or committed to a repository can be recognised for
// what it is by a secret scanner, and so this package can tell a key from a
// session token without a database round trip.
const APIKeyPrefix = "srsk"

// legacyAPIKeyPrefix starts the keys issued before the product was renamed. They
// sit in collectors and pipelines nobody wants to visit for a rename, so they
// keep working until they are revoked or expire; no new one is issued.
const legacyAPIKeyPrefix = "hlsk"

const (
	// keyPrefixLength is the public half stored in clear. Eight characters is
	// enough to identify a key in a list and to revoke it, and reveals nothing.
	// It is hex rather than base64: the separator is "_", and base64url would
	// put one inside the prefix itself.
	keyPrefixLength = 8
	keyPrefixBytes  = 4
	// keySecretBytes is 256 bits, encoded to 43 characters.
	keySecretBytes = 32
	// minSecretLength is what ParseAPIKey demands before it spends a hash.
	minSecretLength = 43
)

// Scope narrows an API key below the role of the person who created it.
type Scope string

const (
	ScopeIngest Scope = "ingest"
	ScopeRead   Scope = "read"
	ScopeWrite  Scope = "write"
	ScopeAdmin  Scope = "admin"
)

// scopePermissions is what each scope grants, before the holder's role narrows
// it further. It is built by composition for the same reason the role matrix
// is: a permission added to read must not be forgotten in write.
//
// No scope grants owner:transfer. An API key is a machine credential, and
// handing the instance to someone else is not a machine's decision.
var scopePermissions = map[Scope]map[Permission]struct{}{
	ScopeIngest: permissionSet(PermIngestWrite),
	ScopeRead:   readScopePerms,
	ScopeWrite:  writeScopePerms,
	ScopeAdmin:  adminScopePerms,
}

var (
	readScopePerms = permissionSet(
		PermTelemetryRead, PermRCARun,
		PermChangesRead, PermServicesRead,
		PermAlertsRead, PermIncidentsRead, PermChannelsRead,
	)
	writeScopePerms = extend(readScopePerms,
		PermChangesWrite, PermServicesWrite,
		PermAlertsWrite, PermAlertsAck, PermIncidentsWrite,
		PermIngestWrite,
	)
	// PermServicesPurge is missing from every scope on purpose, next to
	// PermOwnerTransfer and for the same reason: deleting every signal a
	// service ever sent is not a decision a key left in a CI job should be able
	// to make on its own.
	adminScopePerms = extend(writeScopePerms,
		PermUsersRead, PermUsersWrite,
		PermAPIKeysRead, PermAPIKeysWrite,
		PermTeamsRead, PermTeamsWrite,
		PermChannelsWrite,
		PermSettingsRead, PermSettingsWrite,
		PermAuditRead,
	)
)

// NewAPIKey mints a key and returns it with the two things to store: the public
// prefix and the digest. The plaintext is shown once and never recoverable.
func NewAPIKey() (plain, prefix, hash string, err error) {
	prefixBuf := make([]byte, keyPrefixBytes)
	if _, err := rand.Read(prefixBuf); err != nil {
		return "", "", "", fmt.Errorf("auth: read key prefix: %w", err)
	}
	secretBuf := make([]byte, keySecretBytes)
	if _, err := rand.Read(secretBuf); err != nil {
		return "", "", "", fmt.Errorf("auth: read key secret: %w", err)
	}

	prefix = hex.EncodeToString(prefixBuf)
	plain = APIKeyPrefix + "_" + prefix + "_" + base64.RawURLEncoding.EncodeToString(secretBuf)
	return plain, prefix, HashAPIKey(plain), nil
}

// HashAPIKey is what is compared against the stored digest.
func HashAPIKey(plain string) string { return HashToken(plain) }

// ParseAPIKey reports whether this credential is shaped like a SIRIUS key, and
// returns its public prefix.
//
// It is a shape check, not an authentication: it exists so the middleware can
// route a credential to the key store rather than the session store, and so a
// malformed value is rejected before it costs a query.
func ParseAPIKey(s string) (prefix string, ok bool) {
	// SplitN, not Split: the secret is base64url and routinely contains "_",
	// so a plain split would cut the key into more pieces than it has fields.
	parts := strings.SplitN(s, "_", 3)
	if len(parts) != 3 || (parts[0] != APIKeyPrefix && parts[0] != legacyAPIKeyPrefix) {
		return "", false
	}
	if len(parts[1]) != keyPrefixLength || len(parts[2]) < minSecretLength {
		return "", false
	}
	return parts[1], true
}

// ParseScopes turns stored strings into scopes, refusing an unknown one and
// refusing none at all: a key that grants nothing is a mistake, not a key.
func ParseScopes(raw []string) ([]Scope, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("auth: a key needs at least one scope")
	}
	scopes := make([]Scope, 0, len(raw))
	for _, s := range raw {
		scope := Scope(s)
		if _, ok := scopePermissions[scope]; !ok {
			return nil, fmt.Errorf("auth: unknown scope %q", s)
		}
		scopes = append(scopes, scope)
	}
	return scopes, nil
}

// ScopesGrant reports whether any of these scopes covers the permission.
// Scopes are a union; the holder's role is the other half of the check and is
// applied by Principal.Can.
func ScopesGrant(scopes []Scope, perm Permission) bool {
	for _, s := range scopes {
		if _, ok := scopePermissions[s][perm]; ok {
			return true
		}
	}
	return false
}

// Strings renders scopes for storage in the TEXT[] column.
func Strings(scopes []Scope) []string {
	out := make([]string, len(scopes))
	for i, s := range scopes {
		out[i] = string(s)
	}
	return out
}
