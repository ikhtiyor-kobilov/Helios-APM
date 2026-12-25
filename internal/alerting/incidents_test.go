package alerting_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/alerting"
	"github.com/sirius-io/sirius/internal/incident"
	"github.com/sirius-io/sirius/internal/model"
)

// fakeIncidents records what the evaluator asked the tracker to do. The
// tracker's own rules are tested in internal/incident; what matters here is
// that the evaluator calls it at the two moments that matter, with the alert's
// identity and its frozen analysis.
type fakeIncidents struct {
	mu        sync.Mutex
	detected  []incident.Detection
	recovered []string
	// unmeasured are the alerts that ended with nothing measured.
	unmeasured []string
	sweeps     int
	err        error
}

func (f *fakeIncidents) Unmeasured(_ context.Context, fingerprint string, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unmeasured = append(f.unmeasured, fingerprint)
	return f.err
}

func (f *fakeIncidents) CloseOrphans(context.Context, time.Time) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sweeps++
	return 0, f.err
}

func (f *fakeIncidents) Detected(_ context.Context, d incident.Detection) (incident.Incident, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.detected = append(f.detected, d)
	return incident.Incident{ID: int64(len(f.detected))}, f.err
}

func (f *fakeIncidents) Recovered(_ context.Context, fingerprint string, _ time.Time) (incident.Incident, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recovered = append(f.recovered, fingerprint)
	return incident.Incident{}, f.err
}

func (f *fakeIncidents) snapshot() ([]incident.Detection, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]incident.Detection(nil), f.detected...), append([]string(nil), f.recovered...)
}

func TestRunnerOpensAnIncidentWhenAnAlertFires(t *testing.T) {
	incidents := &fakeIncidents{}
	h := newHarness(t, []alerting.Rule{latencyRule()}, func(o *alerting.RunnerOptions) {
		o.Incidents = incidents
		o.RCA = stubAnalyzer{narrative: "payment-api slowed first"}
	})
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 900*time.Millisecond, 100, *h.clock)}

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	detected, _ := incidents.snapshot()
	if len(detected) != 1 {
		t.Fatalf("%d incidents opened, want one", len(detected))
	}
	d := detected[0]
	if d.Fingerprint == "" || d.Service != "checkout" || d.RuleID != 1 {
		t.Fatalf("detection = %+v", d)
	}
	if d.Severity != incident.SeverityCritical {
		t.Fatalf("severity = %q, want the rule's", d.Severity)
	}
	// The analysis frozen onto the alert has to reach the incident: the alert
	// row is overwritten the next time this series breaks, and the incident is
	// what a postmortem reads.
	if !strings.Contains(string(d.Snapshot), "payment-api slowed first") {
		t.Fatalf("snapshot = %s, want the frozen RCA", d.Snapshot)
	}

	// A second tick with the condition still true is the same incident: the
	// evaluator does not call again, because nothing transitioned.
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("second Tick: %v", err)
	}
	if detected, _ := incidents.snapshot(); len(detected) != 1 {
		t.Fatalf("%d incidents after a second identical tick, want one", len(detected))
	}
}

func TestRunnerResolvesTheIncidentWhenTheAlertRecovers(t *testing.T) {
	incidents := &fakeIncidents{}
	h := newHarness(t, []alerting.Rule{latencyRule()}, func(o *alerting.RunnerOptions) {
		o.Incidents = incidents
	})
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 900*time.Millisecond, 100, *h.clock)}
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	h.series.services = []model.ServiceSummary{serviceAt("checkout", 90*time.Millisecond, 100, *h.clock)}
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("second Tick: %v", err)
	}

	detected, recovered := incidents.snapshot()
	if len(recovered) != 1 || recovered[0] != detected[0].Fingerprint {
		t.Fatalf("recovered = %v, want the fingerprint that opened it", recovered)
	}
}

// A service that stopped altogether has no slow calls left. Its incident used to
// close there, at the worst moment of the outage.
func TestAnIncidentStaysOpenUntilAMeasurementShowsTheRecovery(t *testing.T) {
	incidents := &fakeIncidents{}
	h := newHarness(t, []alerting.Rule{latencyRule()}, func(o *alerting.RunnerOptions) {
		o.Incidents = incidents
	})
	tick := func(services ...model.ServiceSummary) {
		t.Helper()
		h.series.services = services
		if err := h.runner.Tick(context.Background()); err != nil {
			t.Fatalf("Tick: %v", err)
		}
		*h.clock = h.clock.Add(time.Minute)
	}

	tick(serviceAt("checkout", 900*time.Millisecond, 100, *h.clock))
	for range 3 {
		tick() // silent
	}
	detected, recovered := incidents.snapshot()
	if len(recovered) != 0 {
		t.Fatalf("recovered = %v while the service is silent, want the incident left open", recovered)
	}
	if len(incidents.unmeasured) != 1 || incidents.unmeasured[0] != detected[0].Fingerprint {
		t.Fatalf("unmeasured = %v, want the timeline told once", incidents.unmeasured)
	}

	tick(serviceAt("checkout", 90*time.Millisecond, 100, *h.clock))
	if _, recovered := incidents.snapshot(); len(recovered) != 1 || recovered[0] != detected[0].Fingerprint {
		t.Fatalf("recovered = %v once the service is back and fast, want its incident closed", recovered)
	}
}

func TestASilencedAlertStillOpensAnIncident(t *testing.T) {
	// A silence says do not tell anybody, not do not record it. An outage
	// during a maintenance window still has a postmortem to write.
	incidents := &fakeIncidents{}
	h := newHarness(t, []alerting.Rule{latencyRule()}, func(o *alerting.RunnerOptions) {
		o.Incidents = incidents
	})
	h.store.silences = []alerting.Silence{{
		ID: 1, Service: "checkout", Reason: "migrating the database", Author: "ikhtiyor",
		StartsAt: h.clock.Add(-time.Hour), EndsAt: h.clock.Add(time.Hour),
	}}
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 900*time.Millisecond, 100, *h.clock)}

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if got := len(h.sender.all()); got != 0 {
		t.Fatalf("%d messages, want none: the alert is silenced", got)
	}
	if detected, _ := incidents.snapshot(); len(detected) != 1 {
		t.Fatalf("%d incidents, want the silenced alert recorded", len(detected))
	}
}

func TestAnIncidentThatCannotBeStoredDoesNotStopTheNotification(t *testing.T) {
	// Losing the story must not lose the page.
	incidents := &fakeIncidents{err: errors.New("the control plane is down")}
	h := newHarness(t, []alerting.Rule{latencyRule()}, func(o *alerting.RunnerOptions) {
		o.Incidents = incidents
	})
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 900*time.Millisecond, 100, *h.clock)}

	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if got := len(h.sender.all()); got != 1 {
		t.Fatalf("%d messages, want the alert delivered anyway", got)
	}
}

func TestNoIncidentTrackerIsAValidDeployment(t *testing.T) {
	h := newHarness(t, []alerting.Rule{latencyRule()}, nil)
	h.series.services = []model.ServiceSummary{serviceAt("checkout", 900*time.Millisecond, 100, *h.clock)}
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if got := len(h.sender.all()); got != 1 {
		t.Fatalf("%d messages, want one", got)
	}
}

func TestRunnerSweepsOrphanedIncidentsEvenWithNoRuleLeft(t *testing.T) {
	// The last rule deleted is the case that matters most: its incident is the
	// one nothing else will ever close.
	incidents := &fakeIncidents{}
	h := newHarness(t, nil, func(o *alerting.RunnerOptions) {
		o.Incidents = incidents
	})
	if err := h.runner.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	incidents.mu.Lock()
	defer incidents.mu.Unlock()
	if incidents.sweeps != 1 {
		t.Fatalf("%d sweeps, want one per tick", incidents.sweeps)
	}
}
