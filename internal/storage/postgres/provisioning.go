package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/provision"
	"github.com/helios-io/helios/internal/slo"
)

// ProvisionStore writes the default protection a newly discovered service gets.
//
// It touches three tables that otherwise belong to three stores, which is why
// it is its own type rather than a method on any of them: what it writes is one
// decision — "this service is now watched" — and half of it landing is worse
// than none of it, so it is one transaction.
type ProvisionStore struct {
	client *Client
}

// NewProvisionStore returns a store bound to this client.
func NewProvisionStore(c *Client) *ProvisionStore { return &ProvisionStore{client: c} }

// originOrManual normalises an empty origin. A row written by a person carries
// no origin at all — the API never asks for one — and manual is what that is.
func originOrManual(origin string) string {
	if origin == string(slo.OriginAutomatic) {
		return string(slo.OriginAutomatic)
	}
	return string(slo.OriginManual)
}

// WriteDefaults inserts what is missing and leaves what is there.
//
// Every insert is a DO NOTHING on the name the default carries, so running this
// twice — a retry, a second collector, an instance restarted mid-write — leaves
// one copy. The conflict targets are the two constraints migration 013 talks
// about: slo_definitions is unique on name per service, and alert_rules is
// unique on name per service only among automatic rows.
func (s *ProvisionStore) WriteDefaults(ctx context.Context, plan provision.Plan) error {
	if plan.Empty() {
		return nil
	}

	tx, err := s.client.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin provision: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, objective := range plan.SLOs {
		// The same normalisation the registry writes under, so the objective is
		// about the service the console lists rather than one spelled slightly
		// differently by an agent with a trailing space in its resource.
		ref := auth.ServiceRef{Name: objective.Service, Environment: objective.Environment}.Normalized()
		objective.Service, objective.Environment = ref.Name, ref.Environment
		if err := objective.Validate(); err != nil {
			return fmt.Errorf("default objective for %s: %w", objective.Service, err)
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO slo_definitions (name, service_name, deployment_env, operation, sli_kind,
	latency_threshold_ms, objective, window_days, is_enabled, origin)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (service_name, deployment_env, name) DO NOTHING`,
			objective.Name, objective.Service, objective.Environment, objective.Operation,
			string(objective.Kind), objective.LatencyThresholdMs, objective.Target,
			objective.WindowDays, objective.Enabled, originOrManual(string(objective.Origin))); err != nil {
			return fmt.Errorf("write default objective %q: %w", objective.Name, err)
		}
	}

	for _, rule := range plan.Rules {
		ref := auth.ServiceRef{Name: rule.Service, Environment: rule.Environment}.Normalized()
		rule.Service, rule.Environment = ref.Name, ref.Environment
		definition, err := json.Marshal(rule.Definition)
		if err != nil {
			return fmt.Errorf("encode default rule %q: %w", rule.Name, err)
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO alert_rules (name, kind, service_name, deployment_env, operation,
	definition, severity, is_enabled, for_seconds, escalate_after_seconds, origin)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (service_name, deployment_env, name) WHERE origin = 'automatic' DO NOTHING`,
			rule.Name, string(rule.Kind), rule.Service, rule.Environment, rule.Operation,
			definition, string(rule.Severity), rule.Enabled,
			int(rule.For.Seconds()), int(rule.EscalateAfter.Seconds()),
			originOrManual(string(rule.Origin))); err != nil {
			return fmt.Errorf("write default rule %q: %w", rule.Name, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit provision: %w", err)
	}
	return nil
}

// MarkProvisioned records that this service has had its turn.
//
// The IS NULL guard is what makes it a claim rather than a write: two
// collectors seeing the same first span race here, and the loser changes
// nothing. A service that is not in the registry is not an error — a collector
// running without a control plane has nothing to mark — so a miss is silent.
func (s *ProvisionStore) MarkProvisioned(ctx context.Context, service, environment string, at time.Time) error {
	if at.IsZero() {
		at = time.Now().UTC()
	}
	ref := auth.ServiceRef{Name: service, Environment: environment}.Normalized()
	if _, err := s.client.Pool.Exec(ctx, `
UPDATE service_registry SET provisioned_at = $3
WHERE service_name = $1 AND deployment_env = $2 AND provisioned_at IS NULL`,
		ref.Name, ref.Environment, at); err != nil {
		return fmt.Errorf("mark %s provisioned: %w", service, err)
	}
	return nil
}

// DeleteAutomatic removes what HELIOS wrote for a service itself.
//
// Only the automatic rows: a rule or objective a person wrote about this
// service is their work, and a purge is not a reason to delete it without
// being asked. The service's registry row is already gone by the time this
// runs, so the next sighting under the same name provisions a fresh set —
// which is the right answer, because a purged service that comes back is a new
// service as far as this instance is concerned.
func (s *ProvisionStore) DeleteAutomatic(ctx context.Context, service, environment string) (int, int, error) {
	ref := auth.ServiceRef{Name: service, Environment: environment}.Normalized()

	rules, err := s.client.Pool.Exec(ctx, `
DELETE FROM alert_rules
WHERE service_name = $1 AND deployment_env = $2 AND origin = 'automatic'`, ref.Name, ref.Environment)
	if err != nil {
		return 0, 0, fmt.Errorf("delete automatic rules for %s: %w", ref.Name, err)
	}

	objectives, err := s.client.Pool.Exec(ctx, `
DELETE FROM slo_definitions
WHERE service_name = $1 AND deployment_env = $2 AND origin = 'automatic'`, ref.Name, ref.Environment)
	if err != nil {
		return int(rules.RowsAffected()), 0, fmt.Errorf("delete automatic objectives for %s: %w", ref.Name, err)
	}

	return int(rules.RowsAffected()), int(objectives.RowsAffected()), nil
}
