package otlp

import (
	logsv1 "go.opentelemetry.io/proto/otlp/logs/v1"

	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/logs"
	"github.com/helios-io/helios/internal/model"
)

// DecodeLogs flattens OTLP resource logs into domain log records.
//
// It mirrors Decode for spans: the same resource fields, the same "drop the
// broken record, keep the batch" rule, and the same flattening into one type
// that the pipeline and the writer both use.
func DecodeLogs(resourceLogs []*logsv1.ResourceLogs) []model.LogRecord {
	var out []model.LogRecord

	for _, rl := range resourceLogs {
		if rl == nil {
			continue
		}

		res := decodeResource(rl.GetResource().GetAttributes())

		for _, sl := range rl.ScopeLogs {
			if sl == nil {
				continue
			}
			scopeName, scopeVersion := "", ""
			if sl.Scope != nil {
				scopeName, scopeVersion = sl.Scope.Name, sl.Scope.Version
			}

			for _, lr := range sl.LogRecords {
				record, ok := decodeLogRecord(lr, res, scopeName, scopeVersion)
				if !ok {
					continue
				}
				out = append(out, record)
			}
		}
	}

	return out
}

func decodeLogRecord(
	lr *logsv1.LogRecord,
	res resource,
	scopeName, scopeVersion string,
) (model.LogRecord, bool) {
	if lr == nil {
		return model.LogRecord{}, false
	}

	body := attributeValue(lr.Body)
	// An event (OTLP's event_name) is a record whose meaning is its name and
	// attributes — the PostgreSQL receiver's query samples have no body at
	// all. The name stands in for a missing body so the line still reads as
	// something in the log view, and is kept as event.name to be selected on.
	if body == "" && lr.EventName != "" {
		body = lr.EventName
	}
	// A log line is where a failed driver prints its connection string and a
	// client the header it sent. Redacted here, as span attributes are, so no
	// store, page or pattern ever holds the secret; the rest of the line is
	// kept as the service wrote it.
	body = causal.RedactText(body)

	record := model.LogRecord{
		Timestamp:         unixNano(lr.TimeUnixNano),
		ObservedTimestamp: unixNano(lr.ObservedTimeUnixNano),
		TraceFlags:        uint8(lr.Flags),

		SeverityNumber: model.Severity(lr.SeverityNumber),
		SeverityText:   lr.SeverityText,

		ServiceName:       res.serviceName,
		ServiceVersion:    res.serviceVersion,
		ServiceInstanceID: res.instanceID,
		DeploymentEnv:     res.environment,

		ScopeName:    scopeName,
		ScopeVersion: scopeVersion,

		Body:            body,
		PatternTemplate: logs.Pattern(body),

		ResourceAttributes: res.attributes,
	}

	// Identifiers are optional on a log record — a line emitted outside any
	// span has none — but a partial one is corruption, and correlating on it
	// would join unrelated traces.
	if len(lr.TraceId) == 16 {
		copy(record.TraceID[:], lr.TraceId)
	}
	if len(lr.SpanId) == 8 {
		copy(record.SpanID[:], lr.SpanId)
	}

	record.Attributes = make(map[string]string, len(lr.Attributes)+1)
	for _, kv := range lr.Attributes {
		if kv == nil {
			continue
		}
		record.Attributes[kv.Key] = storedValue(kv.Key, kv.Value)
	}
	if lr.EventName != "" {
		record.Attributes[model.EventNameAttribute] = lr.EventName
	}

	// An SDK that sends only a level name (Python's logging bridge does) leaves
	// the number unset; deriving it here keeps severity filters working for
	// those emitters instead of showing every line as "unspecified".
	if record.SeverityNumber == model.SeverityUnspecified && record.SeverityText != "" {
		if severity, ok := severityFromText(record.SeverityText); ok {
			record.SeverityNumber = severity
		}
	}

	return record, true
}

// severityTexts maps the level names emitters actually send to OTLP numbers.
// The list is deliberately short: anything not here keeps severity unspecified
// rather than being guessed into the wrong band.
var severityTexts = map[string]model.Severity{
	"trace":    model.SeverityTrace,
	"debug":    model.SeverityDebug,
	"info":     model.SeverityInfo,
	"notice":   model.SeverityInfo,
	"warn":     model.SeverityWarn,
	"warning":  model.SeverityWarn,
	"error":    model.SeverityError,
	"err":      model.SeverityError,
	"severe":   model.SeverityError,
	"critical": model.SeverityFatal,
	"crit":     model.SeverityFatal,
	"fatal":    model.SeverityFatal,
	"panic":    model.SeverityFatal,
	"alert":    model.SeverityFatal,
	"emerg":    model.SeverityFatal,
}

func severityFromText(text string) (model.Severity, bool) {
	severity, ok := severityTexts[lowerASCII(text)]
	return severity, ok
}

// lowerASCII avoids strings.ToLower's Unicode path on a value that is compared
// against an ASCII table anyway; this runs once per log line.
func lowerASCII(s string) string {
	buf := []byte(s)
	for i, b := range buf {
		if b >= 'A' && b <= 'Z' {
			buf[i] = b + ('a' - 'A')
		}
	}
	return string(buf)
}
