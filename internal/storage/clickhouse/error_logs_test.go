package clickhouse

import (
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func TestPickErrorLog_TheSpansOwnLineBeatsAnEarlierOneOfTheTrace(t *testing.T) {
	at := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	ref := errorLogRef{trace: "T", span: "S", service: "runbook-api"}
	lines := []errorLogLine{
		{trace: "T", span: "other", service: "runbook-api", at: at, body: "cache miss for user 7"},
		{trace: "T", span: "S", service: "runbook-api", at: at.Add(2 * time.Second), body: "upstream /api/health answered 502"},
		{trace: "T", span: "S", service: "runbook-api", at: at.Add(3 * time.Second), body: "request failed"},
	}
	if got := pickErrorLog(lines, ref); got != "upstream /api/health answered 502" {
		t.Errorf("picked %q, want the span's own first line", got)
	}
}

func TestPickErrorLog_FallsBackToTheTraceAndNeverAnotherService(t *testing.T) {
	at := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	lines := []errorLogLine{
		{trace: "T", span: "x", service: "gateway", at: at, body: "upstream reset"},
		{trace: "T", span: "y", service: "runbook-api", at: at.Add(time.Second), body: "  "},
		{trace: "T", span: "z", service: "runbook-api", at: at.Add(2 * time.Second), body: "payment declined"},
		{trace: "U", span: "S", service: "runbook-api", at: at, body: "another request"},
	}
	if got := pickErrorLog(lines, errorLogRef{trace: "T", span: "S", service: "runbook-api"}); got != "payment declined" {
		t.Errorf("picked %q, want the service's line in the same trace", got)
	}
	if got := pickErrorLog(lines, errorLogRef{trace: "V", service: "runbook-api"}); got != "" {
		t.Errorf("picked %q for a trace with no line, want nothing", got)
	}
}

func TestErrorLogText_OneLineBoundedAndRedacted(t *testing.T) {
	if got := errorLogText("connect failed\n  password=hunter2 host=db"); strings.Contains(got, "hunter2") || strings.Contains(got, "\n") {
		t.Errorf("text = %q, want one line with the secret removed", got)
	}
	long := strings.Repeat("ж", maxErrorLogRunes+10)
	if got := errorLogText(long); !strings.HasSuffix(got, "…") || len([]rune(got)) != maxErrorLogRunes+1 {
		t.Errorf("long line kept %d runes, want %d and an ellipsis", len([]rune(got)), maxErrorLogRunes)
	}
}

func TestCoverageOf(t *testing.T) {
	cases := []struct {
		logged, traced bool
		want           model.FailureLogs
	}{
		{false, false, model.FailureLogsNone},
		{true, false, model.FailureLogsUntraced},
		{true, true, model.FailureLogsNoError},
	}
	for _, c := range cases {
		if got := coverageOf(c.logged, c.traced); got != c.want {
			t.Errorf("coverageOf(%v, %v) = %q, want %q", c.logged, c.traced, got, c.want)
		}
	}
}

// The coverage read runs on every refresh of the errors page, so it must
// stop at the first line rather than count a window of logs.
func TestBuildLogCoverageQuery_StopsAtTheFirstLine(t *testing.T) {
	window := model.TimeRange{From: time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC), To: time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)}
	sql, args := buildLogCoverageQuery("`helios`", []string{"b", "a", "b"}, window)
	if strings.Count(sql, "LIMIT 1)") != 4 || strings.Contains(sql, "count(") {
		t.Errorf("want two LIMIT 1 reads for each of two services and no count:\n%s", sql)
	}
	if strings.Count(sql, "trace_id != toFixedString('', 16)") != 2 {
		t.Errorf("want one traced read per service:\n%s", sql)
	}
	if len(args) != 12 || args[0] != "a" || args[6] != "b" {
		t.Errorf("args = %v, want each service once, sorted, three args a read", args)
	}
}

func TestBuildErrorLogsQuery_ReadsOnlyErrorsOfTheSampledTraces(t *testing.T) {
	window := model.TimeRange{From: time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC), To: time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)}
	sql, args := buildErrorLogsQuery("`helios`", []errorLogRef{
		{trace: "B", service: "api"}, {trace: "A", service: "api"}, {trace: "B", service: "api"},
	}, window)
	for _, want := range []string{"FROM `helios`.logs", "trace_id IN ?", "service_name IN ?", "severity_number >= ?"} {
		if !strings.Contains(sql, want) {
			t.Errorf("query lacks %q:\n%s", want, sql)
		}
	}
	if len(args) != 5 {
		t.Fatalf("args = %v", args)
	}
	if traces := args[2].([]string); len(traces) != 2 || traces[0] != "A" {
		t.Errorf("traces = %v, want each once, sorted", traces)
	}
	if args[4] != uint8(model.SeverityError) {
		t.Errorf("severity = %v, want ERROR", args[4])
	}
	if to := args[1].(time.Time); !to.After(window.To) {
		t.Errorf("window ends %v, want a little after %v for lines written as the request ends", to, window.To)
	}
}
