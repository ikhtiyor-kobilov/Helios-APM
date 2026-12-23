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
		// The PostgreSQL JDBC driver puts the address inside "Connection refused".
		{"org.postgresql.util.PSQLException", "Connection to shop-db:5432 refused. Check that the hostname and port are correct and that the postmaster is accepting TCP/IP connections.", AdviceConnectionRefused},
		// Both from production (edgeproof-bot, 2026-11).
		{"httpx.ConnectError", "[Errno -3] Temporary failure in name resolution", AdviceConnectionRefused},
		{"ENOTFOUND", "getaddrinfo ENOTFOUND api", AdviceConnectionRefused},
		// Prisma on production: the database connection dropped under it.
		{"", `prisma:error Error in PostgreSQL connection: Error { kind: Io, cause: Some(Os { code: 107, kind: NotConnected, message: "Socket not connected" }) }`, AdviceConnectionRefused},
		{"MyBusinessError", "the moon is not in the right phase", AdviceUnknown},
		// Node's fetch wraps every network failure in a TypeError (production,
		// billing-web 2026-11-27: the cause was ECONNREFUSED to api:4000).
		// Calling it bad input sent the reader to validate a value.
		{"TypeError", "fetch failed", AdviceRequestFailed},
		{"Error", "socket hang up", AdviceRequestFailed},
		{"SocketError", "other side closed", AdviceRequestFailed},
		// Production, edgeproof-bot and edgeproof-robot, 2026-11.
		{"httpx.RemoteProtocolError", "Server disconnected without sending a response.", AdviceRequestFailed},
		{"EOFError", "connection closed by peer", AdviceRequestFailed},
		// The stream may have been closed by this code: nothing says the
		// other side did it.
		{"EOFError", "stream has been closed", AdviceUnknown},
		// A TypeError says nothing more on its own: in JavaScript it is most
		// often a bug in the code, not a value from a request.
		{"TypeError", "items.map is not a function", AdviceUnknown},
		{"ValueError", "invalid literal for int() with base 10: 'abc'", AdviceBadInput},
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
