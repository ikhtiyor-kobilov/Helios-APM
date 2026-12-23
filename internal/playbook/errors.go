package playbook

import (
	"regexp"
	"strings"
)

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
	AdviceTLSFailed         = "tls_failed"
	AdviceDiskFull          = "disk_full"
	AdviceTooManyFiles      = "too_many_files"
	AdviceRateLimited       = "rate_limited"
	AdviceCircuitOpen       = "circuit_open"
	AdviceLockTimeout       = "lock_timeout"
	AdviceWriteConflict     = "write_conflict"
	AdviceReadOnlyStore     = "read_only_store"
	AdviceStackOverflow     = "stack_overflow"
	AdviceThreadsExhausted  = "threads_exhausted"
	AdviceConcurrentAccess  = "concurrent_access"
	AdviceMissingDependency = "missing_dependency"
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
// refused connection however it was refused. A needle that starts with ^ must
// begin a word (see mentions).
var adviceRules = []struct {
	id    string
	needs []string
}{
	{AdviceCacheWrongType, []string{"wrongtype"}},
	// Before anything a file or a module name could match by accident.
	{AdviceMissingDependency, []string{"modulenotfound", "no module named", "cannot find module", "noclassdeffound", "classnotfoundexception", "nosuchmethoderror", "could not load file or assembly", "error while loading shared libraries"}},
	{AdviceConnectionsFull, []string{"too many clients", "too many connections", "remaining connection slots", "connection pool", "pool exhausted", "unable to acquire", "connection is not available", "queuepool limit", "obtaining a connection from the pool"}},
	{AdviceDeadlock, []string{"deadlock"}},
	// Before the timeouts: what was waited for is a lock, and the other side is
	// not slow.
	{AdviceLockTimeout, []string{"lock wait timeout", "lock timeout", "could not obtain lock", "lock request time out", "database is locked", "resource busy and acquire with nowait"}},
	{AdviceWriteConflict, []string{"could not serialize access", "serializationfailure", "transactionretry", "writeconflict", "staleobjectstate", "optimisticlock", "dbupdateconcurrency"}},
	{AdviceReadOnlyStore, []string{"in a read-only transaction", "read only replica", "--read-only option", "notwritableprimary"}},
	{AdviceDuplicateKey, []string{"duplicate key", "duplicate entry", "unique constraint", "uniqueviolation", "foreign key"}},
	{AdviceDiskFull, []string{"no space left on device", "^enospc", "not enough space on the disk", "disk quota exceeded"}},
	{AdviceTooManyFiles, []string{"too many open files", "^emfile", "^enfile"}},
	{AdviceDivisionByZero, []string{"zerodivisionerror", "division by zero", "divide by zero", "/ by zero"}},
	{AdviceNullReference, []string{"nullpointerexception", "nullreferenceexception", "nil pointer", "nil dereference", "'nonetype'", "cannot read propert", "of undefined", "of null"}},
	// Before memory: the JVM reports a thread it could not start as an
	// OutOfMemoryError, and a larger heap makes that one worse.
	{AdviceThreadsExhausted, []string{"unable to create native thread", "unable to create new native thread", "can't start new thread", "rejectedexecution"}},
	{AdviceStackOverflow, []string{"stackoverflow", "maximum call stack size", "recursionerror", "maximum recursion depth", "stack level too deep", "goroutine stack exceeds"}},
	{AdviceOutOfMemory, []string{"outofmemory", "memoryerror", "out of memory", "oomkilled", "allowed memory size of"}},
	{AdviceConcurrentAccess, []string{"concurrent map", "concurrentmodification", "changed size during iteration", "collection was modified"}},
	{AdviceTLSFailed, []string{"x509:", "tls: ", "certificate verify failed", "certificate_verify_failed", "certificate has expired", "cert_has_expired", "verify the first certificate", "self-signed certificate", "self signed certificate", "ssl certificate problem", "sslhandshake", "sslpeerunverified", "pkix path", "remote certificate is invalid"}},
	{AdviceCircuitOpen, []string{"callnotpermitted", "brokencircuit", "breaker is open"}},
	{AdviceRateLimited, []string{"too many requests", "toomanyrequests", "rate limit", "ratelimit", "throttlingexception", "resource_exhausted: quota"}},
	{AdviceAuthFailed, []string{"authentication failed", "password authentication", "authentication required", "sasl", "unauthorized", "permission denied", "access denied", "invalid token"}},
	{AdviceTimeout, []string{"timeout", "timed out", "deadline exceeded", "deadlineexceeded"}},
	{AdviceConnectionRefused, []string{"connection refused", "accepting tcp/ip connections", "econnrefused", "connection reset", "econnreset", "socket not connected", "enotconn", "no route to host", "name or service not known", "no such host", "unknownhostexception", "failed to lookup address", "nxdomain", "connectionerror", "connecterror", "broken pipe", "^enotfound", "getaddrinfo", "eai_again", "name resolution", "nodename nor servname"}},
	{AdviceRequestFailed, []string{"fetch failed", "socket hang up", "other side closed", "server disconnected", "closed by peer"}},
	{AdviceMissingKey, []string{"keyerror", "indexerror", "index out of", "out of range", "nosuchelement", "stopiteration"}},
	{AdviceSchemaMismatch, []string{"undefinedcolumn", "undefinedtable", "no such column", "no such table", "unknown column"}},
	// Not "typeerror": in JavaScript that is most often a bug in the code
	// ("is not a function"), and the specific TypeErrors are matched above.
	{AdviceBadInput, []string{"valueerror", "illegalargument", "invalid input", "jsondecodeerror", "numberformat"}},
}

// missingRelation is a database saying a table or a column is not there. The
// name stands inside the sentence, so no fixed text matches it.
var missingRelation = regexp.MustCompile(`\b(?:relation|column|table) ["'][^"']+["'] (?:does not|doesn't) exist`)

// mentions reports whether text, in lower case, has the needle. One that
// starts with ^ must begin a word: "enotfound" is Node's code for a name that
// did not resolve, and also the middle of FileNotFoundException.
func mentions(text, needle string) bool {
	word, whole := strings.CutPrefix(needle, "^")
	if !whole {
		return strings.Contains(text, needle)
	}
	for from := 0; ; {
		at := strings.Index(text[from:], word)
		if at < 0 {
			return false
		}
		at += from
		if at == 0 || text[at-1] < 'a' || text[at-1] > 'z' {
			return true
		}
		from = at + len(word)
	}
}

// AdviceFor names what kind of bug an exception is.
func AdviceFor(exception, message string) string {
	text := strings.ToLower(exception + " " + message)
	for _, rule := range adviceRules {
		for _, needle := range rule.needs {
			if mentions(text, needle) {
				return rule.id
			}
		}
	}
	if missingRelation.MatchString(text) {
		return AdviceSchemaMismatch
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
