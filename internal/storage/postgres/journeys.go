package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/helios-io/helios/internal/model"
)

// JourneyStore reads and writes business journeys.
type JourneyStore struct {
	client *Client
}

func NewJourneyStore(c *Client) *JourneyStore {
	return &JourneyStore{client: c}
}

// maxJourneys bounds the list: each one is a funnel somebody reads, and a
// hundred of them is a list nobody does.
const maxJourneys = 100

const journeyColumns = `id, name, steps, window_minutes, note, created_by, created_at`

func scanJourney(row pgx.Row) (model.Journey, error) {
	var (
		j     model.Journey
		steps []byte
	)
	if err := row.Scan(&j.ID, &j.Name, &steps, &j.WindowMinutes, &j.Note, &j.CreatedBy, &j.CreatedAt); err != nil {
		return model.Journey{}, err
	}
	if err := json.Unmarshal(steps, &j.Steps); err != nil {
		return model.Journey{}, fmt.Errorf("journey %d steps: %w", j.ID, err)
	}
	return j, nil
}

// Journeys returns every journey, by name.
func (s *JourneyStore) Journeys(ctx context.Context) ([]model.Journey, error) {
	rows, err := s.client.Pool.Query(ctx, `SELECT `+journeyColumns+` FROM journeys ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list journeys: %w", err)
	}
	defer rows.Close()
	journeys := []model.Journey{}
	for rows.Next() {
		j, err := scanJourney(rows)
		if err != nil {
			return nil, fmt.Errorf("scan journey: %w", err)
		}
		journeys = append(journeys, j)
	}
	return journeys, rows.Err()
}

// Journey returns one journey, or model.ErrNotFound.
func (s *JourneyStore) Journey(ctx context.Context, id int64) (model.Journey, error) {
	j, err := scanJourney(s.client.Pool.QueryRow(ctx, `SELECT `+journeyColumns+` FROM journeys WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Journey{}, model.ErrNotFound
	}
	if err != nil {
		return model.Journey{}, fmt.Errorf("get journey: %w", err)
	}
	return j, nil
}

// CreateJourney stores a new journey. A name already taken is refused as
// invalid: two journeys of one name are one too many to pick from.
func (s *JourneyStore) CreateJourney(ctx context.Context, j model.Journey) (model.Journey, error) {
	j.Normalize()
	if err := j.Validate(); err != nil {
		return model.Journey{}, err
	}
	var count int
	if err := s.client.Pool.QueryRow(ctx, "SELECT count(*) FROM journeys").Scan(&count); err != nil {
		return model.Journey{}, fmt.Errorf("count journeys: %w", err)
	}
	if count >= maxJourneys {
		return model.Journey{}, fmt.Errorf("%w: at most %d journeys", model.ErrInvalid, maxJourneys)
	}
	steps, err := json.Marshal(j.Steps)
	if err != nil {
		return model.Journey{}, fmt.Errorf("encode steps: %w", err)
	}
	saved, err := scanJourney(s.client.Pool.QueryRow(ctx, `
INSERT INTO journeys (name, steps, window_minutes, note, created_by)
VALUES ($1, $2, $3, $4, $5)
RETURNING `+journeyColumns, j.Name, steps, j.WindowMinutes, j.Note, j.CreatedBy))
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolationCode {
		return model.Journey{}, fmt.Errorf("%w: a journey called %q exists", model.ErrInvalid, j.Name)
	}
	if err != nil {
		return model.Journey{}, fmt.Errorf("create journey: %w", err)
	}
	return saved, nil
}

// DeleteJourney removes a journey. Nothing else refers to one: a funnel is
// read on demand and never stored.
func (s *JourneyStore) DeleteJourney(ctx context.Context, id int64) error {
	tag, err := s.client.Pool.Exec(ctx, "DELETE FROM journeys WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete journey: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	return nil
}
