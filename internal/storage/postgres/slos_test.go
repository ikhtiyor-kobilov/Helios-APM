package postgres

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/slo"
)

// fakeRow feeds scanSLO the values a real row would, so the mapping between
// thirteen columns and a struct can be tested without a database.
type fakeRow struct {
	values []any
	err    error
}

func (r fakeRow) Scan(dest ...any) error {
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
		case *int:
			*typed = r.values[i].(int)
		case *float64:
			*typed = r.values[i].(float64)
		case *bool:
			*typed = r.values[i].(bool)
		case *time.Time:
			*typed = r.values[i].(time.Time)
		default:
			return errors.New("unhandled destination type")
		}
	}
	return nil
}

func TestScanSLO_MapsEveryColumn(t *testing.T) {
	now := time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)
	objective, err := scanSLO(fakeRow{values: []any{
		int64(7), "checkout latency", "checkout", "production", "POST /checkout",
		"transaction", "latency", 300, 0.99, 30, true, "manual", now, now,
	}})
	if err != nil {
		t.Fatalf("scanSLO: %v", err)
	}

	if objective.ID != 7 || objective.Name != "checkout latency" || objective.Service != "checkout" {
		t.Fatalf("identity columns landed wrong: %+v", objective)
	}
	if objective.Kind != slo.KindLatency || objective.LatencyThresholdMs != 300 {
		t.Fatalf("kind columns landed wrong: %+v", objective)
	}
	if objective.Target != 0.99 || objective.WindowDays != 30 || !objective.Enabled {
		t.Fatalf("objective columns landed wrong: %+v", objective)
	}
	if objective.Origin != slo.OriginManual {
		t.Fatalf("origin landed wrong: %+v", objective)
	}
	// The subject decides which rollup the budget is counted from, so reading
	// it into the wrong field would silently measure the service instead of
	// the checkout.
	if objective.Subject != slo.SubjectTransaction {
		t.Fatalf("subject landed wrong: %+v", objective)
	}
}

func TestScanSLO_AnOlderRowIsAServiceObjective(t *testing.T) {
	// Rows written before the column existed carry the default, but a database
	// restored from an older dump, or a test double, can still hand back an
	// empty string — and an empty subject must not read as an unknown one.
	now := time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)
	objective, err := scanSLO(fakeRow{values: []any{
		int64(7), "checkout availability", "checkout", "production", "",
		"", "availability", 0, 0.999, 30, true, "manual", now, now,
	}})
	if err != nil {
		t.Fatalf("scanSLO: %v", err)
	}
	if objective.Subject != slo.SubjectService {
		t.Fatalf("subject = %q; an objective that predates the column is about a service", objective.Subject)
	}
}

func TestScanSLO_MissingRowIsNotFound(t *testing.T) {
	// The API turns model.ErrNotFound into a 404; a driver error would become
	// a 500 for a row that simply is not there.
	if _, err := scanSLO(fakeRow{err: pgx.ErrNoRows}); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("err = %v, want model.ErrNotFound", err)
	}
}

func TestNullableID_TurnsTheZeroSentinelIntoNull(t *testing.T) {
	// A rule that watches no objective sends 0; the foreign key has no row 0
	// to point at, so it has to be written as NULL.
	if nullableID(0) != nil || nullableID(-1) != nil {
		t.Fatal("zero and negative must become NULL")
	}
	if got := nullableID(4); got == nil || *got != 4 {
		t.Fatalf("nullableID(4) = %v, want a pointer to 4", got)
	}
}

func TestSLOColumnsMatchTheScanOrder(t *testing.T) {
	// scanSLO reads positionally, so a column added to the list without a
	// destination is a runtime error on every read.
	if got := strings.Count(sloColumns, ",") + 1; got != 14 {
		t.Fatalf("sloColumns lists %d columns; scanSLO expects 14", got)
	}
}
