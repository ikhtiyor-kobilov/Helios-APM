// Package incident is the lifecycle of an outage: what state it is in, who
// moved it there, and the chronology that becomes the postmortem.
//
// It holds no storage and no HTTP. The rules about which move is allowed are
// here rather than in the handlers because there are four ways into an incident
// — the evaluator, the API, a callback from a chat message, and the console —
// and a rule enforced in three of them is a rule.
package incident

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Status is where an incident is in its life. The four values are the phase-0
// CHECK constraint on incidents.status.
type Status string

const (
	// StatusOpen is detected and nobody has said they are looking.
	StatusOpen Status = "open"
	// StatusAcknowledged is a human having taken it.
	StatusAcknowledged Status = "acknowledged"
	// StatusMitigated is the customer impact being over while the cause is
	// not. It is a separate status because that gap is where most of the
	// useful postmortem detail is written.
	StatusMitigated Status = "mitigated"
	// StatusResolved is done.
	StatusResolved Status = "resolved"
)

// Severity mirrors alerting.Severity by value, not by import: the evaluator
// depends on this package, so depending back would be a cycle. Both are the
// same three strings the schema allows.
type Severity string

const (
	SeverityInfo     Severity = "info"
	SeverityWarning  Severity = "warning"
	SeverityCritical Severity = "critical"
)

// ActorSystem is the author of everything the evaluator writes. It is a
// display name rather than a user reference for the same reason every actor is
// — see Event.
const ActorSystem = "helios"

// rank orders the lifecycle so a move can be checked without listing pairs.
var rank = map[Status]int{StatusOpen: 0, StatusAcknowledged: 1, StatusMitigated: 2, StatusResolved: 3}

// ParseStatus turns a stored or submitted string into a Status.
//
// It does not case-fold: the schema stores lower case, so anything else came
// from a caller that should be corrected rather than accommodated.
func ParseStatus(raw string) (Status, error) {
	s := Status(raw)
	if _, ok := rank[s]; !ok {
		return "", fmt.Errorf("%w: unknown incident status %q", model.ErrInvalid, raw)
	}
	return s, nil
}

// ParseSeverity refuses anything the schema's CHECK constraint would.
func ParseSeverity(raw string) (Severity, error) {
	switch Severity(raw) {
	case SeverityInfo, SeverityWarning, SeverityCritical:
		return Severity(raw), nil
	}
	return "", fmt.Errorf("%w: unknown severity %q", model.ErrInvalid, raw)
}

// Incident is one outage.
type Incident struct {
	ID          int64
	Title       string
	Status      Status
	Severity    Severity
	Service     string
	Environment string

	// AlertRuleID and Fingerprint are empty for an incident declared by hand.
	// The fingerprint is what deduplicates a re-firing alert onto the incident
	// that is already open for it.
	AlertRuleID int64
	Fingerprint string

	// Summary is the one line a list shows: the alert's own summary when the
	// evaluator opened it, and whatever the declarer wrote when a human did.
	Summary string
	// SummaryPhrase is Summary in catalogue form, so the console can say it in
	// the reader's language. Nil for a declared incident: what a person wrote
	// is shown as written.
	SummaryPhrase *model.Phrase

	AssigneeID   int64
	AssigneeName string

	// RCASnapshot is the analysis as it stood at detection, frozen. The spans
	// it was computed from age out in days and a postmortem is read for years,
	// so this is the only copy that will still exist when it is needed.
	RCASnapshot json.RawMessage

	// Impact, RootCause and Lessons are the operator's own writing. They are
	// columns rather than one free-text blob because the postmortem export
	// gives each its own heading, and because "which incidents have no root
	// cause written yet" is a question worth being able to ask.
	Impact    string
	RootCause string
	Lessons   string

	StartedAt      time.Time
	AcknowledgedAt *time.Time
	MitigatedAt    *time.Time
	ResolvedAt     *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Validate refuses what the table would refuse, and a little more: a title is
// required because a list of untitled incidents is a list nobody can triage.
func (i Incident) Validate() error {
	if strings.TrimSpace(i.Title) == "" {
		return fmt.Errorf("%w: an incident needs a title", model.ErrInvalid)
	}
	if _, err := ParseSeverity(string(i.Severity)); err != nil {
		return err
	}
	if _, err := ParseStatus(string(i.Status)); err != nil {
		return err
	}
	if i.StartedAt.IsZero() {
		return fmt.Errorf("%w: an incident needs a start time", model.ErrInvalid)
	}
	return nil
}

// Transition moves the incident and stamps the timestamp that move implies.
//
// Forward moves may skip a status — nobody acknowledges a five-minute blip
// before it is over — and a resolved incident may be reopened, because a
// problem that returns twenty minutes later is the same problem and splitting
// it into two incidents splits its evidence. Every other backwards move is
// refused: it is a mis-click, and what was tried is already in the timeline.
func (i Incident) Transition(to Status, at time.Time) (Incident, error) {
	if _, err := ParseStatus(string(to)); err != nil {
		return i, err
	}
	if to == i.Status {
		return i, fmt.Errorf("%w: the incident is already %s", model.ErrInvalid, to)
	}

	switch {
	case to == StatusOpen && i.Status == StatusResolved:
		// Reopened. The resolution stamp goes, or Duration would report the
		// length of the first half as the length of the whole thing.
		i.ResolvedAt = nil
	case rank[to] < rank[i.Status]:
		return i, fmt.Errorf("%w: an incident cannot go from %s back to %s", model.ErrInvalid, i.Status, to)
	}

	stamp := at.UTC()
	switch to {
	case StatusAcknowledged:
		if i.AcknowledgedAt == nil {
			i.AcknowledgedAt = &stamp
		}
	case StatusMitigated:
		if i.MitigatedAt == nil {
			i.MitigatedAt = &stamp
		}
	case StatusResolved:
		i.ResolvedAt = &stamp
	}
	i.Status = to
	i.UpdatedAt = stamp
	return i, nil
}

// Duration is how long it was, or has been, happening.
func (i Incident) Duration(now time.Time) time.Duration {
	if i.ResolvedAt != nil {
		return i.ResolvedAt.Sub(i.StartedAt)
	}
	return now.Sub(i.StartedAt)
}

// Acknowledged reports whether anybody has said they are looking at it. The
// stamp rather than the status, so a mitigated incident nobody acknowledged
// does not claim it was.
func (i Incident) Acknowledged() bool { return i.AcknowledgedAt != nil }

// EventKind says what a timeline row is.
//
// Comments, status changes and assignments share one table: a postmortem reads
// one chronology, and three tables joined on a timestamp is that chronology
// rebuilt on every read.
type EventKind string

const (
	EventDetected EventKind = "detected"
	EventStatus   EventKind = "status"
	EventAssigned EventKind = "assigned"
	EventComment  EventKind = "comment"
	// EventAlert is the same alert firing again while the incident is still
	// open. It appends here instead of opening a second incident.
	EventAlert EventKind = "alert"
	// EventNote is written by the system for anything that is not one of the
	// above — a snapshot refresh, an annotation linked in.
	EventNote EventKind = "note"
)

// Event is one row of the timeline.
type Event struct {
	ID         int64
	IncidentID int64
	Kind       EventKind
	// Actor is a display name copied at write time, not a user reference. A
	// postmortem read next year must still say who did what, and a foreign key
	// to a user row that may be deleted cannot promise that.
	Actor      string
	Text       string
	Metadata   json.RawMessage
	OccurredAt time.Time
}

// DetectedEvent is the first row of every incident the evaluator opens.
func DetectedEvent(i Incident, summary string, at time.Time) Event {
	text := summary
	if strings.TrimSpace(text) == "" {
		text = i.Title
	}
	meta, _ := json.Marshal(map[string]string{
		"fingerprint": i.Fingerprint,
		"service":     i.Service,
		"severity":    string(i.Severity),
	})
	return Event{
		Kind: EventDetected, Actor: ActorSystem, Text: text,
		Metadata: meta, OccurredAt: at.UTC(),
	}
}

// StatusEvent records a move, both ends of it. The "from" is what makes a
// timeline readable: "resolved" alone does not say whether it was mitigated
// first.
func StatusEvent(from, to Status, actor string, at time.Time) Event {
	meta, _ := json.Marshal(map[string]string{"from": string(from), "to": string(to)})
	return Event{
		Kind:     EventStatus,
		Actor:    actorOr(actor),
		Text:     fmt.Sprintf("status changed from %s to %s", from, to),
		Metadata: meta, OccurredAt: at.UTC(),
	}
}

// AssignedEvent records who now owns it. An empty name is an unassignment,
// which is worth a row of its own: an incident nobody owns is the state that
// most needs to be visible.
func AssignedEvent(to, actor string, at time.Time) Event {
	text := "assigned to " + to
	if strings.TrimSpace(to) == "" {
		text = "unassigned"
	}
	meta, _ := json.Marshal(map[string]string{"assignee": to})
	return Event{Kind: EventAssigned, Actor: actorOr(actor), Text: text, Metadata: meta, OccurredAt: at.UTC()}
}

// CommentEvent is what a human writes during the outage.
func CommentEvent(text, actor string, at time.Time) (Event, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return Event{}, fmt.Errorf("%w: a comment needs text", model.ErrInvalid)
	}
	return Event{Kind: EventComment, Actor: actorOr(actor), Text: trimmed, OccurredAt: at.UTC()}, nil
}

// AlertEvent is the same alert firing again inside an incident that is open.
func AlertEvent(summary string, at time.Time) Event {
	return Event{Kind: EventAlert, Actor: ActorSystem, Text: summary, OccurredAt: at.UTC()}
}

func actorOr(actor string) string {
	if strings.TrimSpace(actor) == "" {
		return ActorSystem
	}
	return strings.TrimSpace(actor)
}

// Filter is what a list asks for.
//
// It lives here rather than in the store because the API, the console's default
// view and PostgreSQL all have to agree on what "the incidents worth looking
// at" means.
type Filter struct {
	// Statuses empty means every status. The console's default is the three
	// unresolved ones: a list led by last quarter's resolved incidents is not
	// a list anybody triages from.
	Statuses []Status
	Service  string
	// Services is the caller's visibility scope. Nil is unscoped; an empty
	// non-nil slice means nothing is visible.
	Services []string
	Limit    int
}

// UnresolvedStatuses is the console's default filter.
func UnresolvedStatuses() []Status {
	return []Status{StatusOpen, StatusAcknowledged, StatusMitigated}
}
