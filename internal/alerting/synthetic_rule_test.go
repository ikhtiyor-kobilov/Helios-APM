package alerting_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/alerting"
	"github.com/sirius-io/sirius/internal/synthetic"
)

type fakeAvailability struct {
	ok, total int
	checkID   int64
	from, to  time.Time
}

func (f *fakeAvailability) Availability(_ context.Context, checkID int64, from, to time.Time) (int, int, error) {
	f.checkID, f.from, f.to = checkID, from, to
	return f.ok, f.total, nil
}

func syntheticRule() alerting.Rule {
	return alerting.Rule{
		ID: 11, Name: "checkout is reachable", Kind: alerting.KindSynthetic, Service: "checkout",
		Severity: alerting.SeverityCritical, Enabled: true, ChannelIDs: []int64{1},
		Definition: alerting.Definition{CheckID: 4, Threshold: 0.8},
	}
}

func TestSyntheticFiresBelowItsAvailability(t *testing.T) {
	rule := syntheticRule()
	if b := rule.Evaluate(alerting.Sample{Value: 0.8}, time.Now()); b.Firing || b.Err != nil {
		t.Errorf("80%% against 80%%: %+v, want not firing", b)
	}
	b := rule.Evaluate(alerting.Sample{Value: 0.6}, time.Now())
	if !b.Firing || !strings.Contains(b.Summary, "60%") {
		t.Errorf("60%%: %+v, want firing with the availability in the summary", b)
	}
	// No threshold means every run must pass.
	rule.Definition.Threshold = 0
	if b := rule.Evaluate(alerting.Sample{Value: 0.99}, time.Now()); !b.Firing {
		t.Errorf("99%% with no threshold: %+v, want firing", b)
	}
}

func TestSyntheticWithNoRunsIsAnErrorNotAnOutage(t *testing.T) {
	// No results means the prober is not running, which the system page
	// says; it is not evidence the checked service is down.
	if b := syntheticRule().Evaluate(alerting.Sample{Missing: true}, time.Now()); b.Err == nil {
		t.Errorf("no runs: %+v, want an error", b)
	}
	rule := syntheticRule()
	rule.Definition.CheckID = 0
	if b := rule.Evaluate(alerting.Sample{Value: 0}, time.Now()); b.Err == nil {
		t.Errorf("no check: %+v, want an error", b)
	}
}

func TestRunnerReadsTheCheckOverTheWindow(t *testing.T) {
	availability := &fakeAvailability{ok: 3, total: 5}
	h := newHarness(t, []alerting.Rule{syntheticRule()}, func(o *alerting.RunnerOptions) { o.Synthetics = availability })

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if availability.checkID != 4 || availability.to.Sub(availability.from) != 5*time.Minute {
		t.Errorf("asked about check %d over %s", availability.checkID, availability.to.Sub(availability.from))
	}
	messages := h.sender.all()
	if len(messages) != 1 || !strings.Contains(messages[0].Body, "60%") {
		t.Fatalf("messages = %+v, want one at 60%%", messages)
	}
}

type fakeRuns struct {
	fakeAvailability
	runs []synthetic.Result
}

func (f *fakeRuns) Results(context.Context, int64, int) ([]synthetic.Result, error) {
	return f.runs, nil
}

func TestASyntheticAlertSaysWhatTheLatestFailedRunGot(t *testing.T) {
	store := &fakeRuns{fakeAvailability: fakeAvailability{ok: 3, total: 5}}
	h := newHarness(t, []alerting.Rule{syntheticRule()}, func(o *alerting.RunnerOptions) { o.Synthetics = store })
	store.runs = []synthetic.Result{
		{At: *h.clock, OK: true},
		{At: h.clock.Add(-time.Minute), Error: "status 503, expected 200"},
		{At: h.clock.Add(-2 * time.Minute), Error: "older"},
	}
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if got := h.sender.all(); len(got) != 1 || !strings.Contains(got[0].Body, "Error text: status 503, expected 200") {
		t.Fatalf("messages = %+v, want the failed run's own error", got)
	}
}
