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
	repository_url, runbook_url, first_seen_at, last_seen_at`

// RegistryStore reads and writes service_registry.
type RegistryStore struct {
	client *Client
}

func NewRegistryStore(c *Client) *RegistryStore { return &RegistryStore{client: c} }

// Registry lists every known service, most recently seen first. An empty
// environment means every environment.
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

// ObserveService records that telemetry arrived for a service.
//
// It is an upsert on the discovery columns only: an operator's display name,
// tier and runbook survive every subsequent sighting, which they would not if
// discovery wrote the whole row.
func (s *RegistryStore) ObserveService(ctx context.Context, service, environment string, at time.Time) error {
	ref := auth.ServiceRef{Name: service, Environment: environment}.Normalized()
	if ref.Name == "" {
		return nil
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}

	if _, err := s.client.Pool.Exec(ctx, `
INSERT INTO service_registry (service_name, deployment_env, first_seen_at, last_seen_at)
VALUES ($1, $2, $3, $3)
ON CONFLICT (service_name, deployment_env) DO UPDATE SET
	last_seen_at = greatest(service_registry.last_seen_at, excluded.last_seen_at)`,
		ref.Name, ref.Environment, at); err != nil {
		return fmt.Errorf("observe service %s: %w", ref.Name, err)
	}
	return nil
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

	row := s.client.Pool.QueryRow(ctx, `
INSERT INTO service_registry (service_name, deployment_env, display_name, team, tier,
	repository_url, runbook_url)
VALUES ($1, $2, coalesce($3, ''), coalesce($4, ''), coalesce($5, `+fmt.Sprint(model.TierUnset)+`),
	coalesce($6, ''), coalesce($7, ''))
ON CONFLICT (service_name, deployment_env) DO UPDATE SET
	display_name   = coalesce($3, service_registry.display_name),
	team           = coalesce($4, service_registry.team),
	tier           = coalesce($5, service_registry.tier),
	repository_url = coalesce($6, service_registry.repository_url),
	runbook_url    = coalesce($7, service_registry.runbook_url)
RETURNING `+registryColumns,
		ref.Name, ref.Environment, p.DisplayName, p.Team, p.Tier, p.RepositoryURL, p.RunbookURL)

	return scanRegistryEntry(row)
}

func scanRegistryEntry(row scanner) (model.ServiceRegistryEntry, error) {
	var e model.ServiceRegistryEntry
	err := row.Scan(&e.ID, &e.Service, &e.Environment, &e.DisplayName, &e.Team, &e.Tier,
		&e.RepositoryURL, &e.RunbookURL, &e.FirstSeenAt, &e.LastSeenAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return model.ServiceRegistryEntry{}, model.ErrNotFound
	case err != nil:
		return model.ServiceRegistryEntry{}, fmt.Errorf("scan registry entry: %w", err)
	}
	return e, nil
}
