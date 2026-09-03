package model

import (
	"testing"
	"time"
)

func TestSeverityLevel(t *testing.T) {
	cases := []struct {
		severity Severity
		want     string
	}{
		{SeverityUnspecified, "unspecified"},
		{SeverityTrace, "trace"},
		{4, "trace"},
		{SeverityDebug, "debug"},
		{SeverityInfo, "info"},
		{12, "info"},
		{SeverityWarn, "warn"},
		{SeverityError, "error"},
		{20, "error"},
		{SeverityFatal, "fatal"},
		// Above the last defined band: worse than fatal, not unspecified.
		{40, "fatal"},
	}

	for _, c := range cases {
		if got := c.severity.Level(); got != c.want {
			t.Errorf("Severity(%d).Level() = %q, want %q", c.severity, got, c.want)
		}
	}
}

func TestSeverityFromLevel(t *testing.T) {
	got, ok := SeverityFromLevel("warn")
	if !ok || got != SeverityWarn {
		t.Errorf("SeverityFromLevel(warn) = %d, %v", got, ok)
	}
	if _, ok := SeverityFromLevel("critical"); ok {
		t.Error("SeverityFromLevel accepted a level that does not exist")
	}
}

func TestSeverityIsError(t *testing.T) {
	if SeverityWarn.IsError() {
		t.Error("warn counted as an error")
	}
	if !SeverityError.IsError() || !SeverityFatal.IsError() {
		t.Error("error and fatal must both count as errors")
	}
}

func TestLogRecordEffectiveTimestamp(t *testing.T) {
	event := time.Date(2026, 9, 4, 10, 0, 0, 0, time.UTC)
	observed := event.Add(2 * time.Second)
	fallback := event.Add(time.Hour)

	rec := LogRecord{Timestamp: event, ObservedTimestamp: observed}
	if got := rec.EffectiveTimestamp(fallback); !got.Equal(event) {
		t.Errorf("event time not preferred: got %s", got)
	}

	rec.Timestamp = time.Time{}
	if got := rec.EffectiveTimestamp(fallback); !got.Equal(observed) {
		t.Errorf("observed time not used as the fallback: got %s", got)
	}

	rec.ObservedTimestamp = time.Time{}
	if got := rec.EffectiveTimestamp(fallback); !got.Equal(fallback) {
		t.Errorf("caller fallback not used: got %s", got)
	}
}

func TestLogRecordHasTrace(t *testing.T) {
	var rec LogRecord
	if rec.HasTrace() {
		t.Error("a zero trace id must not count as correlated")
	}
	rec.TraceID[0] = 1
	if !rec.HasTrace() {
		t.Error("a set trace id must count as correlated")
	}
}
