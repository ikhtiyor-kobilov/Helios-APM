package migrate

import (
	"context"
	"fmt"
)

// Driver is the small backend-specific surface Apply needs. ClickHouse and
// PostgreSQL implement it differently but share every rule enforced below.
type Driver interface {
	// EnsureVersionTable creates the bookkeeping table if it is absent.
	EnsureVersionTable(ctx context.Context) error
	// AppliedVersions returns version -> checksum for everything already run.
	AppliedVersions(ctx context.Context) (map[int]string, error)
	// Exec runs a single DDL statement.
	Exec(ctx context.Context, statement string) error
	// RecordApplied marks a migration as done. Called only after every
	// statement in it succeeded.
	RecordApplied(ctx context.Context, m Migration) error
}

// Apply runs the migrations that have not been applied yet, in version order,
// and returns the versions it ran.
//
// Neither backend gives us a DDL transaction, so a migration that fails midway
// leaves the schema partially advanced and is NOT recorded. Migrations must
// therefore be individually idempotent; re-running a partially applied one is
// the recovery path.
func Apply(ctx context.Context, d Driver, migrations []Migration) ([]int, error) {
	if err := d.EnsureVersionTable(ctx); err != nil {
		return nil, fmt.Errorf("ensure migration table: %w", err)
	}

	applied, err := d.AppliedVersions(ctx)
	if err != nil {
		return nil, fmt.Errorf("read applied migrations: %w", err)
	}

	// A migration is out of order when a later version is already applied.
	// Running it now would execute against a schema it was never written for.
	maxApplied := 0
	for v := range applied {
		if v > maxApplied {
			maxApplied = v
		}
	}

	var ran []int
	for _, m := range migrations {
		label := fmt.Sprintf("%03d_%s", m.Version, m.Name)

		if recorded, ok := applied[m.Version]; ok {
			if recorded != m.Checksum() {
				return ran, fmt.Errorf(
					"migration %s was edited after being applied: checksum %s on disk, %s in the database",
					label, m.Checksum(), recorded)
			}
			continue
		}

		if m.Version < maxApplied {
			return ran, fmt.Errorf(
				"migration %s is out of order: version %d is not applied but %d already is",
				label, m.Version, maxApplied)
		}

		for i, stmt := range m.Statements {
			if err := d.Exec(ctx, stmt); err != nil {
				return ran, fmt.Errorf("migration %s statement %d: %w", label, i+1, err)
			}
		}

		if err := d.RecordApplied(ctx, m); err != nil {
			return ran, fmt.Errorf("record migration %s: %w", label, err)
		}
		ran = append(ran, m.Version)
	}

	return ran, nil
}
