package clickhouse

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/model"
)

// An ERROR line is an error even when no span failed, but a failed span's own
// line is that failure's account: it is left out, so one failure is one row.
func TestBuildLoggedErrorsQuery_LeavesOutTheLinesOfFailedSpans(t *testing.T) {
	sql, args := buildLoggedErrorsQuery("helios", model.ErrorFilter{Range: window, Service: "orders"}, 25)
	assertBindable(t, sql, args)

	for _, want := range []string{
		"severity_number >= ?",
		"(service_name, trace_id) NOT IN (SELECT service_name, trace_id FROM helios.spans",
		"status_code = 'error'",
		// A line with no trace has no span to account for it.
		"trace_id = toFixedString('', 16) OR",
		"GROUP BY service, operation, type, message",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("query lacks %q:\n%s", want, sql)
		}
	}
	if args[0] != uint8(model.SeverityError) {
		t.Errorf("first arg = %v, want the ERROR severity", args[0])
	}
}

// A logged row is named by its line, the real one with secrets out, and its
// exception type when the logger recorded one.
func TestLoggedErrorClass_ShowsTheRealLine(t *testing.T) {
	class := loggedErrorClass(model.ErrorClass{
		Service: "worker", Operation: "billing", Message: "charge ? failed: connect ECONNREFUSED ?.?.?.?:?",
	}, nil, "charge 8412 failed: connect ECONNREFUSED 10.0.3.9:5432", "", "", "")

	if class.Source != SourceLog {
		t.Errorf("source = %q, want log", class.Source)
	}
	if class.SampleMessage != "charge 8412 failed: connect ECONNREFUSED 10.0.3.9:5432" {
		t.Errorf("sample = %q, want the real line", class.SampleMessage)
	}
	if class.Advice != "connection_refused" {
		t.Errorf("advice = %q, want connection_refused", class.Advice)
	}
}

func TestWithLoggedErrors_SortsByCountAndKeepsTheLimit(t *testing.T) {
	spans := []model.ErrorClass{{Operation: "a", Occurrences: 9}, {Operation: "b", Occurrences: 3}}
	logged := []model.ErrorClass{{Operation: "log", Occurrences: 5, Source: SourceLog}}

	got := withLoggedErrors(spans, logged, 2)
	if len(got) != 2 || got[0].Operation != "a" || got[1].Operation != "log" {
		t.Errorf("got %+v, want a then log, cut to 2", got)
	}
}

// A line no rule names gets the logged error's own steps, which do not send
// the reader to a trace it may not have.
func TestLoggedErrorClass_AnUnnamedLineIsALoggedError(t *testing.T) {
	class := loggedErrorClass(model.ErrorClass{Service: "worker", Message: "nightly export ? skipped"}, nil, "nightly export 12 skipped", "", "", "")
	if class.Advice != "logged" {
		t.Errorf("advice = %q, want logged", class.Advice)
	}
}
