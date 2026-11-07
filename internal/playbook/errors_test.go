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
		{"MyBusinessError", "the moon is not in the right phase", AdviceUnknown},
	}
	for _, c := range cases {
		if got := AdviceFor(c.exception, c.message); got != c.want {
			t.Errorf("%s %q = %s, want %s", c.exception, c.message, got, c.want)
		}
	}
}
