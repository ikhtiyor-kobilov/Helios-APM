package alerting_test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/alerting"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/slo"
)

// The slo_burn path, through what it has to get right: it fires without the
// rule's `for` window, it attributes the alert to the objective's service, it
// asks each window once however many rules share the objective, and it is
// visibly broken rather than silent when the objective cannot be read.

type fakeObjectives struct {
	objective slo.Objective
	err       error
}

func (f *fakeObjectives) SLO(context.Context, int64) (slo.Objective, error) {
	return f.objective, f.err
}

type fakeSLI struct {
	// counts is keyed by the window width the runner asked for.
	counts map[time.Duration]slo.Counts
	calls  map[time.Duration]int
	err    error
}

func (f *fakeSLI) SLIWindow(_ context.Context, _ slo.Objective, from, to time.Time) (slo.Counts, error) {
	if f.err != nil {
		return slo.Counts{}, f.err
	}
	width := to.Sub(from)
	if f.calls == nil {
		f.calls = map[time.Duration]int{}
	}
	f.calls[width]++
	if counts, ok := f.counts[width]; ok {
		return counts, nil
	}
	// Everything not named is healthy, so a test only has to state the windows
	// it cares about.
	return slo.Counts{Total: 100_000, Good: 100_000}, nil
}

func burnObjective() slo.Objective {
	return slo.Objective{
		ID: 4, Name: "checkout availability", Service: "checkout", Environment: "production",
		Kind: slo.KindAvailability, Target: 0.999, WindowDays: 30, Enabled: true,
	}
}

func burnRule() alerting.Rule {
	return alerting.Rule{
		ID: 9, Name: "checkout budget", Kind: alerting.KindSLOBurn, SLOID: 4,
		Severity: alerting.SeverityCritical, Enabled: true, ChannelIDs: []int64{1},
		// Deliberately long: a burn rule must ignore it.
		For: time.Hour,
	}
}

// burning returns counts whose bad fraction is `rate` budgets' worth.
func burning(rate float64) slo.Counts {
	const total = 100_000
	bad := uint64(rate * 0.001 * total)
	return slo.Counts{Total: total, Good: total - bad}
}

func TestRunnerFiresABurnRuleWithoutWaitingForItsForWindow(t *testing.T) {
	sli := &fakeSLI{counts: map[time.Duration]slo.Counts{
		time.Hour:       burning(30),
		5 * time.Minute: burning(40),
	}}
	h := newHarness(t, []alerting.Rule{burnRule()}, func(o *alerting.RunnerOptions) {
		o.Objectives = &fakeObjectives{objective: burnObjective()}
		o.SLI = sli
		o.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	})
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 0, 100, *h.clock)}

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}

	if len(h.sender.messages) != 1 {
		t.Fatalf("delivered %d messages, want 1: the short window is the delay, so `for` must not apply again",
			len(h.sender.messages))
	}
	body := h.sender.messages[0].Title + h.sender.messages[0].Body
	if !strings.Contains(body, "budget") {
		t.Fatalf("message does not mention the budget:\n%s", body)
	}
}

func TestRunnerAttributesABurnAlertToTheObjectivesService(t *testing.T) {
	sli := &fakeSLI{counts: map[time.Duration]slo.Counts{
		time.Hour:       burning(30),
		5 * time.Minute: burning(40),
	}}
	// The rule itself names no service; the promise does.
	rule := burnRule()
	rule.Service = ""
	h := newHarness(t, []alerting.Rule{rule}, func(o *alerting.RunnerOptions) {
		o.Objectives = &fakeObjectives{objective: burnObjective()}
		o.SLI = sli
	})

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}

	states, _ := h.store.AlertStates(context.Background())
	if len(states) != 1 {
		t.Fatalf("stored %d states, want 1", len(states))
	}
	for _, state := range states {
		if state.Service != "checkout" || state.Environment != "production" {
			t.Fatalf("alert attributed to %q/%q, want the objective's service", state.Service, state.Environment)
		}
	}
}

// The console says a burn alert in the reader's language, like every other
// kind; the English summary stays for the channels.
func TestRunnerKeepsABurnAlertsSentenceForTheConsole(t *testing.T) {
	sli := &fakeSLI{counts: map[time.Duration]slo.Counts{
		time.Hour:       burning(30),
		5 * time.Minute: burning(40),
	}}
	h := newHarness(t, []alerting.Rule{burnRule()}, func(o *alerting.RunnerOptions) {
		o.Objectives = &fakeObjectives{objective: burnObjective()}
		o.SLI = sli
	})

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}

	states, _ := h.store.AlertStates(context.Background())
	for _, state := range states {
		if state.Summary == "" {
			t.Errorf("summary is empty, want the English sentence for the channels")
		}
		if state.SummaryPhrase == nil || !strings.HasPrefix(state.SummaryPhrase.Key, "alert.burn") {
			t.Fatalf("phrase = %+v, want an alert.burn sentence", state.SummaryPhrase)
		}
		if state.SummaryPhrase.Args["objective"] != "checkout availability" {
			t.Errorf("args = %v, want the objective named", state.SummaryPhrase.Args)
		}
	}
	if len(states) != 1 {
		t.Fatalf("stored %d states, want 1", len(states))
	}
}

func TestRunnerAsksEachWindowOncePerObjective(t *testing.T) {
	sli := &fakeSLI{counts: map[time.Duration]slo.Counts{}}
	first, second := burnRule(), burnRule()
	second.ID, second.Name = 10, "checkout budget, again"

	h := newHarness(t, []alerting.Rule{first, second}, func(o *alerting.RunnerOptions) {
		o.Objectives = &fakeObjectives{objective: burnObjective()}
		o.SLI = sli
	})

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}

	for window, calls := range sli.calls {
		if calls != 1 {
			t.Fatalf("%v was queried %d times; two rules on one objective must share the evaluation", window, calls)
		}
	}
	// Seven pair windows plus the objective's own 30-day window.
	if len(sli.calls) != 8 {
		t.Fatalf("queried %d distinct windows, want 8", len(sli.calls))
	}
}

func TestRunnerDoesNotFireABurnRuleOnARecoveredIncident(t *testing.T) {
	sli := &fakeSLI{counts: map[time.Duration]slo.Counts{
		time.Hour:       burning(30),  // the hour still remembers it
		5 * time.Minute: burning(0.2), // the last five minutes are clean
	}}
	h := newHarness(t, []alerting.Rule{burnRule()}, func(o *alerting.RunnerOptions) {
		o.Objectives = &fakeObjectives{objective: burnObjective()}
		o.SLI = sli
	})

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}

	if len(h.sender.messages) != 0 {
		t.Fatalf("delivered %d messages; both windows must exceed the factor", len(h.sender.messages))
	}
}

func TestRunnerLeavesABurnRuleVisiblyBrokenWithoutAnSLOSource(t *testing.T) {
	// No Objectives and no SLI: a deployment with SLO rules and no way to read
	// them must not look like a deployment where nothing is burning.
	h := newHarness(t, []alerting.Rule{burnRule()}, nil)

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}

	states, _ := h.store.AlertStates(context.Background())
	if len(states) != 0 {
		t.Fatalf("stored %d states; an unevaluable rule stores nothing and logs instead", len(states))
	}
	if len(h.sender.messages) != 0 {
		t.Fatal("an unevaluable rule must not deliver anything")
	}
}
