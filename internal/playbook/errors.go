package playbook

import "strings"

// What to do about one exception.
//
// The rules in rules.go read measurements and diagnose a service. These read one
// failure's type and message and say what kind of bug it is, because a code bug
// has no measurement to read: a ZeroDivisionError is the same at any latency.
//
// Advice is an id. The words are in the console's catalogues under `advice.<id>.`,
// in the reader's language, so that the steps can be written as a person would
// write them in that language rather than translated out of this file.

// Advice ids. Stable, because the console's catalogues are keyed by them.
const (
	AdviceCacheWrongType    = "cache_wrong_type"
	AdviceConnectionsFull   = "connections_full"
	AdviceDivisionByZero    = "division_by_zero"
	AdviceNullReference     = "null_reference"
	AdviceMissingKey        = "missing_key"
	AdviceTimeout           = "timeout"
	AdviceConnectionRefused = "connection_refused"
	AdviceDuplicateKey      = "duplicate_key"
	AdviceSchemaMismatch    = "schema_mismatch"
	AdviceDeadlock          = "deadlock"
	AdviceOutOfMemory       = "out_of_memory"
	AdviceAuthFailed        = "auth_failed"
	AdviceBadInput          = "bad_input"
	// AdviceRequestFailed is a connection that ended before an answer came,
	// reported by a client that names only that: Node's fetch says "fetch
	// failed" for a refused connection, a name that did not resolve, a TLS
	// error and a dropped socket alike, and keeps the reason in the error's
	// cause; httpx says "Server disconnected".
	AdviceRequestFailed = "request_failed"
	// AdviceErrorResponse is a span with no exception that recorded an HTTP
	// error status: the status is all the evidence there is, and it says the
	// failure was an answer, not a line of this code.
	AdviceErrorResponse = "error_response"
	// AdviceNoDetail is a span marked failed with nothing else: no exception,
	// no status message, no HTTP status.
	AdviceNoDetail = "no_detail"
	// AdviceLogged is an ERROR line no failed span accounts for, whose text no
	// rule names: the line is all there is, and often no trace to open.
	AdviceLogged  = "logged"
	AdviceUnknown = "unknown"
)

// adviceRules are tried in order, so the specific come before the general: a
// "connection timed out" is a timeout, and "too many connections" is not a
// refused connection however it was refused.
var adviceRules = []struct {
	id    string
	needs []string
}{
	{AdviceCacheWrongType, []string{"wrongtype"}},
	{AdviceConnectionsFull, []string{"too many clients", "too many connections", "remaining connection slots", "connection pool", "pool exhausted", "unable to acquire"}},
	{AdviceDeadlock, []string{"deadlock"}},
	{AdviceDuplicateKey, []string{"duplicate key", "unique constraint", "uniqueviolation", "foreign key"}},
	{AdviceSchemaMismatch, []string{"undefinedcolumn", "undefinedtable", "no such column", "no such table", "unknown column"}},
	{AdviceDivisionByZero, []string{"zerodivisionerror", "division by zero", "divide by zero", "/ by zero"}},
	{AdviceNullReference, []string{"nullpointerexception", "nullreferenceexception", "nil pointer", "nil dereference", "'nonetype'", "cannot read propert", "of undefined", "of null"}},
	{AdviceOutOfMemory, []string{"outofmemory", "memoryerror", "out of memory", "oomkilled"}},
	{AdviceAuthFailed, []string{"authentication failed", "password authentication", "sasl", "unauthorized", "permission denied", "access denied", "invalid token"}},
	{AdviceTimeout, []string{"timeout", "timed out", "deadline exceeded", "deadlineexceeded"}},
	{AdviceConnectionRefused, []string{"connection refused", "accepting tcp/ip connections", "econnrefused", "connection reset", "econnreset", "socket not connected", "enotconn", "no route to host", "name or service not known", "connectionerror", "connecterror", "broken pipe", "enotfound", "getaddrinfo", "eai_again", "name resolution", "nodename nor servname"}},
	{AdviceRequestFailed, []string{"fetch failed", "socket hang up", "other side closed", "server disconnected", "closed by peer"}},
	{AdviceMissingKey, []string{"keyerror", "indexerror", "index out of", "out of range", "nosuchelement", "stopiteration"}},
	// Not "typeerror": in JavaScript that is most often a bug in the code
	// ("is not a function"), and the specific TypeErrors are matched above.
	{AdviceBadInput, []string{"valueerror", "illegalargument", "invalid input", "jsondecodeerror", "numberformat"}},
}

// AdviceFor names what kind of bug an exception is.
func AdviceFor(exception, message string) string {
	text := strings.ToLower(exception + " " + message)
	for _, rule := range adviceRules {
		for _, needle := range rule.needs {
			if strings.Contains(text, needle) {
				return rule.id
			}
		}
	}
	return AdviceUnknown
}

// AdviceForSpan names what kind of failure a span recorded, from all the
// evidence it carries. A rule that matches the type or message wins. A span
// with no exception and no matching words is only as specific as what it
// recorded: an HTTP error status, or nothing at all. Calling either "an error
// in the code" would claim a line the telemetry never pointed at.
func AdviceForSpan(exception, message string, httpStatus int) string {
	if advice := AdviceFor(exception, message); advice != AdviceUnknown || exception != "" {
		return advice
	}
	switch {
	case httpStatus >= 400:
		return AdviceErrorResponse
	case strings.TrimSpace(message) == "":
		return AdviceNoDetail
	}
	return AdviceUnknown
}
