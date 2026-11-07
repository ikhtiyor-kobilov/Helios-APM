package causal

import (
	"slices"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

var statementAt = time.Date(2026, 9, 6, 10, 42, 0, 0, time.UTC)

const ms = uint64(time.Millisecond)

// lookup is a statement that normally takes 5ms, once per request.
func lookup() model.StatementShift {
	return model.StatementShift{
		Service: "checkout", Dependency: "orders", DBSystem: "postgresql",
		Statement: "SELECT * FROM orders WHERE customer_id = ?",
		Calls:     400, Traces: 400, P95NS: 5 * ms,
		BaselineCalls: 1600, BaselineTraces: 1600, BaselineP95NS: 5 * ms,
		FirstAt: statementAt, SampleTrace: "t1",
	}
}

func verdictsOf(findings []model.StatementFinding) [][]model.StatementVerdict {
	out := make([][]model.StatementVerdict, 0, len(findings))
	for _, f := range findings {
		out = append(out, f.Verdicts)
	}
	return out
}

// The case the fixed one-second threshold could not see: 5ms to 340ms is
// sixty-eight times slower and still a third of a second.
func TestGradeStatementsFindsAStatementSlowerThanItsBaseline(t *testing.T) {
	s := lookup()
	s.P95NS = 340 * ms
	s.FirstSlowAt = statementAt.Add(40 * time.Second)

	findings := GradeStatements([]model.StatementShift{s})
	if len(findings) != 1 || !slices.Equal(findings[0].Verdicts, []model.StatementVerdict{model.StatementSlower}) {
		t.Fatalf("verdicts = %v, want one slower", verdictsOf(findings))
	}
	if got := findings[0].LatencyRatio; got != 68 {
		t.Errorf("latency ratio = %v, want 68", got)
	}

	events := StatementEvents(findings, "production")
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	e := events[0]
	if e.Type != model.EventDBSlowQuery || e.Service != "checkout" || e.Dependency != "orders" {
		t.Errorf("event = %s %s → %s, want db_slow_query checkout → orders", e.Type, e.Service, e.Dependency)
	}
	// The minute of the first slow call, not its instant: the detectors'
	// anomalies are stamped with the start of their minute, and an instant
	// compared with a minute's start always loses by however far into the
	// minute it fell.
	if want := s.FirstSlowAt.Truncate(time.Minute); !e.Timestamp.Equal(want) {
		t.Errorf("timestamp = %v, want the minute of the first slow call %v", e.Timestamp, want)
	}
	if e.Attributes["db.statement"] != s.Statement || e.Attributes["db.system"] != "postgresql" {
		t.Errorf("attributes = %v, want the statement and the system", e.Attributes)
	}
	if e.Baseline != 5 || e.Value != 340 || e.ID == "" {
		t.Errorf("baseline %v → %v (id %q), want 5 → 340 ms with an id", e.Baseline, e.Value, e.ID)
	}
}

// Four times slower from a tenth of a millisecond is noise a scheduler makes,
// not a regression anybody could be waiting on.
func TestGradeStatementsIgnoresARatioWithNoTimeBehindIt(t *testing.T) {
	s := lookup()
	s.BaselineP95NS, s.P95NS = ms/10, 4*ms/10

	if findings := GradeStatements([]model.StatementShift{s}); len(findings) != 0 {
		t.Fatalf("verdicts = %v, want none", verdictsOf(findings))
	}
}

// Two calls are an anecdote on either side.
func TestGradeStatementsDoesNotJudgeAHandfulOfCalls(t *testing.T) {
	s := lookup()
	s.Calls, s.Traces, s.P95NS = 2, 2, 900*ms

	if findings := GradeStatements([]model.StatementShift{s}); len(findings) != 0 {
		t.Fatalf("verdicts = %v, want none", verdictsOf(findings))
	}
}

// An N+1: every call as fast as ever and twenty-five of them per request.
func TestGradeStatementsFindsAStatementMadeManyMoreTimesPerRequest(t *testing.T) {
	s := lookup()
	s.Calls, s.Traces = 10000, 400

	findings := GradeStatements([]model.StatementShift{s})
	if len(findings) != 1 || !slices.Equal(findings[0].Verdicts, []model.StatementVerdict{model.StatementAmplified}) {
		t.Fatalf("verdicts = %v, want one amplified", verdictsOf(findings))
	}
	if got := findings[0].CallsRatio; got != 25 {
		t.Errorf("calls ratio = %v, want 25", got)
	}
	if events := StatementEvents(findings, "production"); len(events) != 1 || events[0].Type != model.EventDBSlowQuery {
		t.Fatalf("events = %v, want one database event", events)
	}
}

// A statement the baseline never made, against a database the baseline did
// call: what a deploy adds. Slow enough to matter, it is evidence.
func TestGradeStatementsFindsANewStatement(t *testing.T) {
	known := lookup()
	added := lookup()
	added.Statement = "SELECT * FROM order_lines WHERE note LIKE ?"
	added.BaselineCalls, added.BaselineTraces, added.BaselineP95NS = 0, 0, 0
	added.P95NS = 800 * ms

	findings := GradeStatements([]model.StatementShift{known, added})
	if len(findings) != 1 || findings[0].Statement != added.Statement ||
		!slices.Equal(findings[0].Verdicts, []model.StatementVerdict{model.StatementNew}) {
		t.Fatalf("findings = %v, want only the added statement as new", verdictsOf(findings))
	}
	if events := StatementEvents(findings, "production"); len(events) != 1 {
		t.Fatalf("events = %d, want the slow new statement as one", len(events))
	}
}

// A database that only started reporting has no baseline for anything, and
// every statement against it being "new" would say nothing.
func TestGradeStatementsDoesNotCallEverythingNewWithoutABaseline(t *testing.T) {
	s := lookup()
	s.BaselineCalls, s.BaselineTraces, s.BaselineP95NS = 0, 0, 0

	if findings := GradeStatements([]model.StatementShift{s}); len(findings) != 0 {
		t.Fatalf("verdicts = %v, want none", verdictsOf(findings))
	}
}

// A failing statement is listed, but its errors are already on the timeline
// as error spans; a second event for them would count them twice.
func TestGradeStatementsListsAFailingStatementWithoutASecondEvent(t *testing.T) {
	s := lookup()
	s.Errors = 60

	findings := GradeStatements([]model.StatementShift{s})
	if len(findings) != 1 || !slices.Equal(findings[0].Verdicts, []model.StatementVerdict{model.StatementFailing}) {
		t.Fatalf("verdicts = %v, want one failing", verdictsOf(findings))
	}
	if got := findings[0].ErrorRate; got != 0.15 {
		t.Errorf("error rate = %v, want 0.15", got)
	}
	if events := StatementEvents(findings, "production"); len(events) != 0 {
		t.Fatalf("events = %d, want none", len(events))
	}
}

// What did not move is not a finding.
func TestGradeStatementsLeavesASteadyStatementOut(t *testing.T) {
	if findings := GradeStatements([]model.StatementShift{lookup()}); len(findings) != 0 {
		t.Fatalf("verdicts = %v, want none", verdictsOf(findings))
	}
}

// fix.md 4: a loop that was always there, or in a service with no baseline, is
// still a loop.
func TestRepeatedStatementNeedsNoBaseline(t *testing.T) {
	cases := map[string]model.StatementShift{
		"no baseline": {Service: "orders", Dependency: "pg", Statement: "select name", Calls: 2410, Traces: 10},
		"always":      {Service: "orders", Dependency: "pg", Statement: "select name", Calls: 2410, Traces: 10, BaselineCalls: 2400, BaselineTraces: 10},
	}
	for name, shift := range cases {
		t.Run(name, func(t *testing.T) {
			findings := GradeStatements([]model.StatementShift{shift})
			if len(findings) != 1 || !findings[0].Has(model.StatementRepeated) {
				t.Fatalf("not reported as repeated: %+v", findings)
			}
			// It is not a change, so it does not become an incident's cause.
			if events := StatementEvents(findings, "prod"); len(events) != 0 {
				t.Fatalf("a chronic loop became a timeline event: %+v", events)
			}
		})
	}
}
