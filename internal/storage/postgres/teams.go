package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

// Teams, their members, and the services they may see. The three tables are
// read together every time — a team without its membership is a name — so the
// list query fetches all three and stitches them in memory rather than issuing
// a query per row.

const teamColumns = `id, name, slug, description, created_at`

func (s *IdentityStore) ListTeams(ctx context.Context) ([]auth.Team, error) {
	rows, err := s.client.Pool.Query(ctx, "SELECT "+teamColumns+" FROM teams ORDER BY name")
	if err != nil {
		return nil, fmt.Errorf("list teams: %w", err)
	}
	defer rows.Close()

	teams := make([]auth.Team, 0, 16)
	byID := make(map[int64]int, 16)
	for rows.Next() {
		var t auth.Team
		if err := rows.Scan(&t.ID, &t.Name, &t.Slug, &t.Description, &t.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan team: %w", err)
		}
		t.Members = []auth.TeamMember{}
		t.Services = []auth.ServiceRef{}
		byID[t.ID] = len(teams)
		teams = append(teams, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(teams) == 0 {
		return teams, nil
	}

	memberRows, err := s.client.Pool.Query(ctx, `
SELECT tm.team_id, tm.user_id, u.email, u.display_name, tm.joined_at
FROM team_members tm
JOIN users u ON u.id = tm.user_id
ORDER BY u.display_name`)
	if err != nil {
		return nil, fmt.Errorf("list team members: %w", err)
	}
	defer memberRows.Close()
	for memberRows.Next() {
		var (
			teamID int64
			m      auth.TeamMember
		)
		if err := memberRows.Scan(&teamID, &m.UserID, &m.Email, &m.DisplayName, &m.JoinedAt); err != nil {
			return nil, fmt.Errorf("scan team member: %w", err)
		}
		if i, ok := byID[teamID]; ok {
			teams[i].Members = append(teams[i].Members, m)
		}
	}
	if err := memberRows.Err(); err != nil {
		return nil, err
	}

	serviceRows, err := s.client.Pool.Query(ctx, `
SELECT team_id, service_name, deployment_env
FROM team_services
ORDER BY service_name, deployment_env`)
	if err != nil {
		return nil, fmt.Errorf("list team services: %w", err)
	}
	defer serviceRows.Close()
	for serviceRows.Next() {
		var (
			teamID int64
			ref    auth.ServiceRef
		)
		if err := serviceRows.Scan(&teamID, &ref.Name, &ref.Environment); err != nil {
			return nil, fmt.Errorf("scan team service: %w", err)
		}
		if i, ok := byID[teamID]; ok {
			teams[i].Services = append(teams[i].Services, ref)
		}
	}
	return teams, serviceRows.Err()
}

func (s *IdentityStore) TeamByID(ctx context.Context, id int64) (auth.Team, error) {
	row := s.client.Pool.QueryRow(ctx, "SELECT "+teamColumns+" FROM teams WHERE id = $1", id)

	var t auth.Team
	err := row.Scan(&t.ID, &t.Name, &t.Slug, &t.Description, &t.CreatedAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return auth.Team{}, model.ErrNotFound
	case err != nil:
		return auth.Team{}, fmt.Errorf("team %d: %w", id, err)
	}

	if t.Members, err = s.teamMembers(ctx, id); err != nil {
		return auth.Team{}, err
	}
	if t.Services, err = s.teamServices(ctx, id); err != nil {
		return auth.Team{}, err
	}
	return t, nil
}

func (s *IdentityStore) CreateTeam(ctx context.Context, name, description string) (auth.Team, error) {
	slug := auth.Slugify(name)
	if slug == "" {
		return auth.Team{}, fmt.Errorf("%w: a team name must contain a letter or a digit", model.ErrInvalid)
	}

	row := s.client.Pool.QueryRow(ctx, `
INSERT INTO teams (name, slug, description) VALUES ($1, $2, $3)
RETURNING `+teamColumns, name, slug, description)

	var t auth.Team
	if err := row.Scan(&t.ID, &t.Name, &t.Slug, &t.Description, &t.CreatedAt); err != nil {
		if isUniqueViolation(err) {
			return auth.Team{}, model.ErrConflict
		}
		return auth.Team{}, fmt.Errorf("create team %s: %w", name, err)
	}
	t.Members = []auth.TeamMember{}
	t.Services = []auth.ServiceRef{}
	return t, nil
}

// UpdateTeam edits the name and description. The slug is deliberately not
// touched: it is what URLs and alert templates refer to, and rewriting it on a
// rename breaks every link that already exists.
func (s *IdentityStore) UpdateTeam(ctx context.Context, id int64, p auth.TeamPatch) (auth.Team, error) {
	tag, err := s.client.Pool.Exec(ctx, `
UPDATE teams SET
	name        = coalesce($2, name),
	description = coalesce($3, description)
WHERE id = $1`, id, p.Name, p.Description)
	if err != nil {
		return auth.Team{}, fmt.Errorf("update team %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return auth.Team{}, model.ErrNotFound
	}
	return s.TeamByID(ctx, id)
}

func (s *IdentityStore) DeleteTeam(ctx context.Context, id int64) error {
	tag, err := s.client.Pool.Exec(ctx, "DELETE FROM teams WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete team %d: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}

// SetTeamMembers replaces the membership.
//
// Delete-then-insert inside one transaction, because the console sends the set
// it wants: computing the difference here would mean two clients editing the
// same team could each apply a valid diff and leave a membership neither of
// them asked for.
func (s *IdentityStore) SetTeamMembers(ctx context.Context, id int64, userIDs []int64) (auth.Team, error) {
	if err := s.replaceTeamRows(ctx, id, "DELETE FROM team_members WHERE team_id = $1", func(ctx context.Context, tx pgx.Tx) error {
		for _, userID := range userIDs {
			if _, err := tx.Exec(ctx, `
INSERT INTO team_members (team_id, user_id) VALUES ($1, $2)
ON CONFLICT DO NOTHING`, id, userID); err != nil {
				return fmt.Errorf("add user %d to team %d: %w", userID, id, err)
			}
		}
		return nil
	}); err != nil {
		return auth.Team{}, err
	}
	return s.TeamByID(ctx, id)
}

// SetTeamServices replaces what the team may see. This is the write that makes
// scope_mode 'teams' mean something, so it is the one a viewer must never
// reach: the permission on the route is teams:write.
func (s *IdentityStore) SetTeamServices(ctx context.Context, id int64, services []auth.ServiceRef) (auth.Team, error) {
	if err := s.replaceTeamRows(ctx, id, "DELETE FROM team_services WHERE team_id = $1", func(ctx context.Context, tx pgx.Tx) error {
		for _, ref := range services {
			ref = ref.Normalized()
			if ref.Name == "" {
				continue
			}
			if _, err := tx.Exec(ctx, `
INSERT INTO team_services (team_id, service_name, deployment_env) VALUES ($1, $2, $3)
ON CONFLICT DO NOTHING`, id, ref.Name, ref.Environment); err != nil {
				return fmt.Errorf("grant %s to team %d: %w", ref.Name, id, err)
			}
		}
		return nil
	}); err != nil {
		return auth.Team{}, err
	}
	return s.TeamByID(ctx, id)
}

// replaceTeamRows is the shape both setters share: check the team exists,
// clear its rows, insert the new set, commit.
func (s *IdentityStore) replaceTeamRows(ctx context.Context, id int64, clear string, insert func(context.Context, pgx.Tx) error) error {
	tx, err := s.client.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin team update: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var exists bool
	if err := tx.QueryRow(ctx, "SELECT true FROM teams WHERE id = $1", id).Scan(&exists); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.ErrNotFound
		}
		return fmt.Errorf("team %d: %w", id, err)
	}
	if _, err := tx.Exec(ctx, clear, id); err != nil {
		return fmt.Errorf("clear team %d: %w", id, err)
	}
	if err := insert(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit team update: %w", err)
	}
	return nil
}

func (s *IdentityStore) teamMembers(ctx context.Context, id int64) ([]auth.TeamMember, error) {
	rows, err := s.client.Pool.Query(ctx, `
SELECT tm.user_id, u.email, u.display_name, tm.joined_at
FROM team_members tm
JOIN users u ON u.id = tm.user_id
WHERE tm.team_id = $1
ORDER BY u.display_name`, id)
	if err != nil {
		return nil, fmt.Errorf("members of team %d: %w", id, err)
	}
	defer rows.Close()

	members := make([]auth.TeamMember, 0, 8)
	for rows.Next() {
		var m auth.TeamMember
		if err := rows.Scan(&m.UserID, &m.Email, &m.DisplayName, &m.JoinedAt); err != nil {
			return nil, fmt.Errorf("scan team member: %w", err)
		}
		members = append(members, m)
	}
	return members, rows.Err()
}

func (s *IdentityStore) teamServices(ctx context.Context, id int64) ([]auth.ServiceRef, error) {
	rows, err := s.client.Pool.Query(ctx, `
SELECT service_name, deployment_env FROM team_services
WHERE team_id = $1
ORDER BY service_name, deployment_env`, id)
	if err != nil {
		return nil, fmt.Errorf("services of team %d: %w", id, err)
	}
	defer rows.Close()

	refs := make([]auth.ServiceRef, 0, 8)
	for rows.Next() {
		var ref auth.ServiceRef
		if err := rows.Scan(&ref.Name, &ref.Environment); err != nil {
			return nil, fmt.Errorf("scan team service: %w", err)
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}
