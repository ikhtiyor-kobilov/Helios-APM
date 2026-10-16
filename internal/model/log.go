package model

import "time"

// Severity mirrors OTLP SeverityNumber. The numeric values are the OTLP ones
// and they are stored as-is, so a change here is a schema change.
//
// OTLP defines twenty-four numbers in six bands: each band has four steps
// (INFO, INFO2, INFO3, INFO4) so an emitter can keep its own gradations. HELIOS
// stores the number and filters on the band, because nobody has ever asked to
// see "warn3 and above".
type Severity uint8

const (
	SeverityUnspecified Severity = 0
	SeverityTrace       Severity = 1
	SeverityDebug       Severity = 5
	SeverityInfo        Severity = 9
	SeverityWarn        Severity = 13
	SeverityError       Severity = 17
	SeverityFatal       Severity = 21
)

// severityBands maps the first number of each band to its name, highest first
// so a linear scan finds the band a number falls into.
var severityBands = []struct {
	first Severity
	name  string
}{
	{SeverityFatal, "fatal"},
	{SeverityError, "error"},
	{SeverityWarn, "warn"},
	{SeverityInfo, "info"},
	{SeverityDebug, "debug"},
	{SeverityTrace, "trace"},
}

// Level returns the band name a severity number falls into.
//
// Numbers above the last defined band (25 and up, which OTLP leaves open) count
// as fatal: an emitter that invents a level above FATAL4 means "worse than
// fatal", and rendering that as "unspecified" would hide the worst line in the
// log.
func (s Severity) Level() string {
	if s == SeverityUnspecified {
		return "unspecified"
	}
	for _, band := range severityBands {
		if s >= band.first {
			return band.name
		}
	}
	return "unspecified"
}

// SeverityFromLevel resolves a band name to its first number, which is what a
// "warn and above" filter compares against.
func SeverityFromLevel(name string) (Severity, bool) {
	for _, band := range severityBands {
		if band.name == name {
			return band.first, true
		}
	}
	return SeverityUnspecified, false
}

// IsError reports whether the record is at error level or worse. This is the
// definition the log stream, the pattern list and the correlation panel all
// use, so it lives here rather than being re-derived per query.
func (s Severity) IsError() bool { return s >= SeverityError }

// LogRecord is one log line, flattened from OTLP.
//
// It carries the same resource fields as Span on purpose: a log and a span from
// the same process must agree on which service emitted them, or the correlation
// that makes logs worth storing next to traces cannot be made.
// EventNameAttribute carries an OTLP event's name on its log record, as the
// semantic conventions spelled it before the field existed.
const EventNameAttribute = "event.name"

type LogRecord struct {
	Timestamp time.Time
	// ObservedTimestamp is when the collector saw the line. Kept because an
	// application clock that is minutes off is common, and it is the only way
	// to tell a late arrival from a mis-stamped one.
	ObservedTimestamp time.Time

	TraceID    TraceID
	SpanID     SpanID
	TraceFlags uint8

	SeverityNumber Severity
	SeverityText   string

	ServiceName       string
	ServiceVersion    string
	ServiceInstanceID string
	DeploymentEnv     string

	ScopeName    string
	ScopeVersion string

	Body string
	// PatternTemplate is Body with its variable parts replaced, computed at
	// ingest by the logs package. Computing it here rather than at query time is
	// what lets a million lines collapse into their twenty shapes without
	// reading a million bodies.
	PatternTemplate string

	Attributes         map[string]string
	ResourceAttributes map[string]string
}

// HasTrace reports whether the line can be correlated with a trace.
func (l *LogRecord) HasTrace() bool { return !l.TraceID.IsZero() }

// IsError reports whether the line is at error level or worse.
func (l *LogRecord) IsError() bool { return l.SeverityNumber.IsError() }

// EffectiveTimestamp is the time to store and sort by.
//
// OTLP allows an emitter to omit the event time and send only the observed
// time; a record with neither would land in 1970 and poison every partition it
// touches, so the caller's fallback is applied last.
func (l *LogRecord) EffectiveTimestamp(fallback time.Time) time.Time {
	switch {
	case !l.Timestamp.IsZero():
		return l.Timestamp
	case !l.ObservedTimestamp.IsZero():
		return l.ObservedTimestamp
	default:
		return fallback
	}
}
