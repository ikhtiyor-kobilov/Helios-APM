package causal

import (
	"strings"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Classification: which of the derived event types a span or a log line is.
//
// The spec's vocabulary has thirteen types and only five of them are stored:
// the other eight are judgements. This is where those judgements are made, in
// one place, so that "what counts as a timeout" has exactly one answer and a
// rule written against it cannot be quietly wrong in the second call site.
//
// The keyword tables are English, and that is a real limitation rather than an
// oversight: an error message in another language falls through to the generic
// error type, which is still correct and merely less specific. The structural
// signals — the span kind, the connection type, the HTTP status, the duration
// — carry the classification on their own for everything that matters most,
// and none of them is language-dependent.

// SpanFacts is what a classification is made from. It is the subset of a span
// the rules read, so a caller assembling one from a query row does not have to
// hydrate a whole span.
type SpanFacts struct {
	Service       string
	Environment   string
	Operation     string
	Route         string
	Kind          model.Kind
	IsError       bool
	StatusMessage string
	Exception     string

	Dependency      string
	DBSystem        string
	MessagingSystem string
	CacheSystem     string

	HTTPStatus uint16
	DurationNS uint64
	// SlowThresholdNS is the duration above which a dependency call counts as
	// slow. It is the caller's timeout budget rather than a constant here: a
	// batch job's slow and an API's slow differ by three orders of magnitude.
	SlowThresholdNS uint64
}

// Keyword tables. Order within each does not matter; the order the tables are
// consulted in does, and it is the order of Classify's cases.
var (
	// The one vocabulary, shared with the service graph and the SQL that
	// counts timeouts. Two definitions is how a dashboard and an incident page
	// come to disagree about the same window.
	timeoutWords = model.TimeoutWords
	refusedWords = []string{
		"connection refused", "econnrefused", "connection reset", "econnreset",
		"no route to host", "broken pipe", "network is unreachable",
		"connection closed", "no healthy upstream", "eof",
	}
	poolWords = []string{
		"pool exhausted", "connection pool", "too many connections",
		"too many clients", "unable to acquire", "acquire connection",
		"pool timeout", "max connections", "no available connection",
	}
	lagWords = []string{
		"consumer lag", "rebalanc", "offset commit", "queue full", "backpressure",
	}
	// cacheSystems are the db.system values that are caches rather than
	// databases. The distinction matters because a cache outage degrades and a
	// database outage stops.
	cacheSystems = map[string]bool{
		"redis": true, "memcached": true, "hazelcast": true, "aerospike": true,
	}
)

func containsAny(haystack string, words []string) bool {
	if haystack == "" {
		return false
	}
	lower := strings.ToLower(haystack)
	for _, word := range words {
		if strings.Contains(lower, word) {
			return true
		}
	}
	return false
}

// Classify names the event type a span represents.
//
// The cases are ordered most specific first. A pool exhaustion is also a
// dependency failure and a timeout is also an error; reporting the general
// case when the specific one is knowable would lose the playbook that goes
// with it.
func Classify(f SpanFacts) model.EventType {
	text := f.StatusMessage + " " + f.Exception

	switch {
	case containsAny(text, poolWords):
		// The most specific and the most actionable: it names a resource that
		// ran out rather than a call that failed.
		return model.EventPoolExhaustion

	case f.IsError && isCache(f):
		return model.EventCacheFailure

	case containsAny(text, lagWords), f.MessagingSystem != "" && f.IsError:
		return model.EventQueueLag

	case containsAny(text, timeoutWords), f.HTTPStatus == 504:
		return model.EventTimeout

	case containsAny(text, refusedWords), f.HTTPStatus == 502, f.HTTPStatus == 503:
		// A refused connection and a 502 are the same fact from two sides: the
		// dependency did not answer at all.
		return model.EventDependencyFailure

	case f.DBSystem != "" && f.SlowThresholdNS > 0 && f.DurationNS >= f.SlowThresholdNS:
		return model.EventDBSlowQuery

	case f.IsError && isOutbound(f.Kind):
		// A failing outbound call with nothing more specific said about it.
		return model.EventDependencyFailure

	case f.IsError:
		return model.EventError

	case f.SlowThresholdNS > 0 && f.DurationNS >= f.SlowThresholdNS && f.Dependency != "":
		// Not an error, but slow enough to be why its caller was slow.
		return model.EventDependencyFailure

	case f.Kind == model.KindServer:
		return model.EventRequest

	default:
		return model.EventSpan
	}
}

func isCache(f SpanFacts) bool {
	if f.CacheSystem != "" {
		return true
	}
	return cacheSystems[strings.ToLower(f.DBSystem)]
}

func isOutbound(kind model.Kind) bool {
	return kind == model.KindClient || kind == model.KindProducer
}

// ConnectionTypeOf names the kind of edge a span sits on, in the vocabulary
// the service graph already uses. It is here rather than on model.Span because
// a query row is not a span and both need the same answer.
func ConnectionTypeOf(f SpanFacts) string {
	switch {
	case isCache(f):
		return "cache"
	case f.DBSystem != "":
		return "db"
	case f.MessagingSystem != "":
		return "messaging"
	case f.HTTPStatus > 0 || f.Route != "":
		return "http"
	default:
		return ""
	}
}

// EventOf projects one span row into the common vocabulary, redacted.
//
// It is the single place a span becomes a SignalEvent, so the identifier, the
// classification and the redaction cannot be applied inconsistently by two
// callers.
func EventOf(at time.Time, f SpanFacts, traceID, spanID, parentSpanID, message string, attrs map[string]string) model.SignalEvent {
	event := model.SignalEvent{
		Timestamp:    at.UTC(),
		Type:         Classify(f),
		TraceID:      traceID,
		SpanID:       spanID,
		ParentSpanID: parentSpanID,
		Service:      f.Service,
		Environment:  f.Environment,
		Endpoint:     endpointOf(f),
		Dependency:   f.Dependency,
		DurationNS:   f.DurationNS,
		HTTPStatus:   f.HTTPStatus,
		Message:      message,
		Attributes:   attrs,
	}
	// The system that was called travels with the event under its OTLP name.
	// A dependency called "orders" is a Postgres to one team and a MySQL to
	// another, and the playbook that generates a diagnostic command has no
	// other way to learn which.
	event.Attributes = withSystem(event.Attributes, "db.system", f.DBSystem)
	event.Attributes = withSystem(event.Attributes, "messaging.system", f.MessagingSystem)
	if f.IsError {
		event.Status = model.StatusError.String()
		// A failure is severe on its own; an anomaly has to earn it. This is
		// the level Confirm treats as corroborated, which is why an error can
		// be a first bad event and a lone detector cannot.
		event.Severity = model.SeverityHigh
	}
	RedactEvent(&event)
	return event.DeriveID()
}

// withSystem records a semantic-convention attribute without disturbing the
// caller's map when there is nothing to record.
func withSystem(attrs map[string]string, key, value string) map[string]string {
	if value == "" {
		return attrs
	}
	if attrs == nil {
		attrs = map[string]string{}
	}
	attrs[key] = value
	return attrs
}

// endpointOf is the route template, never a filled-in path: a path with an id
// in it is a new endpoint on every request.
func endpointOf(f SpanFacts) string {
	if f.Route != "" {
		return f.Route
	}
	return f.Operation
}
