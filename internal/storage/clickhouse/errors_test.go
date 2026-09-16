package clickhouse

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func TestBuildErrorsQuery_KeepsASpanThatFailedWithoutAnException(t *testing.T) {
	sql, args := buildErrorsQuery("helios", model.ErrorFilter{Range: window})
	assertBindable(t, sql, args)

	// A returned error or a 500 with nothing thrown is still a failure. An
	// ARRAY JOIN over an empty event array drops it, and the list would then
	// be missing exactly the failures that are hardest to find.
	if strings.Contains(sql, "ARRAY JOIN") {
		t.Errorf("a span that failed without an exception event is dropped:\n%s", sql)
	}
	if !strings.Contains(sql, "status_message") {
		t.Errorf("a failure with no exception has nothing to be grouped by:\n%s", sql)
	}
	if !strings.Contains(sql, "status_code = 'error'") {
		t.Errorf("the read is not restricted to failures:\n%s", sql)
	}
}

func TestBuildErrorsQuery_CollapsesTheMessageToItsShape(t *testing.T) {
	sql, _ := buildErrorsQuery("helios", model.ErrorFilter{Range: window})

	// `order 8412 not found` and `order 8413 not found` are one failure that
	// happened twice. Grouping by the text is a list of unique strings.
	if !strings.Contains(sql, "replaceRegexpAll") {
		t.Errorf("messages keep their literals:\n%s", sql)
	}
}

func TestBuildErrorsQuery_TakesTheFirstExceptionAndTheLatestTrace(t *testing.T) {
	sql, _ := buildErrorsQuery("helios", model.ErrorFilter{Range: window})

	// A retry loop records several exceptions. The first is what happened; the
	// rest are what was done about it.
	if !strings.Contains(sql, "arrayFirstIndex") {
		t.Errorf("the exception is not taken from the first event:\n%s", sql)
	}
	// The most recent trace, because a row is meant to be one click from the
	// thing itself — and an old trace may already be past retention.
	if !strings.Contains(sql, "argMax(trace_id, timestamp)") {
		t.Errorf("the sample trace is not the most recent one:\n%s", sql)
	}
}

func TestBuildErrorsQuery_ScopesAndBounds(t *testing.T) {
	sql, args := buildErrorsQuery("helios", model.ErrorFilter{
		Range: window, Service: "checkout", Environment: "production",
		Limit: 10_000, AllowedServices: []string{"checkout"},
	})
	assertBindable(t, sql, args)

	if !strings.Contains(sql, "LIMIT 100") {
		t.Errorf("an absurd limit is not clamped:\n%s", sql)
	}
	if !strings.Contains(sql, "service_name IN (?)") {
		t.Errorf("the scope did not reach the query:\n%s", sql)
	}
}
