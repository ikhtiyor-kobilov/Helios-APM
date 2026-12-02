package causal

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func TestSensitiveKey(t *testing.T) {
	sensitive := []string{
		"authorization", "Authorization", "proxy-authorization",
		"password", "user.password", "db_passwd", "passphrase",
		"api_key", "Api-Key", "apiKey", "x-api-key",
		"aws_access_key", "private_key", "client_secret", "SECRET",
		"cookie", "Set-Cookie", "session", "sessionId", "csrf", "jwt",
		"token", "refresh_token", "credentials", "signature", "key",
	}
	for _, key := range sensitive {
		if !SensitiveKey(key) {
			t.Errorf("SensitiveKey(%q) = false, want true", key)
		}
	}

	// The ones a substring rule would take by accident. Every one of these is
	// a field an investigation actually reads.
	safe := []string{
		"service.name", "http.route", "db.statement", "trace_id",
		"authenticated_user_count", "key_count", "partition_key_range",
		"session_duration_ms", "signature_algorithm_supported", "",
	}
	for _, key := range safe {
		if SensitiveKey(key) {
			t.Errorf("SensitiveKey(%q) = true, want false", key)
		}
	}
}

func TestRedactValuePatterns(t *testing.T) {
	cases := []struct {
		name  string
		value string
		want  string
	}{
		{
			name:  "jwt",
			value: "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.dBjftJeZ4CVPmB92K27uhbUJU1p1r_wW1gFWFOEjXk",
			want:  "<redacted:jwt>",
		},
		{
			name:  "bearer header",
			value: "Bearer abcdef1234567890",
			want:  "<redacted:bearer>",
		},
		{
			name:  "aws access key",
			value: "AKIAIOSFODNN7EXAMPLE",
			want:  "<redacted:aws_key>",
		},
		{
			name:  "github token",
			value: "ghp_16CharactersXXXXXXXXXXXXXXXXXXXXXX",
			want:  "<redacted:token>",
		},
		{
			name:  "inline assignment",
			value: "connect failed password=hunter2 host=db-1",
			want:  "password=<redacted:value>",
		},
		{
			name:  "email",
			value: "no route for ada@example.com",
			want:  "<redacted:email>",
		},
		{
			name:  "card number",
			value: "charge declined for 4111 1111 1111 1111",
			want:  "<redacted:card>",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactValue(tc.value)
			if !strings.Contains(got, tc.want) {
				t.Fatalf("RedactValue(%q) = %q, want it to contain %q", tc.value, got, tc.want)
			}
			if strings.Contains(got, "hunter2") {
				t.Fatalf("the secret survived: %q", got)
			}
		})
	}
}

// The identifiers this whole layer joins on must survive redaction. A trace id
// is 32 hex characters and a span id is 16; a rule that took long tokens
// without checking their alphabet would eat both.
func TestRedactValueKeepsIdentifiers(t *testing.T) {
	keep := []string{
		"4bf92f3577b34da6a3ce929d0e0e4736",
		"00f067aa0ba902b7",
		"GET /orders/{id}",
		"SELECT * FROM orders WHERE tenant_id = ?",
		"order 4111111111111112 not found", // fails Luhn: an order id, not a card
		"deadbeefdeadbeefdeadbeefdeadbeef",
	}
	for _, value := range keep {
		if got := RedactValue(value); got != value {
			t.Errorf("RedactValue(%q) = %q, want it unchanged", value, got)
		}
	}
}

func TestRedactMapAndEvent(t *testing.T) {
	attrs := map[string]string{
		"http.route":    "/checkout",
		"authorization": "Bearer abcdef1234567890",
		"db.statement":  "SELECT 1",
	}
	got := RedactMap(attrs)
	if got["http.route"] != "/checkout" || got["db.statement"] != "SELECT 1" {
		t.Fatalf("a safe attribute was changed: %#v", got)
	}
	if got["authorization"] != "<redacted:key>" {
		t.Fatalf("authorization = %q, want <redacted:key>", got["authorization"])
	}
	// The caller's map must not be rewritten underneath it: the same map is on
	// its way to the span store.
	if attrs["authorization"] == "<redacted:key>" {
		t.Fatal("RedactMap edited the caller's map in place")
	}

	event := model.SignalEvent{
		Message:    "login failed for ada@example.com token=abc123",
		Attributes: map[string]string{"password": "hunter2"},
	}
	RedactEvent(&event)
	if strings.Contains(event.Message, "ada@example.com") || strings.Contains(event.Message, "abc123") {
		t.Fatalf("message not redacted: %q", event.Message)
	}
	if event.Attributes["password"] != "<redacted:key>" {
		t.Fatalf("attributes not redacted: %#v", event.Attributes)
	}
}

func TestRedactMapOfNothing(t *testing.T) {
	if got := RedactMap(nil); got != nil {
		t.Fatalf("RedactMap(nil) = %#v, want nil", got)
	}
}

func TestLuhn(t *testing.T) {
	valid := []string{"4111111111111111", "4111 1111 1111 1111", "5500-0000-0000-0004"}
	for _, s := range valid {
		if !luhn(s) {
			t.Errorf("luhn(%q) = false, want true", s)
		}
	}
	invalid := []string{"4111111111111112", "123456789012", "not-a-number"}
	for _, s := range invalid {
		if luhn(s) {
			t.Errorf("luhn(%q) = true, want false", s)
		}
	}
}

// Found by FuzzRedactValue: the key pattern demanded a word boundary, so an
// environment-style key with a prefix kept its value.
func TestRedactValue_PrefixedCredentialKeys(t *testing.T) {
	for _, in := range []string{"DB_PASSWORD=hunter2xyz", "export AWS_SECRET=hunter2xyz", "0password=hunter2xyz", "x_api_key: hunter2xyz"} {
		if out := RedactValue(in); strings.Contains(out, "hunter2xyz") {
			t.Errorf("RedactValue(%q) = %q, the value survived", in, out)
		}
	}
}

// redactUnguarded is RedactValue as it was before the guards: every pattern on
// every value. The guards are a speed-up only, so the two must agree.
func redactUnguarded(value string) string {
	if value == "" {
		return value
	}
	out := value
	for _, p := range valuePatterns {
		out = p.pattern.ReplaceAllString(out, p.with)
	}
	out = redactCards(out)
	out = emailRe.ReplaceAllString(out, placeholder("email"))
	return redactLongTokens(out)
}

func TestRedactValue_GuardsChangeNothing(t *testing.T) {
	values := []string{
		"",
		"order 8812 failed after 250ms",
		"connect postgres://shop:hunter2@db:5432/shop failed",
		"mysql://root:pa55@10.0.0.4/app and redis://:s3cret@cache:6379",
		"DB_PASSWORD=hunter2 PGPASSWD: x Passphrase = \"long one\"",
		"X-Api-Key: abc123 access_key=AKIAIOSFODNN7EXAMPLE private-key=zzz",
		"Authorization: Bearer abcdef1234567890 then BASIC dXNlcjpwYXNz",
		"digest   0123456789abcdef and a basic idea",
		"token=eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.dBjftJeZ4CVPmB92K27uhbUJU1p1r_wW1gFWFOEjXk",
		"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.dBjftJeZ4CVPmB92K27uhbUJU1p1r_wW1gFWFOEjXk",
		"ghp_16CharactersXXXXXXXXXXXXXXXXXXXXXX xoxb-1234567890-abc",
		"-----BEGIN RSA PRIVATE KEY-----\nMIIE\n-----END RSA PRIVATE KEY----- tail",
		"-----BEGIN CERTIFICATE----- truncated",
		"charge declined for 4111 1111 1111 1111 order 4111111111111112",
		"mail ada@example.com about user@host failed",
		"blob QWxhZGRpbjpvcGVuIHNlc2FtZQ9xYzQ5ZmFkZTk4ZWQxMjM0NTY3ODkwYWJj end",
		"hash 4bf92f3577b34da6a3ce929d0e0e47364bf92f3577b34da6a3ce929d0e0e4736",
		"2026-12-02T06:48:29Z INFO order=8812 user=4410 status=paid",
		"prisma:error Error in PostgreSQL connection: Error { kind: Io }",
		"KELVIN Key: x and İ token: y",
	}
	for _, value := range values {
		if got, want := RedactValue(value), redactUnguarded(value); got != want {
			t.Errorf("RedactValue(%q)\n got %q\nwant %q", value, got, want)
		}
	}
}

func BenchmarkRedactValue(b *testing.B) {
	lines := []string{
		"GET /api/orders/8812 200 12ms",
		"2026-12-02T06:48:29Z INFO order=8812 user=4410 status=paid amount=129.90",
		"prisma:error Error in PostgreSQL connection: Error { kind: Io, cause: Some(Os { code: 111 }) }",
		"cache miss for key orders:8812, loading from database",
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		RedactValue(lines[i%len(lines)])
	}
}
