package causal

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// FuzzRedactValue: whatever surrounds it, a value written after a credential
// key never survives redaction. This is what stands between a span attribute
// like "connect: password=hunter2xyz" and an incident timeline, a Telegram
// message and a postmortem.
func FuzzRedactValue(f *testing.F) {
	f.Add("connect failed: ", "hunter2xyz", " retrying")
	f.Add("", "s3cr3tValue", "")
	f.Add("GET /login?", "Abcdef123456", "&next=/")
	f.Add("{\"msg\":\"", "tok_live_123456", "\"}")

	f.Fuzz(func(t *testing.T, before, secret, after string) {
		// A secret is a run of characters a value pattern stops at none of.
		if len(secret) < 8 || strings.ContainsAny(secret, "\"' \t\r\n,;&)}]=:") {
			t.Skip()
		}
		for _, key := range []string{"password", "token", "api_key", "secret"} {
			out := RedactValue(before + key + "=" + secret + after)
			if strings.Contains(out, secret) && !strings.Contains(before+after, secret) {
				t.Fatalf("%s=%q survived redaction: %q", key, secret, out)
			}
		}
	})
}

// FuzzNormalizeMessage: an issue's message shape is bounded, whatever the
// message, so a megabyte stack trace in an exception message cannot become a
// megabyte fingerprint row.
func FuzzNormalizeMessage(f *testing.F) {
	f.Add("order 8412 not found")
	f.Add("timeout after 30s calling 10.0.0.7:5432")
	f.Add(strings.Repeat("x", 10_000))
	f.Fuzz(func(t *testing.T, message string) {
		out := NormalizeMessage(message)
		if n := utf8.RuneCountInString(out); n > maxMessageRunes+1 {
			t.Fatalf("normalized to %d runes, over the %d bound", n, maxMessageRunes)
		}
	})
}

// FuzzRedactValueGuards: the guards in front of each pattern only skip work.
// Whatever the value, redacting with them gives what redacting without them
// gives (redactUnguarded, in redact_test.go).
func FuzzRedactValueGuards(f *testing.F) {
	f.Add("connect postgres://app:hunter2@db:5432/app")
	f.Add("Authorization: Bearer abcdef1234567890")
	f.Add("DB_PASSWORD=x AKIAIOSFODNN7EXAMPLE ada@example.com")
	f.Add("charge 4111 1111 1111 1111")
	f.Fuzz(func(t *testing.T, value string) {
		if got, want := RedactValue(value), redactUnguarded(value); got != want {
			t.Fatalf("RedactValue(%q)\n got %q\nwant %q", value, got, want)
		}
	})
}
