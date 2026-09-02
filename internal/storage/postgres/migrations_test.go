package postgres

import (
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/storage/migrate"
)

func parsedMigrations(t *testing.T) []migrate.Migration {
	t.Helper()
	fsys, err := Migrations()
	if err != nil {
		t.Fatalf("Migrations: %v", err)
	}
	migrations, err := migrate.Parse(fsys)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return migrations
}

func TestMigrations_IdentitySchemaIsPresent(t *testing.T) {
	var found string
	for _, m := range parsedMigrations(t) {
		if m.Version == 2 {
			found = strings.Join(m.Statements, ";\n")
			break
		}
	}
	if found == "" {
		t.Fatal("migration 002 is missing: the identity schema is what phase 10 runs on")
	}

	for _, table := range []string{
		"sessions", "invitations", "teams", "team_members", "team_services", "audit_log", "settings",
	} {
		if !strings.Contains(found, "CREATE TABLE IF NOT EXISTS "+table) {
			t.Errorf("migration 002 does not create %s", table)
		}
	}
	for _, column := range []string{"scope_mode", "failed_login_count", "locked_until", "last_login_at"} {
		if !strings.Contains(found, column) {
			t.Errorf("migration 002 does not add users.%s", column)
		}
	}
}

// TestMigrations_AreAdditive is a guard rather than a schema assertion. The
// migrator checksums what it applied, so a destructive statement slipped into
// this directory would run once against production and be unrecoverable. A
// migration that must remove data is a deliberate, reviewed exception and will
// have to change this test to say so.
func TestMigrations_AreAdditive(t *testing.T) {
	for _, m := range parsedMigrations(t) {
		for _, stmt := range m.Statements {
			upper := strings.ToUpper(stmt)
			for _, forbidden := range []string{"DROP TABLE", "DROP COLUMN", "TRUNCATE", "DELETE FROM"} {
				if strings.Contains(upper, forbidden) {
					t.Errorf("%03d_%s contains %q:\n%s", m.Version, m.Name, forbidden, stmt)
				}
			}
		}
	}
}

// TestMigrations_VersionsAreContiguous catches a file numbered by hand into a
// gap or a collision, which the migrator would apply in an order nobody
// intended.
func TestMigrations_VersionsAreContiguous(t *testing.T) {
	migrations := parsedMigrations(t)
	for i, m := range migrations {
		if want := i + 1; m.Version != want {
			t.Fatalf("migration %d is numbered %d; versions must run 1..n with no gaps", i, m.Version)
		}
	}
}
