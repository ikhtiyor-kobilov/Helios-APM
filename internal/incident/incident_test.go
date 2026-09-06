package incident_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/incident"
	"github.com/helios-io/helios/internal/model"
)

var start = time.Date(2026, 9, 6, 14, 0, 0, 0, time.UTC)

func TestParseStatusRefusesWhatTheSchemaRefuses(t *testing.T) {
	for _, raw := range []string{"open", "acknowledged", "mitigated", "resolved"} {
		if _, err := incident.ParseStatus(raw); err != nil {
			t.Fatalf("ParseStatus(%q) = %v, want nil", raw, err)
		}
	}
	if _, err := incident.ParseStatus("closed"); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("ParseStatus(closed) = %v, want ErrInvalid", err)
	}
	// Not case-folded: the schema stores lower case, so anything else is a bug
	// upstream and hiding it here would keep it hidden.
	if _, err := incident.ParseStatus("Open"); err == nil {
		t.Fatal("ParseStatus(Open) = nil, want an error")
	}
}

func TestForwardTransitionsStampTheirOwnTime(t *testing.T) {
	inc := incident.Incident{ID: 1, Status: incident.StatusOpen, StartedAt: start}

	ack, err := inc.Transition(incident.StatusAcknowledged, start.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("acknowledge: %v", err)
	}
	if ack.AcknowledgedAt == nil || !ack.AcknowledgedAt.Equal(start.Add(2*time.Minute)) {
		t.Fatalf("acknowledged_at = %v, want the transition time", ack.AcknowledgedAt)
	}

	mit, err := ack.Transition(incident.StatusMitigated, start.Add(10*time.Minute))
	if err != nil {
		t.Fatalf("mitigate: %v", err)
	}
	if mit.MitigatedAt == nil || mit.ResolvedAt != nil {
		t.Fatalf("mitigated stamps = %v / %v", mit.MitigatedAt, mit.ResolvedAt)
	}

	res, err := mit.Transition(incident.StatusResolved, start.Add(30*time.Minute))
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if res.ResolvedAt == nil || !res.ResolvedAt.Equal(start.Add(30*time.Minute)) {
		t.Fatalf("resolved_at = %v", res.ResolvedAt)
	}
	// An earlier stamp is not overwritten by a later transition: the timeline
	// says when it was acknowledged, not when it was last touched.
	if !res.AcknowledgedAt.Equal(start.Add(2 * time.Minute)) {
		t.Fatalf("acknowledged_at moved to %v", res.AcknowledgedAt)
	}
}

func TestOpenMayJumpStraightToResolved(t *testing.T) {
	// Nobody acknowledges a five-minute blip before it is over.
	inc := incident.Incident{Status: incident.StatusOpen, StartedAt: start}
	res, err := inc.Transition(incident.StatusResolved, start.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("resolve from open: %v", err)
	}
	if res.AcknowledgedAt != nil {
		t.Fatal("skipping acknowledgement invented an acknowledged_at")
	}
}

func TestReopeningClearsTheResolution(t *testing.T) {
	resolved := incident.Incident{
		Status: incident.StatusResolved, StartedAt: start,
		ResolvedAt: ptr(start.Add(30 * time.Minute)),
	}
	again, err := resolved.Transition(incident.StatusOpen, start.Add(50*time.Minute))
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if again.ResolvedAt != nil {
		t.Fatal("a reopened incident kept resolved_at, so its duration is a lie")
	}
	if again.Status != incident.StatusOpen {
		t.Fatalf("status = %q", again.Status)
	}
}

func TestBackwardsTransitionsAreRefused(t *testing.T) {
	inc := incident.Incident{Status: incident.StatusMitigated, StartedAt: start}
	if _, err := inc.Transition(incident.StatusAcknowledged, start); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("mitigated -> acknowledged = %v, want ErrInvalid", err)
	}
	same := incident.Incident{Status: incident.StatusOpen, StartedAt: start}
	if _, err := same.Transition(incident.StatusOpen, start); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("open -> open = %v, want ErrInvalid", err)
	}
}

func TestDurationIsOpenEndedUntilResolution(t *testing.T) {
	inc := incident.Incident{Status: incident.StatusOpen, StartedAt: start}
	if d := inc.Duration(start.Add(9 * time.Minute)); d != 9*time.Minute {
		t.Fatalf("ongoing duration = %v", d)
	}
	inc.Status, inc.ResolvedAt = incident.StatusResolved, ptr(start.Add(20*time.Minute))
	if d := inc.Duration(start.Add(2 * time.Hour)); d != 20*time.Minute {
		t.Fatalf("resolved duration = %v, want the time it was actually down", d)
	}
}

func TestValidateRequiresATitleAndAKnownSeverity(t *testing.T) {
	inc := incident.Incident{Title: "  ", Severity: incident.SeverityWarning, Status: incident.StatusOpen, StartedAt: start}
	if err := inc.Validate(); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("blank title = %v, want ErrInvalid", err)
	}
	inc.Title = "checkout is timing out"
	inc.Severity = "catastrophic"
	if err := inc.Validate(); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("unknown severity = %v, want ErrInvalid", err)
	}
	inc.Severity = incident.SeverityCritical
	inc.StartedAt = time.Time{}
	if err := inc.Validate(); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("missing started_at = %v, want ErrInvalid", err)
	}
	inc.StartedAt = start
	if err := inc.Validate(); err != nil {
		t.Fatalf("Validate = %v, want nil", err)
	}
}

func TestDetectedEventCarriesTheAlertItCameFrom(t *testing.T) {
	inc := incident.Incident{
		Title: "p99 above 800ms", Fingerprint: "abc123", Severity: incident.SeverityCritical,
		Service: "checkout", StartedAt: start,
	}
	event := incident.DetectedEvent(inc, "p99 is 1.4s over five minutes", start)
	if event.Kind != incident.EventDetected || event.Actor != incident.ActorSystem {
		t.Fatalf("event = %+v", event)
	}
	if event.OccurredAt != start || event.Text == "" {
		t.Fatalf("event = %+v", event)
	}
}

func TestStatusEventNamesWhoMovedIt(t *testing.T) {
	event := incident.StatusEvent(incident.StatusOpen, incident.StatusMitigated, "ikhtiyor", start)
	if event.Kind != incident.EventStatus {
		t.Fatalf("kind = %q", event.Kind)
	}
	if event.Actor != "ikhtiyor" {
		t.Fatalf("actor = %q", event.Actor)
	}
	var meta map[string]string
	if err := json.Unmarshal(event.Metadata, &meta); err != nil {
		t.Fatalf("metadata: %v", err)
	}
	if meta["from"] != "open" || meta["to"] != "mitigated" {
		t.Fatalf("metadata = %v, want both ends of the move", meta)
	}
}

func TestCommentEventRefusesAnEmptyComment(t *testing.T) {
	if _, err := incident.CommentEvent("  \n ", "ikhtiyor", start); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("blank comment = %v, want ErrInvalid", err)
	}
	event, err := incident.CommentEvent("  rolled back the deploy  ", "ikhtiyor", start)
	if err != nil {
		t.Fatalf("CommentEvent: %v", err)
	}
	if event.Text != "rolled back the deploy" {
		t.Fatalf("text = %q, want it trimmed", event.Text)
	}
}

func ptr[T any](v T) *T { return &v }
