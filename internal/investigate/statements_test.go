package investigate

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/playbook"
)

// slowLookup is payment's lookup against postgres gone from 5ms to 340ms:
// sixty-eight times slower, never an error, and never a second long.
func slowLookup() model.StatementShift {
	return model.StatementShift{
		Service: "payment", Dependency: "postgres", DBSystem: "postgresql",
		Statement: "SELECT * FROM payments WHERE order_id = ?",
		Calls:     4000, Traces: 4000, P95NS: 340_000_000,
		BaselineCalls: 16000, BaselineTraces: 16000, BaselineP95NS: 5_000_000,
		FirstAt: at(0), FirstSlowAt: at(3), SampleTrace: "t1",
	}
}

// 16. The database that got slow without failing. The fixed one-second line
// never saw it, so it was never on the timeline and the loudest service took
// the blame; judged against its own baseline, the statement is the answer.
func TestScenarioSlowStatementWithoutErrors(t *testing.T) {
	store := &fakeStore{
		topology: checkoutTopology(),
		events: []model.SignalEvent{
			event(at(9), model.EventTimeout, "payment", "", "t1"),
			event(at(11), model.EventError, "order", "", "t1"),
			event(at(12), model.EventError, "gateway", "", "t1"),
		},
		shifts:   []model.StatementShift{slowLookup()},
		counts:   model.SignalCounts{Traces: 9000, Requests: 20000, Errors: 700, Timeouts: 400},
		coverage: model.TraceCoverage{FailingTraces: 700, Shares: map[string]float64{"postgres": 0.9, "payment": 0.9}},
	}

	result := runScenario(t, scenario{store: store})

	if result.RootCause == nil || result.RootCause.Component != "postgres" {
		t.Fatalf("root cause = %v, want postgres\ncandidates: %s", result.RootCause, describeCandidates(result))
	}
	if len(result.Statements) != 1 || result.Statements[0].Statement != slowLookup().Statement {
		t.Fatalf("statements = %+v, want the slow lookup", result.Statements)
	}
	if !hasPlaybook(result, playbook.SlowQuery) {
		t.Errorf("playbook %s did not match; got %v", playbook.SlowQuery, playbookIDs(result))
	}

	// The answer names the statement, not only the database.
	if !strings.Contains(result.RootCause.Summary, slowLookup().Statement) {
		t.Errorf("root cause summary %q does not name the statement", result.RootCause.Summary)
	}
	plan := ""
	for _, book := range result.Playbooks {
		for _, c := range book.Commands {
			if c.Label == "Plan for the slow statement" {
				plan = c.Command
			}
		}
	}
	if !strings.Contains(plan, "WHERE order_id = $1") {
		t.Errorf("plan command = %q, want it written for the statement", plan)
	}
}

// The window the statements are compared against is the detectors' baseline,
// ending where the incident starts.
func TestStatementsAreComparedAgainstTheHistoryBeforeTheWindow(t *testing.T) {
	store := &fakeStore{topology: checkoutTopology()}
	result := runScenario(t, scenario{store: store})
	_ = result

	if store.statementFilter.Range != window() {
		t.Errorf("range = %v, want the incident window", store.statementFilter.Range)
	}
	want := model.TimeRange{From: window().From.Add(-2 * time.Hour), To: window().From}
	if store.statementFilter.Baseline != want {
		t.Errorf("baseline = %v, want %v", store.statementFilter.Baseline, want)
	}
	if store.statementFilter.SlowFactor != 3 {
		t.Errorf("slow factor = %v, want 3", store.statementFilter.SlowFactor)
	}
}

// A statement store that fails costs the investigation its statements and
// nothing else.
func TestAStatementStoreFailureIsANote(t *testing.T) {
	store := &fakeStore{topology: checkoutTopology(), failStatements: true,
		events: []model.SignalEvent{event(at(3), model.EventError, "order", "", "t1")}}
	engine, err := New(Options{Telemetry: store, Signals: store, Statements: store,
		Now: func() time.Time { return origin.Add(10 * time.Minute) }})
	if err != nil {
		t.Fatal(err)
	}
	result, err := engine.Investigate(context.Background(), Request{Range: window(), Environment: "production"})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}
	if !containsSubstring(result.Notes, "statements") {
		t.Errorf("notes = %v, want one saying the statements could not be read", result.Notes)
	}
}

func containsSubstring(values []string, want string) bool {
	for _, v := range values {
		if strings.Contains(v, want) {
			return true
		}
	}
	return false
}

// 17. The N+1. Each lookup is as fast as ever and there are fifteen of them
// per request; the repeats inside one trace are what the retry count sees,
// and a retry storm is the wrong answer to it.
func TestScenarioNPlusOneIsNotARetryStorm(t *testing.T) {
	lines := model.StatementShift{
		Service: "payment", Dependency: "postgres", DBSystem: "postgresql",
		Statement: "SELECT * FROM payment_lines WHERE payment_id = ?",
		Calls:     60000, Traces: 4000, P95NS: 3_000_000,
		BaselineCalls: 16000, BaselineTraces: 16000, BaselineP95NS: 3_000_000,
		FirstAt: at(3), SampleTrace: "t1",
	}
	store := &fakeStore{
		topology: checkoutTopology(),
		events: []model.SignalEvent{
			event(at(9), model.EventTimeout, "payment", "", "t1"),
			event(at(11), model.EventError, "order", "", "t1"),
		},
		shifts: []model.StatementShift{lines},
		counts: model.SignalCounts{Traces: 4000, Requests: 8000, Errors: 300, Timeouts: 100,
			ClientCalls: 64000, DistinctClientCalls: 4000},
		coverage: model.TraceCoverage{FailingTraces: 300, Shares: map[string]float64{"postgres": 0.9, "payment": 0.9}},
	}

	result := runScenario(t, scenario{store: store})

	if !hasPlaybook(result, playbook.QueryAmplification) {
		t.Errorf("playbook %s did not match; got %v", playbook.QueryAmplification, playbookIDs(result))
	}
	if hasPlaybook(result, playbook.RetryStorm) {
		t.Errorf("a retry storm was offered for an N+1: %v", playbookIDs(result))
	}
}
