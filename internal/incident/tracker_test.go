package incident_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/incident"
	"github.com/sirius-io/sirius/internal/model"
)

// memoryStore is the tracker's store, in a map. The partial unique index is
// modelled explicitly: that constraint is the whole point of the fingerprint.
type memoryStore struct {
	next      int64
	incidents map[int64]incident.Incident
	events    map[int64][]incident.Event
	// conflictOnce makes the first insert lose the race, so the branch that
	// joins the winner's incident is exercised.
	conflictOnce bool
	createCalls  int
	// alertGone is the fingerprints whose alert no longer exists.
	alertGone []string
}

func newMemoryStore() *memoryStore {
	return &memoryStore{incidents: map[int64]incident.Incident{}, events: map[int64][]incident.Event{}}
}

func (m *memoryStore) OpenIncidentByFingerprint(_ context.Context, fingerprint string) (incident.Incident, error) {
	for _, one := range m.incidents {
		if one.Fingerprint == fingerprint && one.Status != incident.StatusResolved {
			return one, nil
		}
	}
	return incident.Incident{}, model.ErrNotFound
}

func (m *memoryStore) CreateIncident(_ context.Context, one incident.Incident, first incident.Event) (incident.Incident, error) {
	m.createCalls++
	if m.conflictOnce {
		m.conflictOnce = false
		// The winner of the race, stored by "the other evaluator".
		m.next++
		one.ID = m.next
		m.incidents[one.ID] = one
		return incident.Incident{}, model.ErrConflict
	}
	if err := one.Validate(); err != nil {
		return incident.Incident{}, err
	}
	m.next++
	one.ID = m.next
	m.incidents[one.ID] = one
	if first.Kind != "" {
		m.events[one.ID] = append(m.events[one.ID], first)
	}
	return one, nil
}

// OrphanedIncidents is what the database answers by joining alert_state:
// here the test names the fingerprints whose alert is gone.
func (m *memoryStore) OrphanedIncidents(_ context.Context) ([]incident.Incident, error) {
	var out []incident.Incident
	for _, one := range m.incidents {
		if one.Status != incident.StatusResolved && slices.Contains(m.alertGone, one.Fingerprint) {
			out = append(out, one)
		}
	}
	return out, nil
}

func (m *memoryStore) UpdateIncident(_ context.Context, one incident.Incident) (incident.Incident, error) {
	if _, ok := m.incidents[one.ID]; !ok {
		return incident.Incident{}, model.ErrNotFound
	}
	m.incidents[one.ID] = one
	return one, nil
}

func (m *memoryStore) AppendEvent(_ context.Context, id int64, event incident.Event) (incident.Event, error) {
	if _, ok := m.incidents[id]; !ok {
		return incident.Event{}, model.ErrNotFound
	}
	event.IncidentID = id
	m.events[id] = append(m.events[id], event)
	return event, nil
}

func detection() incident.Detection {
	return incident.Detection{
		Fingerprint: "abc123", RuleID: 3, Title: "checkout p99 above 800ms",
		Summary: "p99 is 1.4s", Service: "checkout", Environment: "production",
		Severity: incident.SeverityCritical, At: start,
	}
}

func TestDetectedOpensAnIncidentWithItsFirstTimelineRow(t *testing.T) {
	store := newMemoryStore()
	tracker := incident.NewTracker(store, nil)

	one, err := tracker.Detected(context.Background(), detection())
	if err != nil {
		t.Fatalf("Detected: %v", err)
	}
	if one.Status != incident.StatusOpen || one.Fingerprint != "abc123" || one.AlertRuleID != 3 {
		t.Fatalf("incident = %+v", one)
	}
	events := store.events[one.ID]
	if len(events) != 1 || events[0].Kind != incident.EventDetected {
		t.Fatalf("timeline = %+v, want one detected row", events)
	}
}

func TestASecondFiringJoinsTheOpenIncident(t *testing.T) {
	store := newMemoryStore()
	tracker := incident.NewTracker(store, nil)
	ctx := context.Background()

	first, err := tracker.Detected(ctx, detection())
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	again := detection()
	again.At = start.Add(10 * time.Minute)
	second, err := tracker.Detected(ctx, again)
	if err != nil {
		t.Fatalf("second: %v", err)
	}

	if second.ID != first.ID {
		t.Fatalf("a flapping alert opened a second incident (%d then %d)", first.ID, second.ID)
	}
	if len(store.incidents) != 1 {
		t.Fatalf("stored %d incidents, want 1", len(store.incidents))
	}
	events := store.events[first.ID]
	if len(events) != 2 || events[1].Kind != incident.EventAlert {
		t.Fatalf("timeline = %+v, want the re-fire appended", events)
	}
}

func TestARaceLostToAnotherEvaluatorJoinsTheWinner(t *testing.T) {
	store := newMemoryStore()
	store.conflictOnce = true
	tracker := incident.NewTracker(store, nil)

	one, err := tracker.Detected(context.Background(), detection())
	if err != nil {
		t.Fatalf("Detected: %v", err)
	}
	if one.ID == 0 {
		t.Fatal("the losing tick returned no incident")
	}
	if store.createCalls != 1 {
		t.Fatalf("create was called %d times; the loser must not retry the insert", store.createCalls)
	}
	if len(store.incidents) != 1 {
		t.Fatalf("stored %d incidents, want the winner's only one", len(store.incidents))
	}
}

func TestDetectedRefusesAnAlertWithNoFingerprint(t *testing.T) {
	tracker := incident.NewTracker(newMemoryStore(), nil)
	d := detection()
	d.Fingerprint = ""
	if _, err := tracker.Detected(context.Background(), d); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestDetectedFallsBackToASeverityTheSchemaAllows(t *testing.T) {
	store := newMemoryStore()
	tracker := incident.NewTracker(store, nil)
	d := detection()
	d.Severity = "page-everyone"

	one, err := tracker.Detected(context.Background(), d)
	if err != nil {
		t.Fatalf("Detected: %v", err)
	}
	if one.Severity != incident.SeverityWarning {
		t.Fatalf("severity = %q, want the schema's default", one.Severity)
	}
}

func TestRecoveredResolvesAndSaysWhy(t *testing.T) {
	store := newMemoryStore()
	tracker := incident.NewTracker(store, nil)
	ctx := context.Background()

	opened, err := tracker.Detected(ctx, detection())
	if err != nil {
		t.Fatalf("Detected: %v", err)
	}
	resolved, err := tracker.Recovered(ctx, "abc123", start.Add(30*time.Minute))
	if err != nil {
		t.Fatalf("Recovered: %v", err)
	}
	if resolved.Status != incident.StatusResolved || resolved.ResolvedAt == nil {
		t.Fatalf("incident = %+v", resolved)
	}
	events := store.events[opened.ID]
	if len(events) != 2 || events[1].Kind != incident.EventStatus {
		t.Fatalf("timeline = %+v, want a status row", events)
	}
	if events[1].Actor != incident.ActorSystem {
		t.Fatalf("actor = %q, want the system", events[1].Actor)
	}
}

func TestAnAlertThatCanNoLongerBeMeasuredLeavesItsIncidentOpen(t *testing.T) {
	store := newMemoryStore()
	tracker := incident.NewTracker(store, nil)
	ctx := context.Background()
	opened, err := tracker.Detected(ctx, detection())
	if err != nil {
		t.Fatalf("Detected: %v", err)
	}
	if err := tracker.Unmeasured(ctx, "abc123", start.Add(time.Hour)); err != nil {
		t.Fatalf("Unmeasured: %v", err)
	}
	if got := store.incidents[opened.ID].Status; got != incident.StatusOpen {
		t.Fatalf("status = %q, want open: silence is not a recovery", got)
	}
	events := store.events[opened.ID]
	var meta map[string]string
	if err := json.Unmarshal(events[len(events)-1].Metadata, &meta); err != nil {
		t.Fatalf("metadata: %v", err)
	}
	if len(events) != 2 || meta["reason"] != "unmeasured" {
		t.Fatalf("timeline = %+v, want a row saying why it is still open", events)
	}
	// Closed by hand already: nothing to write.
	if err := tracker.Unmeasured(ctx, "another", start); err != nil {
		t.Fatalf("Unmeasured with nothing open: %v", err)
	}
}

func TestRecoveredWithNothingOpenIsNotAnError(t *testing.T) {
	// The incident was resolved by hand, or this build began tracking after
	// the alert had already fired. Neither is a failure worth logging as one.
	tracker := incident.NewTracker(newMemoryStore(), nil)
	one, err := tracker.Recovered(context.Background(), "abc123", start)
	if err != nil {
		t.Fatalf("Recovered: %v", err)
	}
	if one.ID != 0 {
		t.Fatalf("incident = %+v, want the zero value", one)
	}
}

// The text of a system row is English, for the API and the logs. What the
// console needs to say it in the reader's language goes in the metadata: the
// alert's summary as a catalogue phrase, and why a row was written.
func TestSystemRowsCarryWhatTheConsoleNeedsToSayThem(t *testing.T) {
	store := newMemoryStore()
	tracker := incident.NewTracker(store, nil)
	ctx := context.Background()

	d := detection()
	d.SummaryPhrase = model.Say("alert.threshold", "metric", "latency_p99")
	opened, err := tracker.Detected(ctx, d)
	if err != nil {
		t.Fatalf("Detected: %v", err)
	}
	if _, err := tracker.Detected(ctx, d); err != nil {
		t.Fatalf("again: %v", err)
	}
	if _, err := tracker.Recovered(ctx, "abc123", start.Add(time.Hour)); err != nil {
		t.Fatalf("Recovered: %v", err)
	}

	// The list reads the incident row, not its timeline, so the row carries
	// the phrase too.
	if opened.SummaryPhrase == nil || opened.SummaryPhrase.Key != "alert.threshold" {
		t.Fatalf("incident summary phrase = %+v, want alert.threshold", opened.SummaryPhrase)
	}

	events := store.events[opened.ID]
	if len(events) != 3 {
		t.Fatalf("timeline = %+v, want detected, refired, recovered", events)
	}
	want := []map[string]string{
		{"phrase": `{"key":"alert.threshold","args":{"metric":"latency_p99"}}`},
		{"reason": "refired", "summary": "p99 is 1.4s", "phrase": `{"key":"alert.threshold","args":{"metric":"latency_p99"}}`},
		{"reason": "alert_recovered", "from": "open", "to": "resolved"},
	}
	for i, pairs := range want {
		var meta map[string]string
		if err := json.Unmarshal(events[i].Metadata, &meta); err != nil {
			t.Fatalf("event %d metadata %q: %v", i, events[i].Metadata, err)
		}
		for key, value := range pairs {
			if meta[key] != value {
				t.Errorf("event %d (%s) %s = %q, want %q", i, events[i].Kind, key, meta[key], value)
			}
		}
	}
}

func TestCloseOrphansResolvesOnlyTheIncidentsWhoseAlertIsGone(t *testing.T) {
	store := newMemoryStore()
	tracker := incident.NewTracker(store, nil)
	ctx := context.Background()

	kept := detection()
	gone := detection()
	gone.Fingerprint = "deleted-rule"
	keptIncident, err := tracker.Detected(ctx, kept)
	if err != nil {
		t.Fatalf("Detected: %v", err)
	}
	goneIncident, err := tracker.Detected(ctx, gone)
	if err != nil {
		t.Fatalf("Detected: %v", err)
	}
	store.alertGone = []string{"deleted-rule"}

	closed, err := tracker.CloseOrphans(ctx, start.Add(time.Hour))
	if err != nil {
		t.Fatalf("CloseOrphans: %v", err)
	}
	if closed != 1 {
		t.Fatalf("closed %d, want only the incident whose alert is gone", closed)
	}
	if store.incidents[keptIncident.ID].Status == incident.StatusResolved {
		t.Error("an incident whose alert still exists was resolved")
	}
	if store.incidents[goneIncident.ID].Status != incident.StatusResolved {
		t.Fatal("an incident nothing can ever close again was left open")
	}
	events := store.events[goneIncident.ID]
	var meta map[string]string
	if err := json.Unmarshal(events[len(events)-1].Metadata, &meta); err != nil {
		t.Fatalf("metadata: %v", err)
	}
	if meta["reason"] != "alert_removed" {
		t.Errorf("reason = %q, want alert_removed so the timeline says why", meta["reason"])
	}

	// Nothing left: a second sweep is a no-op.
	if closed, _ := tracker.CloseOrphans(ctx, start.Add(2*time.Hour)); closed != 0 {
		t.Errorf("second sweep closed %d", closed)
	}
}
