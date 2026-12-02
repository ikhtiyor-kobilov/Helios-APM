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

func TestMigrations_OnboardingSchemaIsPresent(t *testing.T) {
	var found string
	for _, m := range parsedMigrations(t) {
		if m.Version == 3 {
			found = strings.Join(m.Statements, ";\n")
			break
		}
	}
	if found == "" {
		t.Fatal("migration 003 is missing: quick setup has nowhere to read ingest outcomes from")
	}
	if !strings.Contains(found, "CREATE TABLE IF NOT EXISTS ingest_events") {
		t.Error("migration 003 does not create ingest_events")
	}
	// The three outcomes are the three answers the wizard can give; a schema
	// that allows a fourth would let one be recorded that nothing renders.
	for _, outcome := range []string{"accepted", "auth_rejected", "payload_rejected"} {
		if !strings.Contains(found, "'"+outcome+"'") {
			t.Errorf("migration 003 does not allow the %q outcome", outcome)
		}
	}
	if !strings.Contains(found, "service_name") {
		t.Error("migration 003 does not add api_keys.service_name, so a key cannot be traced to its service")
	}
}

func TestMigrations_AlertingSchemaIsPresent(t *testing.T) {
	var found string
	for _, m := range parsedMigrations(t) {
		if m.Version == 4 {
			found = strings.Join(m.Statements, ";\n")
			break
		}
	}
	if found == "" {
		t.Fatal("migration 004 is missing: the evaluator has nowhere to keep alert state")
	}

	for _, table := range []string{
		"alert_state", "silences", "alert_rule_channels", "notification_deliveries",
		"oncall_rotas", "oncall_shifts",
	} {
		if !strings.Contains(found, "CREATE TABLE IF NOT EXISTS "+table) {
			t.Errorf("migration 004 does not create %s", table)
		}
	}
	// Phase 0's constraints predate the rule kinds and channels that were
	// decided later; a rule kind the evaluator implements but the schema
	// refuses is a rule nobody can save.
	if !strings.Contains(found, "'heartbeat'") {
		t.Error("migration 004 does not widen alert_rules.kind to allow heartbeat")
	}
	if !strings.Contains(found, "'telegram'") {
		t.Error("migration 004 does not widen notification_channels.kind to allow telegram")
	}
}

// TestMigrations_AreAdditive is a guard rather than a schema assertion. The
// migrator checksums what it applied, so a destructive statement slipped into
// this directory would run once against production and be unrecoverable. A
// migration that must remove data is a deliberate, reviewed exception and will
// have to change this test to say so.
func TestMigrations_AreAdditive(t *testing.T) {
	// The reviewed exceptions, each one statement in one migration.
	// 035: real user monitoring was taken out of HELIOS on 2026-12-02 at the
	// owner's request, and its table with it.
	allowed := map[int]string{
		35: "DROP TABLE IF EXISTS rum_apps",
	}
	for _, m := range parsedMigrations(t) {
		for _, stmt := range m.Statements {
			if allowed[m.Version] == strings.TrimSpace(stmt) {
				continue
			}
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

func TestMigrations_InvestigationSchemaIsPresent(t *testing.T) {
	var found string
	for _, m := range parsedMigrations(t) {
		if m.Version == 6 {
			found = strings.Join(m.Statements, ";\n")
			break
		}
	}
	if found == "" {
		t.Fatal("migration 006 is missing: the incident-engineering layer has nowhere to store what it computed")
	}

	for _, table := range []string{"investigations", "investigation_links"} {
		if !strings.Contains(found, "CREATE TABLE IF NOT EXISTS "+table) {
			t.Errorf("migration 006 does not create %s", table)
		}
	}
	// The denormalised headline columns are what a list of incidents reads
	// without parsing every document.
	for _, column := range []string{"root_component", "root_score", "first_bad_at", "playbook_id", "engine"} {
		if !strings.Contains(found, column) {
			t.Errorf("migration 006 does not add investigations.%s", column)
		}
	}
	// The cross-incident index. Without it, "which incidents did this deploy
	// cause" is a scan through JSONB.
	if !strings.Contains(found, "idx_investigation_links_reference") {
		t.Error("migration 006 does not index investigation_links by reference")
	}
}

// Phase 17's saved views. The unique constraint is the part worth asserting:
// the console's one "save this view" button is pressed twice on the same name,
// and two rows nobody can tell apart is the outcome it exists to prevent.
func TestMigrations_SavedViewsAreUniquePerPersonAndRoute(t *testing.T) {
	var found string
	for _, m := range parsedMigrations(t) {
		if m.Version == 8 {
			found = strings.Join(m.Statements, ";\n")
			break
		}
	}
	if found == "" {
		t.Fatal("migration 008 is missing: saved views have nowhere to live")
	}
	if !strings.Contains(found, "CREATE TABLE IF NOT EXISTS saved_views") {
		t.Error("migration 008 does not create saved_views")
	}
	if !strings.Contains(found, "UNIQUE (user_id, route, name)") {
		t.Error("a person can save the same view name twice on one route")
	}
	if !strings.Contains(found, "REFERENCES users (id) ON DELETE CASCADE") {
		t.Error("a deleted user leaves their saved views behind")
	}
}

func TestMigrations_CallBudgetsSchemaIsPresent(t *testing.T) {
	var found string
	for _, m := range parsedMigrations(t) {
		if m.Version == 9 {
			found = strings.Join(m.Statements, ";\n")
			break
		}
	}
	if found == "" {
		t.Fatal("migration 009 is missing: the timeout budgets have nowhere to be stored")
	}
	if !strings.Contains(found, "CREATE TABLE IF NOT EXISTS code_call_budgets") {
		t.Error("migration 009 does not create code_call_budgets")
	}
	// A budget of zero is an unknown, and an unknown stored as a number would
	// read as an instant timeout to every query that joins this table.
	if !strings.Contains(found, "CHECK (timeout_ms > 0)") {
		t.Error("migration 009 lets a zero budget be stored")
	}
}

// Phase 17's dashboards. What is asserted here is the ownership shape: the
// owner cascades so a deleted account leaves nothing behind, and the team is
// nulled rather than cascaded so disbanding a team does not delete the work
// done inside it.
func TestMigrations_DashboardSchemaIsPresent(t *testing.T) {
	var found string
	for _, m := range parsedMigrations(t) {
		if m.Version == 10 {
			found = strings.Join(m.Statements, ";\n")
			break
		}
	}
	if found == "" {
		t.Fatal("migration 010 is missing: dashboards have nowhere to live")
	}
	for _, table := range []string{"dashboards", "dashboard_panels"} {
		if !strings.Contains(found, "CREATE TABLE IF NOT EXISTS "+table) {
			t.Errorf("migration 010 does not create %s", table)
		}
	}
	if !strings.Contains(found, "REFERENCES users (id) ON DELETE CASCADE") {
		t.Error("a deleted user leaves their dashboards behind")
	}
	if !strings.Contains(found, "REFERENCES teams (id) ON DELETE SET NULL") {
		t.Error("deleting a team deletes the dashboards shared with it")
	}
	if !strings.Contains(found, "REFERENCES dashboards (id) ON DELETE CASCADE") {
		t.Error("a deleted dashboard leaves its panels behind")
	}
	if !strings.Contains(found, "UNIQUE (user_id, name)") {
		t.Error("a person can own two dashboards with the same name")
	}
	// `window` is a reserved word in PostgreSQL; a column named it would need
	// quoting in every statement, and the first unquoted one would be a
	// syntax error found in production.
	if strings.Contains(found, "\n    window ") {
		t.Error("migration 010 names a column `window`, which PostgreSQL reserves")
	}
}

// Phase 18's per-key quotas. Two things are worth asserting: that an existing
// key defaults to unlimited, and that the fourth ingest outcome is allowed —
// without it a throttled exporter is indistinguishable from one that stopped.
func TestMigrations_IngestQuotasArePresent(t *testing.T) {
	var found string
	for _, m := range parsedMigrations(t) {
		if m.Version == 11 {
			found = strings.Join(m.Statements, ";\n")
			break
		}
	}
	if found == "" {
		t.Fatal("migration 011 is missing: ingest quotas have nowhere to be stored")
	}
	for _, column := range []string{"quota_rps", "quota_bytes_per_minute"} {
		if !strings.Contains(found, column) {
			t.Errorf("migration 011 does not add api_keys.%s", column)
		}
	}
	// Zero is unlimited, and it has to be the default: an upgrade must not
	// start refusing traffic that was flowing yesterday.
	if strings.Count(found, "NOT NULL DEFAULT 0") < 2 {
		t.Error("migration 011 does not default the quotas to unlimited")
	}
	if !strings.Contains(found, "'quota_rejected'") {
		t.Error("migration 011 does not allow the quota_rejected outcome")
	}
}

func TestMigrations_ServiceLifecycleIsPresent(t *testing.T) {
	var found string
	for _, m := range parsedMigrations(t) {
		if m.Version == 12 {
			found = strings.Join(m.Statements, ";\n")
			break
		}
	}
	if found == "" {
		t.Fatal("migration 012 is missing: without retired_at a service can be discovered but never removed")
	}
	if !strings.Contains(found, "retired_at") {
		t.Error("migration 012 does not add service_registry.retired_at")
	}
	// A partial index, because listing the live services is the common read and
	// "what has been retired" is the rare one.
	if !strings.Contains(found, "WHERE retired_at IS NULL") {
		t.Error("migration 012 indexes every row rather than the live ones")
	}
}
