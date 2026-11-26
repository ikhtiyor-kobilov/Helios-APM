package playbook

import "testing"

func TestAdviceForRealExceptions(t *testing.T) {
	cases := []struct{ exception, message, want string }{
		{"redis.exceptions.ResponseError", "WRONGTYPE Operation against a key holding the wrong kind of value", AdviceCacheWrongType},
		{"psycopg.OperationalError", `connection failed: FATAL: sorry, too many clients already`, AdviceConnectionsFull},
		{"ZeroDivisionError", "float division by zero", AdviceDivisionByZero},
		{"requests.exceptions.ReadTimeout", "HTTPConnectionPool(host='payments', port=7000): Read timed out.", AdviceTimeout},
		{"java.lang.NullPointerException", "", AdviceNullReference},
		{"TypeError", "Cannot read properties of undefined (reading 'id')", AdviceNullReference},
		{"KeyError", "'FREE'", AdviceMissingKey},
		{"psycopg.errors.DeadlockDetected", "deadlock detected", AdviceDeadlock},
		{"psycopg.errors.UniqueViolation", "duplicate key value violates unique constraint", AdviceDuplicateKey},
		{"KafkaError", "SASL authentication failed", AdviceAuthFailed},
		{"", "connect ECONNREFUSED 10.0.0.1:5432", AdviceConnectionRefused},
		// Both from production (edgeproof-bot, 2026-11).
		{"httpx.ConnectError", "[Errno -3] Temporary failure in name resolution", AdviceConnectionRefused},
		{"ENOTFOUND", "getaddrinfo ENOTFOUND api", AdviceConnectionRefused},
		{"MyBusinessError", "the moon is not in the right phase", AdviceUnknown},
	}
	for _, c := range cases {
		if got := AdviceFor(c.exception, c.message); got != c.want {
			t.Errorf("%s %q = %s, want %s", c.exception, c.message, got, c.want)
		}
	}
}

// Spans as they arrived on production: a client that recorded only the 503 it
// got back, a server marked failed with nothing else, and a Node fetch that
// could not resolve its host.
func TestAdviceForSpanSaysOnlyWhatTheSpanRecorded(t *testing.T) {
	cases := []struct {
		name, exception, message string
		status                   int
		want                     string
	}{
		{"status only", "", "", 503, AdviceErrorResponse},
		{"nothing at all", "", "", 0, AdviceNoDetail},
		{"a 2xx is not evidence of a failure", "", "", 200, AdviceNoDetail},
		{"words beat the status", "", "upstream request timeout", 504, AdviceTimeout},
		{"a status message with no rule", "", "something odd", 0, AdviceUnknown},
		{"an exception keeps its own advice", "MyBusinessError", "", 503, AdviceUnknown},
		{"DNS failure", "ENOTFOUND", "getaddrinfo ENOTFOUND api", 0, AdviceConnectionRefused},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := AdviceForSpan(c.exception, c.message, c.status); got != c.want {
				t.Errorf("AdviceForSpan(%q, %q, %d) = %s, want %s", c.exception, c.message, c.status, got, c.want)
			}
		})
	}
}
