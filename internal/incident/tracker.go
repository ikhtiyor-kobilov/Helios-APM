package incident

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/sirius-io/sirius/internal/model"
)

// The bridge from alerting to incidents.
//
// It is here rather than in the evaluator because the rule it enforces is a
// rule about incidents: one open incident per alert, and a re-fire joins the
// one that is open instead of starting a second. The evaluator only knows that
// something started or stopped.

// Store is the persistence a Tracker needs. Declared here, like every other
// store interface in this codebase, so the tracker is tested against a fake and
// PostgreSQL satisfies it without knowing it exists.
type Store interface {
	OpenIncidentByFingerprint(ctx context.Context, fingerprint string) (Incident, error)
	CreateIncident(ctx context.Context, one Incident, first Event) (Incident, error)
	UpdateIncident(ctx context.Context, one Incident) (Incident, error)
	AppendEvent(ctx context.Context, incidentID int64, event Event) (Event, error)
	// OrphanedIncidents is every unresolved incident an alert opened whose
	// alert no longer exists, or whose service is retired and not failing.
	OrphanedIncidents(ctx context.Context) ([]Incident, error)
}

// Detection is an alert that has just started firing.
type Detection struct {
	Fingerprint string
	RuleID      int64
	Title       string
	Summary     string
	// SummaryPhrase is Summary in catalogue form, nil where it has none. It is
	// kept on the timeline row so the console can say it in the reader's
	// language; Summary stays the English text the API and the logs show.
	SummaryPhrase *model.Phrase
	Service       string
	Environment   string
	Severity      Severity
	// Snapshot is the RCA output frozen at this moment. It is stored on the
	// incident, not only on the alert row, because the alert row is overwritten
	// the next time the same series breaks.
	Snapshot json.RawMessage
	At       time.Time
}

// Tracker opens and closes incidents on behalf of the evaluator.
type Tracker struct {
	store  Store
	logger *slog.Logger
}

func NewTracker(store Store, logger *slog.Logger) *Tracker {
	if logger == nil {
		logger = slog.Default()
	}
	return &Tracker{store: store, logger: logger}
}

// Detected opens an incident for an alert, or joins the one already open.
//
// The re-fire case is not an edge case: an alert that flaps between firing and
// resolved every few minutes would otherwise produce an incident per flap, and
// the story of the outage would be spread across a dozen of them.
func (t *Tracker) Detected(ctx context.Context, d Detection) (Incident, error) {
	if d.Fingerprint == "" {
		return Incident{}, fmt.Errorf("%w: a detected incident needs the alert's fingerprint", model.ErrInvalid)
	}
	if existing, err := t.store.OpenIncidentByFingerprint(ctx, d.Fingerprint); err == nil {
		return t.rejoin(ctx, existing, d)
	} else if !errors.Is(err, model.ErrNotFound) {
		return Incident{}, err
	}

	one := Incident{
		Title:       d.title(),
		Status:      StatusOpen,
		Severity:    d.severity(),
		Service:     d.Service,
		Environment: d.Environment,
		AlertRuleID: d.RuleID,
		Fingerprint: d.Fingerprint,
		Summary:     d.Summary,
		RCASnapshot: d.Snapshot,
		// The list shows the summary, so it needs the phrase as much as the
		// timeline row does.
		SummaryPhrase: d.SummaryPhrase,
		StartedAt:     d.At.UTC(),
	}
	first := annotate(DetectedEvent(one, d.Summary, d.At), map[string]string{"phrase": phraseJSON(d.SummaryPhrase)})
	created, err := t.store.CreateIncident(ctx, one, first)
	if errors.Is(err, model.ErrConflict) {
		// Another evaluator won the race the partial unique index arbitrates.
		// Both ticks saw the same alert start, so joining the winner's incident
		// is the correct outcome, not a retry of the insert.
		existing, lookupErr := t.store.OpenIncidentByFingerprint(ctx, d.Fingerprint)
		if lookupErr != nil {
			return Incident{}, lookupErr
		}
		return t.rejoin(ctx, existing, d)
	}
	return created, err
}

// rejoin appends the re-fire to an incident that is already open.
func (t *Tracker) rejoin(ctx context.Context, existing Incident, d Detection) (Incident, error) {
	summary := d.Summary
	if summary == "" {
		summary = d.title()
	}
	refired := annotate(AlertEvent("the alert fired again: "+summary, d.At), map[string]string{
		"reason": "refired", "summary": summary, "phrase": phraseJSON(d.SummaryPhrase),
	})
	if _, err := t.store.AppendEvent(ctx, existing.ID, refired); err != nil {
		return Incident{}, err
	}
	return existing, nil
}

// Recovered resolves the incident an alert opened.
//
// An incident a human has been writing in is resolved too: the alert stopping
// is the fact, and somebody who disagrees reopens it. Leaving it open on the
// grounds that a person touched it would fill the list with incidents whose
// problem ended hours ago.
func (t *Tracker) Recovered(ctx context.Context, fingerprint string, at time.Time) (Incident, error) {
	existing, err := t.store.OpenIncidentByFingerprint(ctx, fingerprint)
	switch {
	case errors.Is(err, model.ErrNotFound):
		// Nothing to close: the incident was resolved by hand, or this build
		// started tracking incidents after the alert had already fired.
		return Incident{}, nil
	case err != nil:
		return Incident{}, err
	}

	return t.resolve(ctx, existing, at, "the alert recovered, so the incident was resolved", "alert_recovered")
}

// Unmeasured says on the timeline why the incident is still open after its
// alert ended: there was nothing to measure, which a service that stopped
// altogether looks like too. Recovered closes it once a measurement can.
func (t *Tracker) Unmeasured(ctx context.Context, fingerprint string, at time.Time) error {
	existing, err := t.store.OpenIncidentByFingerprint(ctx, fingerprint)
	if errors.Is(err, model.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = t.store.AppendEvent(ctx, existing.ID, annotate(
		AlertEvent("the alert can no longer be measured, so the incident stays open until it is measured healthy", at),
		map[string]string{"reason": "unmeasured"}))
	return err
}

// CloseOrphans resolves the incidents whose alert is gone, or whose service was
// retired: nothing will ever measure either again.
//
// Deleting a rule, by hand or by purging its service, deletes its alert, and
// with it the only thing that would ever have called Recovered. Without this
// sweep such an incident stays open forever and the list leads with outages
// that ended weeks ago. It is a sweep rather than a hook on each delete
// because there is more than one way to delete a rule, and the next one will
// not remember.
func (t *Tracker) CloseOrphans(ctx context.Context, at time.Time) (int, error) {
	orphans, err := t.store.OrphanedIncidents(ctx)
	if err != nil {
		return 0, err
	}
	closed := 0
	for _, orphan := range orphans {
		if _, err := t.resolve(ctx, orphan, at, "the rule behind this incident was deleted or its service retired, so the incident was resolved", "alert_removed"); err != nil {
			return closed, err
		}
		closed++
	}
	return closed, nil
}

func (t *Tracker) resolve(ctx context.Context, existing Incident, at time.Time, text, reason string) (Incident, error) {
	resolved, err := existing.Transition(StatusResolved, at)
	if err != nil {
		return Incident{}, err
	}
	saved, err := t.store.UpdateIncident(ctx, resolved)
	if err != nil {
		return Incident{}, err
	}
	event := StatusEvent(existing.Status, StatusResolved, ActorSystem, at)
	event.Text = text
	event = annotate(event, map[string]string{"reason": reason})
	if _, err := t.store.AppendEvent(ctx, saved.ID, event); err != nil {
		return Incident{}, err
	}
	return saved, nil
}

// annotate adds keys to a system row's metadata. Its text is English, for
// the API and the logs; the keys are what lets the console say the row in the
// reader's language. An empty value is left out.
func annotate(event Event, pairs map[string]string) Event {
	meta := map[string]string{}
	if len(event.Metadata) > 0 {
		if err := json.Unmarshal(event.Metadata, &meta); err != nil {
			return event
		}
	}
	for key, value := range pairs {
		if value != "" {
			meta[key] = value
		}
	}
	if encoded, err := json.Marshal(meta); err == nil {
		event.Metadata = encoded
	}
	return event
}

// phraseJSON is a phrase as one metadata value, or "" for none.
func phraseJSON(phrase *model.Phrase) string {
	if phrase == nil {
		return ""
	}
	encoded, err := json.Marshal(phrase)
	if err != nil {
		return ""
	}
	return string(encoded)
}

func (d Detection) title() string {
	if d.Title != "" {
		return d.Title
	}
	if d.Service != "" {
		return d.Service + ": " + d.Summary
	}
	return d.Summary
}

func (d Detection) severity() Severity {
	if _, err := ParseSeverity(string(d.Severity)); err != nil {
		// A rule with a severity this build does not know still deserves an
		// incident; warning is the value the schema defaults to.
		return SeverityWarning
	}
	return d.Severity
}
