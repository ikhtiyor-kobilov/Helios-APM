package clickhouse

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// One row per exception type and service, over every endpoint: a failure with
// no exception by the HTTP status it recorded.
func TestBuildSpanExceptionsQuery_GroupsByTypeAndService(t *testing.T) {
	read := buildSpanExceptionsQuery("helios", model.ErrorFilter{Range: window}, 25)
	assertBindable(t, read.sql, read.args)
	for _, want := range []string{"GROUP BY service, type", "concat('HTTP ', toString(http_status_code))", "status_code = 'error' OR span_attrs['helios.error.rule'] != ''", "countIf(status_code != 'error') AS ignored", "uniqExact("} {
		if !strings.Contains(read.sql, want) {
			t.Errorf("query lacks %q:\n%s", want, read.sql)
		}
	}
}

func TestBuildLogExceptionsQuery_ReadsTheLinesNoSpanAccountsFor(t *testing.T) {
	read := buildLogExceptionsQuery("helios", model.ErrorFilter{Range: window}, 25)
	assertBindable(t, read.sql, read.args)
	for _, want := range []string{"FROM helios.logs", "NOT IN (SELECT service_name, trace_id FROM helios.spans", "GROUP BY service, type, logger"} {
		if !strings.Contains(read.sql, want) {
			t.Errorf("query lacks %q:\n%s", want, read.sql)
		}
	}
}

// A type thrown in spans and logged as well is one row, its counts summed and
// its rate over the window; the most frequent first.
func TestRankExceptionGroups_MergesAndRates(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	hour := model.TimeRange{From: at, To: at.Add(time.Hour)}
	got := rankExceptionGroups([]model.ExceptionGroup{
		{Service: "orders", Type: "HTTP 503", Occurrences: 30, LastSeen: at},
		{Service: "orders", Type: "TimeoutError", Occurrences: 50, Operations: 2, LastSeen: at, SampleMessage: "old"},
		{Service: "orders", Type: "TimeoutError", Occurrences: 10, Operations: 1, LastSeen: at.Add(time.Minute), SampleMessage: "new", Source: SourceLog},
		{Service: "worker", Logger: "billing", Occurrences: 5, Source: SourceLog},
	}, hour, 10)

	if len(got) != 3 || got[0].Type != "TimeoutError" || got[0].Occurrences != 60 || got[0].Operations != 3 {
		t.Fatalf("got %+v, want TimeoutError first with 60 over 3 operations", got)
	}
	if got[0].PerMinute != 1 || got[0].SampleMessage != "new" || got[0].Source != "" {
		t.Errorf("merged = %+v, want 1/min, the newest message, thrown and logged", got[0])
	}
	if got[2].Logger != "billing" || got[2].Source != SourceLog {
		t.Errorf("last = %+v, want the billing logger's lines", got[2])
	}
}
