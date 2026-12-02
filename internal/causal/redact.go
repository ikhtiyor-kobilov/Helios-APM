// Package causal is the deterministic half of incident engineering: it turns
// telemetry into events, events into anomalies, anomalies into a causal graph,
// and the graph into a ranked, explainable root cause.
//
// Nothing here does I/O. Every exported function is a pure function of its
// arguments, which is what lets the ten failure scenarios in
// internal/investigate be tested without a database, and what lets a score be
// recomputed by hand from the evidence served beside it.
//
// There is no model, nothing is trained, and no threshold in this package was
// fitted. Every constant is a choice with a comment saying why.
package causal

import (
	"regexp"
	"strings"

	"github.com/helios-io/helios/internal/model"
)

// Redaction. It runs before an event is stored, scored, logged or rendered,
// and it is not reversible.
//
// The rule is that the *kind* of secret survives and the secret does not:
// "there was an Authorization header" is evidence during an incident, and its
// contents never are. A redacted field therefore reads `<redacted:jwt>` rather
// than disappearing, so nobody spends an outage wondering whether the header
// was absent or removed.

const redactedPrefix = "<redacted:"

func placeholder(kind string) string { return redactedPrefix + kind + ">" }

// sensitiveSubstrings match anywhere in a normalised key. These are words that
// do not appear in the name of anything worth keeping.
var sensitiveSubstrings = []string{
	"password", "passwd", "passphrase", "secret", "token", "apikey",
	"accesskey", "privatekey", "credential", "authorization", "cookie",
}

// sensitiveExact are whole keys only. "auth" as a substring would take
// `authenticated_user_count`, and "key" as one would take `key_count` and
// `partition_key`; as whole keys both are secrets.
var sensitiveExact = map[string]struct{}{
	"auth": {}, "key": {}, "pwd": {}, "jwt": {}, "bearer": {},
	"session": {}, "sessionid": {}, "csrf": {}, "xsrf": {},
	"signature": {}, "sig": {}, "salt": {},
}

// normalizeKey folds case and drops the separators that make `Api-Key`,
// `api_key` and `apiKey` three spellings of one thing.
func normalizeKey(key string) string {
	var b strings.Builder
	b.Grow(len(key))
	for _, r := range key {
		switch {
		case r == '-' || r == '_' || r == '.' || r == ' ':
			continue
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r + ('a' - 'A'))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// SensitiveKey reports whether a key names something whose value must never be
// stored.
func SensitiveKey(key string) bool {
	norm := normalizeKey(key)
	if norm == "" {
		return false
	}
	if _, ok := sensitiveExact[norm]; ok {
		return true
	}
	for _, word := range sensitiveSubstrings {
		if strings.Contains(norm, word) {
			return true
		}
	}
	return false
}

// The value patterns, in the order they are applied. Order is the design: a
// JWT is also a run of base64, and a bearer header contains one, so the most
// specific pattern must claim its text first.
//
// Each pattern carries a guard: a plain string test that every match must
// pass. A value that fails it cannot match, so the regular expression is not
// run. Log bodies go through here once per line, and without the guards
// redacting them cost more than decoding them.
var valuePatterns = []struct {
	may     func(value, lower string) bool
	pattern *regexp.Regexp
	with    string
}{
	// A PEM block, however much of it made it into one field.
	{hasAll("-----BEGIN"), regexp.MustCompile(`(?s)-----BEGIN[^-]*-----.*?-----END[^-]*-----`), placeholder("pem")},
	{hasAll("-----BEGIN"), regexp.MustCompile(`(?s)-----BEGIN[^-]*-----.*`), placeholder("pem")},
	// A JWT: three base64url segments, the first of which decodes to a JSON
	// header and therefore always begins `eyJ`.
	{hasAll("eyJ", "."), regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]*`), placeholder("jwt")},
	// An HTTP authorization value, whichever scheme.
	{lowerHasAny("bearer", "basic", "digest"), regexp.MustCompile(`(?i)\b(bearer|basic|digest)\s+[A-Za-z0-9._~+/=-]{8,}`), placeholder("bearer")},
	// Provider-shaped keys. They are worth their own placeholders because
	// knowing *which* credential leaked is the first question afterwards.
	{hasAll("AKIA"), regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`), placeholder("aws_key")},
	{hasAll("gh", "_"), regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{20,}\b`), placeholder("token")},
	{hasAll("xox", "-"), regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`), placeholder("token")},
	// A password in a connection string: postgresql://shop:hunter2@db:5432/shop.
	// The user and the host stay, because which database is the useful part.
	{hasAll("://", "@"), regexp.MustCompile(`\b([a-zA-Z][a-zA-Z0-9+.-]*://[^\s:/@"']+):[^\s/@"']+@`), "${1}:" + placeholder("password") + "@"},
	// `password=hunter2`, `token: abc`, `api-key=…`, in a log body or a query
	// string. The key is kept and the value goes. No word boundary before the
	// key: `DB_PASSWORD=…` and `x-api-key: …` are the common spellings, and an
	// underscore or a letter in front is still a credential.
	{assignment, regexp.MustCompile(`(?i)(password|passwd|pwd|passphrase|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|authorization|credential)s?\s*[=:]\s*"?[^"\s,;&)}\]]+"?`),
		"${1}=" + placeholder("value")},
}

// hasAll is a guard for text a pattern always contains, in its own case.
func hasAll(needles ...string) func(value, lower string) bool {
	return func(value, _ string) bool {
		for _, needle := range needles {
			if !strings.Contains(value, needle) {
				return false
			}
		}
		return true
	}
}

// lowerHasAny is a guard for a case-insensitive pattern: one of its words, in
// the lowered value.
func lowerHasAny(words ...string) func(value, lower string) bool {
	return func(_, lower string) bool {
		for _, word := range words {
			if strings.Contains(lower, word) {
				return true
			}
		}
		return false
	}
}

// assignmentWords are the stems of every key the assignment pattern names:
// "pass" for password, passwd and passphrase, "api" for every api-key spelling.
var assignmentWords = lowerHasAny("pass", "pwd", "secret", "token", "api", "access", "private", "authorization", "credential")

// assignment guards the key=value pattern: a separator and a key's stem.
func assignment(value, lower string) bool {
	return strings.ContainsAny(value, "=:") && assignmentWords(value, lower)
}

// A base64-ish run long enough, and mixed enough, to be a credential rather
// than an identifier. Trace and span ids are deliberately not matched: they are
// hex, they are exactly what an investigation needs, and losing them would
// break the one join this whole layer is built on.
var (
	longToken     = regexp.MustCompile(`\b[A-Za-z0-9+/]{40,}={0,2}\b`)
	hasUpper      = regexp.MustCompile(`[A-Z]`)
	hasLower      = regexp.MustCompile(`[a-z]`)
	hasDigit      = regexp.MustCompile(`[0-9]`)
	emailRe       = regexp.MustCompile(`\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b`)
	cardCandidate = regexp.MustCompile(`\b(?:\d[ -]?){12,18}\d\b`)
)

// RedactValue removes the secrets inside one value.
//
// It is applied to every value that survived the key check, because a secret
// pasted into a message body is the same secret it would have been in a header.
func RedactValue(value string) string {
	if value == "" {
		return value
	}
	out := value
	lower := strings.ToLower(out)
	for _, p := range valuePatterns {
		// The guard reads the value as it stands now: an earlier pattern may
		// have taken the text a later one would have matched.
		if !p.may(out, lower) {
			continue
		}
		if next := p.pattern.ReplaceAllString(out, p.with); next != out {
			out = next
			lower = strings.ToLower(out)
		}
	}

	if digits(out) >= 13 {
		out = redactCards(out)
	}
	if strings.Contains(out, "@") {
		out = emailRe.ReplaceAllString(out, placeholder("email"))
	}
	if longestTokenRun(out) >= 40 {
		out = redactLongTokens(out)
	}
	return out
}

// redactCards replaces the digit runs that pass the Luhn check.
func redactCards(out string) string {
	return cardCandidate.ReplaceAllStringFunc(out, func(match string) string {
		if luhn(match) {
			return placeholder("card")
		}
		// Not a card: an order id, a phone number, a sequence of counters. A
		// twelve-digit order id is exactly the kind of thing an investigation
		// needs, so it stays.
		return match
	})
}

// redactLongTokens replaces the long mixed runs that read as a credential.
func redactLongTokens(out string) string {
	return longToken.ReplaceAllStringFunc(out, func(match string) string {
		// Mixed case and digits, or it is far more likely to be a hash, a
		// hex id or a base64-encoded payload somebody will want to read.
		if hasUpper.MatchString(match) && hasLower.MatchString(match) && hasDigit.MatchString(match) {
			return placeholder("secret")
		}
		return match
	})
}

// digits counts the decimal digits in s: a card needs thirteen.
func digits(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			n++
		}
	}
	return n
}

// longestTokenRun is the longest run of the characters longToken matches.
func longestTokenRun(s string) int {
	best, run := 0, 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/' {
			run++
			if run > best {
				best = run
			}
		} else {
			run = 0
		}
	}
	return best
}

// Redact returns what may be stored for one key/value pair.
func Redact(key, value string) string {
	if SensitiveKey(key) {
		return placeholder("key")
	}
	return RedactValue(value)
}

// RedactMap redacts every entry, returning a new map.
//
// A new map rather than an edit in place: the caller's map may be the one the
// decoder built for a span that is also on its way to storage, and silently
// rewriting it would make redaction depend on which consumer ran first.
func RedactMap(attrs map[string]string) map[string]string {
	if len(attrs) == 0 {
		return nil
	}
	out := make(map[string]string, len(attrs))
	for k, v := range attrs {
		out[k] = Redact(k, v)
	}
	return out
}

// RedactText redacts a free-text body: a log line, a status message, a deploy
// title. It is RedactValue under a name that says what it is for.
func RedactText(text string) string { return RedactValue(text) }

// RedactEvent sanitises everything human-readable on an event, in place.
//
// The structural fields — service, endpoint, trace id, fingerprint — are left
// alone: they are identifiers this layer joins on, and an endpoint that looks
// like a secret is a routing bug rather than a leak.
func RedactEvent(e *model.SignalEvent) {
	e.Message = RedactText(e.Message)
	e.Attributes = RedactMap(e.Attributes)
}

// luhn reports whether a digit run passes the check digit every payment card
// carries. It is what separates a card number from an order id of the same
// length, and it is why an order id survives redaction.
func luhn(s string) bool {
	var sum, digits int
	double := false
	for i := len(s) - 1; i >= 0; i-- {
		c := s[i]
		if c == ' ' || c == '-' {
			continue
		}
		if c < '0' || c > '9' {
			return false
		}
		d := int(c - '0')
		if double {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum += d
		digits++
		double = !double
	}
	// Below thirteen digits the check is coincidence as often as it is a card.
	return digits >= 13 && sum%10 == 0
}
