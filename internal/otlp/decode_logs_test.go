package otlp

import (
	"strings"
	"testing"

	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	logsv1 "go.opentelemetry.io/proto/otlp/logs/v1"
	resourcev1 "go.opentelemetry.io/proto/otlp/resource/v1"

	"github.com/helios-io/helios/internal/model"
)

func stringValue(s string) *commonv1.AnyValue {
	return &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: s}}
}

func resourceLogs(records ...*logsv1.LogRecord) []*logsv1.ResourceLogs {
	return []*logsv1.ResourceLogs{{
		Resource: &resourcev1.Resource{Attributes: []*commonv1.KeyValue{
			{Key: "service.name", Value: stringValue("checkout")},
			{Key: "deployment.environment", Value: stringValue("prod")},
		}},
		ScopeLogs: []*logsv1.ScopeLogs{{
			Scope:      &commonv1.InstrumentationScope{Name: "app/logger", Version: "1.0"},
			LogRecords: records,
		}},
	}}
}

func TestDecodeLogs(t *testing.T) {
	traceID := make([]byte, 16)
	traceID[0] = 0xAA
	spanID := make([]byte, 8)
	spanID[0] = 0xBB

	records := DecodeLogs(resourceLogs(&logsv1.LogRecord{
		TimeUnixNano:         uint64(1_700_000_000_000_000_000),
		ObservedTimeUnixNano: uint64(1_700_000_000_500_000_000),
		SeverityNumber:       logsv1.SeverityNumber_SEVERITY_NUMBER_ERROR,
		SeverityText:         "ERROR",
		Body:                 stringValue("order 8812 failed after 250ms"),
		TraceId:              traceID,
		SpanId:               spanID,
		Attributes: []*commonv1.KeyValue{
			{Key: "order.id", Value: stringValue("8812")},
		},
	}))

	if len(records) != 1 {
		t.Fatalf("decoded %d records, want 1", len(records))
	}
	rec := records[0]

	if rec.ServiceName != "checkout" || rec.DeploymentEnv != "prod" {
		t.Errorf("resource not applied: %+v", rec)
	}
	if rec.ScopeName != "app/logger" || rec.ScopeVersion != "1.0" {
		t.Errorf("scope not applied: %+v", rec)
	}
	if rec.SeverityNumber != model.SeverityError || !rec.IsError() {
		t.Errorf("severity = %d", rec.SeverityNumber)
	}
	if !rec.HasTrace() || rec.TraceID[0] != 0xAA || rec.SpanID[0] != 0xBB {
		t.Error("trace correlation was lost")
	}
	if rec.Attributes["order.id"] != "8812" {
		t.Errorf("attributes = %v", rec.Attributes)
	}
	if rec.ResourceAttributes["service.name"] != "checkout" {
		t.Errorf("resource attributes = %v", rec.ResourceAttributes)
	}
	// The template is what the pattern view groups on, so it must be computed
	// at ingest rather than left for a query to derive.
	if rec.PatternTemplate != "order <num> failed after <num>ms" {
		t.Errorf("PatternTemplate = %q", rec.PatternTemplate)
	}
	if rec.ObservedTimestamp.IsZero() || rec.Timestamp.IsZero() {
		t.Error("timestamps were dropped")
	}
}

func TestDecodeLogsDerivesSeverityFromText(t *testing.T) {
	records := DecodeLogs(resourceLogs(&logsv1.LogRecord{
		TimeUnixNano: 1,
		SeverityText: "Warning",
		Body:         stringValue("disk almost full"),
	}))
	if len(records) != 1 || records[0].SeverityNumber != model.SeverityWarn {
		t.Fatalf("severity not derived from text: %+v", records)
	}

	unknown := DecodeLogs(resourceLogs(&logsv1.LogRecord{
		TimeUnixNano: 1,
		SeverityText: "verbose-ish",
		Body:         stringValue("hello"),
	}))
	if unknown[0].SeverityNumber != model.SeverityUnspecified {
		t.Error("an unknown level name must stay unspecified rather than being guessed")
	}
}

func TestDecodeLogsPartialIdentifiers(t *testing.T) {
	// Eight bytes of trace id is corruption, not a short id: correlating on it
	// would join lines to a trace that is not theirs.
	records := DecodeLogs(resourceLogs(&logsv1.LogRecord{
		TimeUnixNano: 1,
		Body:         stringValue("no trace here"),
		TraceId:      make([]byte, 8),
	}))
	if len(records) != 1 || records[0].HasTrace() {
		t.Errorf("malformed trace id was accepted: %+v", records)
	}
}

func TestDecodeLogsSkipsNilsAndStructuredBodies(t *testing.T) {
	records := DecodeLogs([]*logsv1.ResourceLogs{
		nil,
		{ScopeLogs: []*logsv1.ScopeLogs{nil}},
		{ScopeLogs: []*logsv1.ScopeLogs{{LogRecords: []*logsv1.LogRecord{nil}}}},
	})
	if len(records) != 0 {
		t.Fatalf("nil input produced %d records", len(records))
	}

	structured := DecodeLogs(resourceLogs(&logsv1.LogRecord{
		TimeUnixNano: 1,
		Body: &commonv1.AnyValue{Value: &commonv1.AnyValue_KvlistValue{
			KvlistValue: &commonv1.KeyValueList{Values: []*commonv1.KeyValue{
				{Key: "msg", Value: stringValue("started")},
			}},
		}},
	}))
	if len(structured) != 1 || structured[0].Body == "" {
		t.Fatalf("a structured body must be rendered, got %+v", structured)
	}
	// unknown_service is what the OTLP spec mandates when no name is sent, and
	// every other decoder here uses it.
	if structured[0].ServiceName != "checkout" {
		t.Errorf("service = %q", structured[0].ServiceName)
	}
}

// An event is a log record with a name and usually no body: the PostgreSQL
// receiver's query samples carry everything in attributes. The name is kept
// as event.name, and stands in for the empty body so the line still reads.
func TestDecodeLogsKeepsTheEventName(t *testing.T) {
	records := DecodeLogs(resourceLogs(&logsv1.LogRecord{
		TimeUnixNano: uint64(1_700_000_000_000_000_000),
		EventName:    "db.server.query_sample",
		Attributes: []*commonv1.KeyValue{
			{Key: "postgresql.wait_event_type", Value: stringValue("Lock")},
		},
	}, &logsv1.LogRecord{
		TimeUnixNano: uint64(1_700_000_000_000_000_000),
		EventName:    "app.checkout",
		Body:         stringValue("checked out"),
	}))
	if len(records) != 2 {
		t.Fatalf("decoded %d records", len(records))
	}
	if got := records[0].Attributes[model.EventNameAttribute]; got != "db.server.query_sample" {
		t.Errorf("event.name = %q", got)
	}
	if records[0].Body != "db.server.query_sample" || records[0].Attributes["postgresql.wait_event_type"] != "Lock" {
		t.Errorf("record = %+v", records[0])
	}
	if records[1].Body != "checked out" {
		t.Errorf("a body was replaced by the event name: %q", records[1].Body)
	}
}

// A log line is where a connection string or a token most often lands: the
// driver prints the DSN it failed on, a client logs the header it sent. Span
// attributes were redacted at ingest and log bodies were not, so the Logs page
// showed the password the trace page had hidden. The line is kept, the secret
// is not, and the pattern is built from what is stored.
func TestDecodeLogsRedactsSecretsInTheBody(t *testing.T) {
	records := DecodeLogs(resourceLogs(
		&logsv1.LogRecord{Body: stringValue("connect postgres://shop:hunter2@db:5432/shop failed: timeout")},
		&logsv1.LogRecord{Body: stringValue("retrying with password=hunter2 after 3 attempts")},
		&logsv1.LogRecord{Body: stringValue("order 8812 failed after 250ms")},
		&logsv1.LogRecord{Body: stringValue("no account for ada@example.com")},
	))
	if len(records) != 4 {
		t.Fatalf("decoded %d records, want 4", len(records))
	}
	for _, rec := range records[:2] {
		if strings.Contains(rec.Body, "hunter2") || strings.Contains(rec.PatternTemplate, "hunter2") {
			t.Errorf("secret stored: body %q, pattern %q", rec.Body, rec.PatternTemplate)
		}
	}
	// Which database is the useful part, and it stays.
	if want := "connect postgres://shop:<redacted:password>@db:5432/shop failed: timeout"; records[0].Body != want {
		t.Errorf("body = %q, want %q", records[0].Body, want)
	}
	// A line with nothing to hide is stored exactly as it was written.
	if records[2].Body != "order 8812 failed after 250ms" {
		t.Errorf("clean body changed: %q", records[2].Body)
	}
	// The same text the error card shows when it reads the line.
	if records[3].Body != "no account for <redacted:email>" {
		t.Errorf("email kept: %q", records[3].Body)
	}
}
