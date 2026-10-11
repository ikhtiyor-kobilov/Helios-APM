package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

// The service registry is the join between what telemetry discovered and what
// a person knows. Discovery owns the identity columns and the timestamps; the
// API owns the rest, and neither writes the other's.

const registryColumns = `id, service_name, deployment_env, display_name, team, tier,
	repository_url, runbook_url, first_seen_at, last_seen_at, retired_at, namespace, application`

// RegistryStore reads and writes service_registry.
type RegistryStore struct {
	client *Client
}

func NewRegistryStore(c *Client) *RegistryStore { return &RegistryStore{client: c} }

// Registry lists every known service, most recently seen first. An empty
// environment means every environment.
//
// Retired rows are included, carrying the timestamp that says so. Hiding them
// here would put the decision in the wrong place: the console filters them out
// of a list a person reads, while the investigation engine wants a service's
// owner and runbook whether or not somebody has since retired it.
func (s *RegistryStore) Registry(ctx context.Context, environment string) ([]model.ServiceRegistryEntry, error) {
	b := &binder{}
	if environment != "" {
		b.add("deployment_env = ?", environment)
	}

	rows, err := s.client.Pool.Query(ctx,
		"SELECT "+registryColumns+" FROM service_registry"+b.where()+
			"\nORDER BY last_seen_at DESC, service_name", b.args...)
	if err != nil {
		return nil, fmt.Errorf("list registry: %w", err)
	}
	defer rows.Close()

	entries := make([]model.ServiceRegistryEntry, 0, 32)
	for rows.Next() {
		entry, err := scanRegistryEntry(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

// RegistryEntry returns one service, or model.ErrNotFound.
func (s *RegistryStore) RegistryEntry(ctx context.Context, service, environment string) (model.ServiceRegistryEntry, error) {
	ref := auth.ServiceRef{Name: service, Environment: environment}.Normalized()
	row := s.client.Pool.QueryRow(ctx, "SELECT "+registryColumns+`
FROM service_registry WHERE service_name = $1 AND deployment_env = $2`, ref.Name, ref.Environment)
	return scanRegistryEntry(row)
}

// ObserveService records that telemetry arrived for a service, and reports
// whether the service is still waiting for its default protection.
//
// It is an upsert on the discovery columns only: an operator's display name,
// tier and runbook survive every subsequent sighting, which they would not if
// discovery wrote the whole row.
//
// The provisioned_at flag comes back from the same statement rather than a
// second query, because this runs once per service per flush and the answer is
// false for every service but the newest one. It reads NULL — and so asks for
// defaults — for a service discovered before migration 013 as well as for one
// discovered a second ago, which is deliberate: an instance upgrading into
// automatic protection should get it for the services it already has.
func (s *RegistryStore) ObserveService(ctx context.Context, service, environment, namespace string, at time.Time) (bool, error) {
	ref := auth.ServiceRef{Name: service, Environment: environment}.Normalized()
	if ref.Name == "" {
		return false, nil
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}

	// retired_at is deliberately not cleared here. A service that was retired
	// and is still sending stays retired — otherwise a decommissioned pod that
	// takes a week to drain would undo the decision every minute — but its
	// last_seen_at keeps moving, which is what lets the console say "retired,
	// and still sending" instead of quietly disagreeing with itself.
	var needsDefaults bool
	if err := s.client.Pool.QueryRow(ctx, `
INSERT INTO service_registry (service_name, deployment_env, first_seen_at, last_seen_at, namespace)
VALUES ($1, $2, $3, $3, $4)
ON CONFLICT (service_name, deployment_env) DO UPDATE SET
	last_seen_at = greatest(service_registry.last_seen_at, excluded.last_seen_at),
	-- A sighting with no namespace says nothing about it: host metrics and
	-- logs often arrive without one while the traces carry it.
	namespace = CASE WHEN excluded.namespace <> '' THEN excluded.namespace ELSE service_registry.namespace END
RETURNING provisioned_at IS NULL`,
		ref.Name, ref.Environment, at, namespace).Scan(&needsDefaults); err != nil {
		return false, fmt.Errorf("observe service %s: %w", ref.Name, err)
	}
	return needsDefaults, nil
}

// UpdateRegistryEntry writes the human half.
//
// The row is created if telemetry has not arrived yet, so a team can describe a
// service before it is connected — which is the order onboarding actually
// happens in.
func (s *RegistryStore) UpdateRegistryEntry(ctx context.Context, service, environment string, p model.RegistryPatch) (model.ServiceRegistryEntry, error) {
	ref := auth.ServiceRef{Name: service, Environment: environment}.Normalized()
	if ref.Name == "" {
		return model.ServiceRegistryEntry{}, fmt.Errorf("%w: a registry entry needs a service name", model.ErrInvalid)
	}
	if p.Tier != nil && (*p.Tier < 0 || *p.Tier > 5) {
		return model.ServiceRegistryEntry{}, fmt.Errorf("%w: tier runs 0 to 5", model.ErrInvalid)
	}
	if p.Application != nil {
		if err := model.ValidateApplicationName(*p.Application); err != nil {
			return model.ServiceRegistryEntry{}, err
		}
	}

	row := s.client.Pool.QueryRow(ctx, `
INSERT INTO service_registry (service_name, deployment_env, display_name, team, tier,
	repository_url, runbook_url, application)
VALUES ($1, $2, coalesce($3, ''), coalesce($4, ''), coalesce($5, `+fmt.Sprint(model.TierUnset)+`),
	coalesce($6, ''), coalesce($7, ''), coalesce($8, ''))
ON CONFLICT (service_name, deployment_env) DO UPDATE SET
	display_name   = coalesce($3, service_registry.display_name),
	team           = coalesce($4, service_registry.team),
	tier           = coalesce($5, service_registry.tier),
	repository_url = coalesce($6, service_registry.repository_url),
	runbook_url    = coalesce($7, service_registry.runbook_url),
	application    = coalesce($8, service_registry.application)
RETURNING `+registryColumns,
		ref.Name, ref.Environment, p.DisplayName, p.Team, p.Tier, p.RepositoryURL, p.RunbookURL, p.Application)

	return scanRegistryEntry(row)
}

// SetRegistryRetired takes a service out of the console, or puts it back.
//
// Retiring is a flag and nothing more: no telemetry is touched, no rule is
// disabled, and clearing it restores exactly the row that was there. That is
// what makes it the safe half of the pair — the destructive half is
// DeleteRegistryEntry, and it is reached through a different permission.
func (s *RegistryStore) SetRegistryRetired(ctx context.Context, service, environment string, retired bool) (model.ServiceRegistryEntry, error) {
	ref := auth.ServiceRef{Name: service, Environment: environment}.Normalized()
	if ref.Name == "" {
		return model.ServiceRegistryEntry{}, fmt.Errorf("%w: a registry entry needs a service name", model.ErrInvalid)
	}

	var at *time.Time
	if retired {
		now := time.Now().UTC()
		at = &now
	}

	// Not an upsert. Retiring a service nobody has ever seen would create the
	// row it claims to be removing.
	row := s.client.Pool.QueryRow(ctx, `
UPDATE service_registry SET retired_at = $3
WHERE service_name = $1 AND deployment_env = $2
RETURNING `+registryColumns, ref.Name, ref.Environment, at)

	return scanRegistryEntry(row)
}

// DeleteRegistryEntry removes the row itself, and the team scoping that pointed
// at it.
//
// This is the last step of a purge, after the telemetry is gone. The scoping
// rows go with it because a team_services row naming a service that no longer
// exists is a grant nobody can see and nobody can revoke; everything else that
// mentions the service — an alert rule, an SLO, a past incident — is a record
// of something that happened and is left for its own screen to remove.
func (s *RegistryStore) DeleteRegistryEntry(ctx context.Context, service, environment string) error {
	ref := auth.ServiceRef{Name: service, Environment: environment}.Normalized()
	if ref.Name == "" {
		return fmt.Errorf("%w: a registry entry needs a service name", model.ErrInvalid)
	}

	tx, err := s.client.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("delete registry entry: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx,
		"DELETE FROM team_services WHERE service_name = $1 AND deployment_env = $2",
		ref.Name, ref.Environment); err != nil {
		return fmt.Errorf("delete team scoping for %s: %w", ref.Name, err)
	}

	tag, err := tx.Exec(ctx,
		"DELETE FROM service_registry WHERE service_name = $1 AND deployment_env = $2",
		ref.Name, ref.Environment)
	if err != nil {
		return fmt.Errorf("delete registry entry %s: %w", ref.Name, err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("delete registry entry %s: %w", ref.Name, err)
	}
	return nil
}

// RetiredServices names the services that should not appear in a list of what
// this instance is watching.
//
// It is a separate, narrow read because the caller is the telemetry side: the
// services list is built from ClickHouse, which knows nothing about a decision
// recorded in Postgres, and pulling whole registry rows to learn eleven names
// would put the control plane in the path of every overview.
func (s *RegistryStore) RetiredServices(ctx context.Context, environment string) ([]string, error) {
	// Written out rather than built with a binder: `retired_at IS NOT NULL`
	// takes no argument, and a binder clause always consumes one — it would
	// leave a nil in the argument list that nothing binds.
	sql := "SELECT service_name FROM service_registry WHERE retired_at IS NOT NULL"
	args := []any{}
	if environment != "" {
		sql += " AND deployment_env = $1"
		args = append(args, environment)
	}

	rows, err := s.client.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("list retired services: %w", err)
	}
	defer rows.Close()

	names := make([]string, 0, 8)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan retired service: %w", err)
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func scanRegistryEntry(row scanner) (model.ServiceRegistryEntry, error) {
	var e model.ServiceRegistryEntry
	err := row.Scan(&e.ID, &e.Service, &e.Environment, &e.DisplayName, &e.Team, &e.Tier,
		&e.RepositoryURL, &e.RunbookURL, &e.FirstSeenAt, &e.LastSeenAt, &e.RetiredAt, &e.Namespace, &e.Application)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return model.ServiceRegistryEntry{}, model.ErrNotFound
	case err != nil:
		return model.ServiceRegistryEntry{}, fmt.Errorf("scan registry entry: %w", err)
	}
	return e, nil
}
