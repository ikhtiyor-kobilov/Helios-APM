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

// An incident has a start, and the statements are judged on each side of it:
// what they cost since, against what they cost before. The window's lead-in
// is normal traffic, and counting it as the incident dilutes the regression.
func TestStatementsAreComparedAcrossTheIncidentsStart(t *testing.T) {
	store := &fakeStore{topology: checkoutTopology()}
	engine, err := New(Options{Telemetry: store, Signals: store, Statements: store,
		Now: func() time.Time { return origin.Add(10 * time.Minute) }})
	if err != nil {
		t.Fatal(err)
	}
	started := origin.Add(-2 * time.Minute)
	if _, err := engine.Investigate(context.Background(), Request{
		Range: window(), Environment: "production", StartedAt: started,
	}); err != nil {
		t.Fatalf("Investigate: %v", err)
	}

	f := store.statementFilter
	if !f.Range.From.Equal(started) || !f.Range.To.Equal(window().To) {
		t.Errorf("range = %v, want from the incident's start to the window's end", f.Range)
	}
	if !f.Baseline.To.Equal(started) || !f.Baseline.From.Equal(window().From.Add(-2*time.Hour)) {
		t.Errorf("baseline = %v, want the detectors' history up to the incident's start", f.Baseline)
	}
}

// The service an incident is declared on is where it was seen, and the
// database is usually further down: checkout was slow because inventory's
// statement was. Everything the service reaches is read; what calls it is not.
func TestStatementsAreReadDownstreamOfTheIncidentsService(t *testing.T) {
	store := &fakeStore{topology: checkoutTopology()}
	engine, err := New(Options{Telemetry: store, Signals: store, Statements: store,
		Now: func() time.Time { return origin.Add(10 * time.Minute) }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Investigate(context.Background(), Request{
		Range: window(), Environment: "production", Service: "order",
	}); err != nil {
		t.Fatalf("Investigate: %v", err)
	}

	got := map[string]bool{}
	for _, s := range store.statementFilter.Services {
		got[s] = true
	}
	for _, want := range []string{"order", "payment"} {
		if !got[want] {
			t.Errorf("services = %v, want %s among them", store.statementFilter.Services, want)
		}
	}
	if got["gateway"] {
		t.Errorf("services = %v: gateway calls order, it is not below it", store.statementFilter.Services)
	}
}

// 18. A shop's afternoon: order has declined a card every minute all
// day, and at the incident's start payment's lookup went sixty-eight times
// slower. The earliest failure in the window is a decline, and it is not
// where the incident started.
func TestScenarioChronicFailuresDoNotStartTheIncident(t *testing.T) {
	var events []model.SignalEvent
	for i := -9; i < 10; i++ {
		e := event(origin.Add(time.Duration(i)*time.Minute), model.EventDependencyFailure, "order", "payment", "t-declined")
		e.Fingerprint = "declined"
		events = append(events, e.DeriveID())
	}
	events = append(events, event(at(90), model.EventTimeout, "order", "", "t1"))

	lookup := slowLookup()
	lookup.FirstSlowAt = at(20)
	store := &fakeStore{
		topology: checkoutTopology(),
		events:   events,
		shifts:   []model.StatementShift{lookup},
		counts:   model.SignalCounts{Traces: 9000, Requests: 20000, Errors: 400, Timeouts: 100},
		coverage: model.TraceCoverage{FailingTraces: 400, Shares: map[string]float64{"postgres": 0.8, "payment": 0.8}},
	}
	engine, err := New(Options{Telemetry: store, Signals: store, Changes: store, Statements: store,
		Now: func() time.Time { return origin.Add(10 * time.Minute) }})
	if err != nil {
		t.Fatal(err)
	}
	result, err := engine.Investigate(context.Background(), Request{
		IncidentID: 1, Range: window(), Environment: "production", StartedAt: origin,
	})
	if err != nil {
		t.Fatalf("Investigate: %v", err)
	}

	if result.RootCause == nil || result.RootCause.Component != "postgres" {
		t.Fatalf("root cause = %v, want postgres\ncandidates: %s", result.RootCause, describeCandidates(result))
	}
	chronic := 0
	for _, e := range result.Timeline {
		if e.Chronic {
			chronic++
		}
	}
	if chronic != 19 {
		t.Errorf("chronic events on the timeline = %d, want the 19 declines, marked", chronic)
	}
	if !containsSubstring(result.Notes, "already happening") {
		t.Errorf("notes = %v, want one saying what was left out and why", result.Notes)
	}
}

// A database's own metrics are reported under the database's name, below the
// service the incident was declared on. Reading only that service's resources
// meant a saturated database could never be the saturated component.
func TestResourcesAreReadDownstreamOfTheIncidentsService(t *testing.T) {
	store := &fakeStore{topology: checkoutTopology()}
	engine, err := New(Options{Telemetry: store, Signals: store,
		Now: func() time.Time { return origin.Add(10 * time.Minute) }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Investigate(context.Background(), Request{
		Range: window(), Environment: "production", Service: "payment",
	}); err != nil {
		t.Fatalf("Investigate: %v", err)
	}

	f := store.resourceFilter
	got := map[string]bool{}
	for _, s := range f.Services {
		got[s] = true
	}
	if f.Service != "" || !got["payment"] || !got["postgres"] || got["order"] {
		t.Errorf("resource filter service=%q services=%v, want payment and postgres, not order", f.Service, f.Services)
	}
}
