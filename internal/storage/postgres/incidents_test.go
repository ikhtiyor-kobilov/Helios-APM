package postgres

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/helios-io/helios/internal/incident"
	"github.com/helios-io/helios/internal/model"
)

// incidentRow feeds the scanners the values a real row would. It is separate
// from fakeRow because an incident scans into pointers and byte slices that the
// SLO row never sees.
type incidentRow struct {
	values []any
	err    error
}

func (r incidentRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	if len(dest) != len(r.values) {
		return errors.New("column count mismatch")
	}
	for i, target := range dest {
		switch typed := target.(type) {
		case *int64:
			*typed = r.values[i].(int64)
		case *string:
			*typed = r.values[i].(string)
		case *[]byte:
			raw, _ := r.values[i].([]byte)
			*typed = raw
		case *[]string:
			tags, _ := r.values[i].([]string)
			*typed = tags
		case *time.Time:
			*typed = r.values[i].(time.Time)
		case **time.Time:
			at, _ := r.values[i].(*time.Time)
			*typed = at
		default:
			return errors.New("unhandled destination type")
		}
	}
	return nil
}

func TestScanIncident_MapsEveryColumn(t *testing.T) {
	now := time.Date(2026, 9, 6, 14, 0, 0, 0, time.UTC)
	acked := now.Add(2 * time.Minute)

	one, err := scanIncident(incidentRow{values: []any{
		int64(7), "checkout is timing out", "acknowledged", "critical", "checkout", "production",
		int64(3), "abc123", "p99 above 800ms", []byte(`{"key":"alert.threshold","args":{"metric":"latency_p99"}}`), int64(11), "ikhtiyor",
		[]byte(`{"narrative":"payments slowed first"}`), "8% of checkouts failed", "", "",
		now, &acked, (*time.Time)(nil), (*time.Time)(nil), now, now,
	}})
	if err != nil {
		t.Fatalf("scanIncident: %v", err)
	}

	if one.ID != 7 || one.Title != "checkout is timing out" || one.Fingerprint != "abc123" {
		t.Fatalf("identity columns landed wrong: %+v", one)
	}
	if one.Status != incident.StatusAcknowledged || one.Severity != incident.SeverityCritical {
		t.Fatalf("lifecycle columns landed wrong: %+v", one)
	}
	if one.AlertRuleID != 3 || one.AssigneeID != 11 || one.AssigneeName != "ikhtiyor" {
		t.Fatalf("ownership columns landed wrong: %+v", one)
	}
	if one.AcknowledgedAt == nil || !one.AcknowledgedAt.Equal(acked) || one.ResolvedAt != nil {
		t.Fatalf("stamps landed wrong: %+v", one)
	}
	if !strings.Contains(string(one.RCASnapshot), "payments slowed first") {
		t.Fatalf("snapshot landed wrong: %s", one.RCASnapshot)
	}
	if one.SummaryPhrase == nil || one.SummaryPhrase.Key != "alert.threshold" || one.SummaryPhrase.Args["metric"] != "latency_p99" {
		t.Fatalf("summary phrase landed wrong: %+v", one.SummaryPhrase)
	}
}

func TestScanIncident_EmptySnapshotIsNoSnapshot(t *testing.T) {
	// Carrying "{}" would make the postmortem print an evidence heading with
	// nothing under it.
	now := time.Now().UTC()
	one, err := scanIncident(incidentRow{values: []any{
		int64(1), "declared by hand", "open", "warning", "", "", int64(0), "", "", nil, int64(0), "",
		[]byte("{}"), "", "", "", now, (*time.Time)(nil), (*time.Time)(nil), (*time.Time)(nil), now, now,
	}})
	if err != nil {
		t.Fatalf("scanIncident: %v", err)
	}
	if one.RCASnapshot != nil {
		t.Fatalf("snapshot = %s, want nil", one.RCASnapshot)
	}
	// What a person wrote has no phrase: it is shown as written.
	if one.SummaryPhrase != nil {
		t.Fatalf("summary phrase = %+v, want nil", one.SummaryPhrase)
	}
}

func TestScanIncident_MissingRowIsNotFound(t *testing.T) {
	if _, err := scanIncident(incidentRow{err: pgx.ErrNoRows}); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("err = %v, want model.ErrNotFound", err)
	}
	if _, err := scanIncidentEvent(incidentRow{err: pgx.ErrNoRows}); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("event err = %v, want model.ErrNotFound", err)
	}
	if _, err := scanAnnotation(incidentRow{err: pgx.ErrNoRows}); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("annotation err = %v, want model.ErrNotFound", err)
	}
}

func TestScanIncidentEvent_MapsEveryColumn(t *testing.T) {
	now := time.Date(2026, 9, 6, 14, 20, 0, 0, time.UTC)
	event, err := scanIncidentEvent(incidentRow{values: []any{
		int64(4), int64(7), "comment", "ikhtiyor", "rolled back the deploy", []byte("{}"), now,
	}})
	if err != nil {
		t.Fatalf("scanIncidentEvent: %v", err)
	}
	if event.Kind != incident.EventComment || event.Actor != "ikhtiyor" {
		t.Fatalf("event landed wrong: %+v", event)
	}
	if event.Metadata != nil {
		t.Fatalf("metadata = %s, want nil for an empty object", event.Metadata)
	}
}

func TestScanAnnotation_MapsEveryColumn(t *testing.T) {
	now := time.Date(2026, 9, 6, 14, 0, 0, 0, time.UTC)
	end := now.Add(30 * time.Minute)
	a, err := scanAnnotation(incidentRow{values: []any{
		int64(2), "checkout", "production", "deploy", "rolled back to v41", []string{"release"},
		int64(11), "ikhtiyor", int64(7), now, &end, now,
	}})
	if err != nil {
		t.Fatalf("scanAnnotation: %v", err)
	}
	if a.Kind != "deploy" || a.IncidentID != 7 || len(a.Tags) != 1 {
		t.Fatalf("annotation landed wrong: %+v", a)
	}
	if a.EndsAt == nil || !a.EndsAt.Equal(end) {
		t.Fatalf("ends_at landed wrong: %+v", a.EndsAt)
	}
}

func TestIncidentColumnsMatchTheScanOrder(t *testing.T) {
	// Every scanner reads positionally, so a column added to a list without a
	// destination is a runtime error on every read.
	for _, c := range []struct {
		name    string
		columns string
		want    int
	}{
		{"incidentColumns", incidentColumns, 22},
		{"incidentEventColumns", incidentEventColumns, 7},
		{"annotationColumns", annotationColumns, 12},
	} {
		if got := topLevelColumns(c.columns); got != c.want {
			t.Fatalf("%s lists %d columns; its scanner expects %d", c.name, got, c.want)
		}
	}
}

// topLevelColumns counts the columns a list selects, ignoring the commas
// inside a coalesce() — those separate arguments, not columns.
func topLevelColumns(list string) int {
	count, depth := 1, 0
	for _, r := range list {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				count++
			}
		}
	}
	return count
}

func TestIncidentLimitHasACeiling(t *testing.T) {
	// A console bug asking for a million rows must not be able to ask the
	// control plane for a million rows.
	if incidentLimit(0) != 200 || incidentLimit(-3) != 200 || incidentLimit(100000) != 200 {
		t.Fatal("the default and the ceiling are not applied")
	}
	if incidentLimit(25) != 25 {
		t.Fatal("a reasonable limit was overridden")
	}
}
