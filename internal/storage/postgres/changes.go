package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// The change log is the join key of Change Intelligence: a regression is
// matched to what was done to the system rather than to what somebody
// remembers doing. It lives in PostgreSQL because it is low-volume, mutable
// and relational — three things ClickHouse is the wrong store for.

const (
	// defaultChangeLimit bounds a timeline request; maxChangeLimit bounds what
	// a caller may ask for.
	defaultChangeLimit = 200
	maxChangeLimit     = 1000

	// defaultEnvironment is what an event that names no environment belongs
	// to. It matches the column default, so the API and the schema agree.
	defaultEnvironment = "production"
)

const changeColumns = `id, kind, service_name, deployment_env, version, previous_version,
	title, description, author, source, commit_sha, links, metadata, occurred_at, created_at`

// ChangeStore reads and writes the change-event log.
type ChangeStore struct {
	client *Client
}

func NewChangeStore(c *Client) *ChangeStore { return &ChangeStore{client: c} }

// binder numbers PostgreSQL placeholders as clauses are added, so a filter can
// never be built with its arguments out of order.
type binder struct {
	clauses []string
	args    []any
}

func (b *binder) add(format string, arg any) {
	b.args = append(b.args, arg)
	b.clauses = append(b.clauses, strings.ReplaceAll(format, "?", "$"+strconv.Itoa(len(b.args))))
}

func (b *binder) next(arg any) string {
	b.args = append(b.args, arg)
	return "$" + strconv.Itoa(len(b.args))
}

func (b *binder) where() string {
	if len(b.clauses) == 0 {
		return ""
	}
	return "\nWHERE " + strings.Join(b.clauses, "\n  AND ")
}

// addChangeServices restricts the log to the filter's services. With
// KeepServiceless the changes that name no service stay too, and an empty
// list then means only those: it is an application the caller can see none
// of, and leaving the clause out would hand them the whole log.
func addChangeServices(b *binder, f model.ChangeFilter) {
	switch {
	case f.KeepServiceless && len(f.Services) > 0:
		b.add("(service_name = ANY(?) OR service_name = '')", f.Services)
	case f.KeepServiceless:
		// No placeholder, so no argument: add would bind one.
		b.clauses = append(b.clauses, "service_name = ''")
	case len(f.Services) > 0:
		b.add("service_name = ANY(?)", f.Services)
	}
}

// Changes returns the log entries in a window, newest first.
func (s *ChangeStore) Changes(ctx context.Context, f model.ChangeFilter) ([]model.ChangeEvent, error) {
	b := &binder{}
	b.add("occurred_at >= ?", f.Range.From)
	b.add("occurred_at < ?", f.Range.To)
	addChangeServices(b, f)
	if f.Environment != "" {
		b.add("deployment_env = ?", f.Environment)
	}
	if len(f.Kinds) > 0 {
		b.add("kind = ANY(?)", f.Kinds)
	}

	limit := f.Limit
	switch {
	case limit <= 0:
		limit = defaultChangeLimit
	case limit > maxChangeLimit:
		limit = maxChangeLimit
	}

	// The verdict rides along: the timeline is where "how did that deploy go"
	// is asked, and a second request per row would be the N+1 it reads as.
	sql := fmt.Sprintf("SELECT %s, v.body\nFROM change_events\nLEFT JOIN deploy_verdicts v ON v.change_id = change_events.id%s\nORDER BY occurred_at DESC\nLIMIT %s",
		changeColumns, b.where(), b.next(limit))

	rows, err := s.client.Pool.Query(ctx, sql, b.args...)
	if err != nil {
		return nil, fmt.Errorf("query change events: %w", err)
	}
	defer rows.Close()

	events := make([]model.ChangeEvent, 0, 32)
	for rows.Next() {
		var verdict []byte
		event, err := scanChange(withExtra{rows, []any{&verdict}})
		if err != nil {
			return nil, err
		}
		if len(verdict) > 0 {
			var v model.DeployVerdict
			if err := json.Unmarshal(verdict, &v); err != nil {
				return nil, fmt.Errorf("change event %d verdict: %w", event.ID, err)
			}
			event.Verdict = &v
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

// withExtra scans a change row followed by more columns, so scanChange stays
// the one place the change columns are read.
type withExtra struct {
	row
	extra []any
}

func (w withExtra) Scan(dest ...any) error {
	return w.row.Scan(append(dest, w.extra...)...)
}

// PendingDeploys are deploys that happened in [from, to) and have no verdict
// yet, oldest first so a backlog is worked through in order.
func (s *ChangeStore) PendingDeploys(ctx context.Context, from, to time.Time, limit int) ([]model.ChangeEvent, error) {
	sql := fmt.Sprintf(`SELECT %s
FROM change_events
WHERE kind = 'deploy' AND occurred_at >= $1 AND occurred_at < $2
  AND NOT EXISTS (SELECT 1 FROM deploy_verdicts v WHERE v.change_id = change_events.id)
ORDER BY occurred_at
LIMIT $3`, changeColumns)
	rows, err := s.client.Pool.Query(ctx, sql, from.UTC(), to.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("query pending deploys: %w", err)
	}
	defer rows.Close()
	out := make([]model.ChangeEvent, 0, limit)
	for rows.Next() {
		event, err := scanChange(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, event)
	}
	return out, rows.Err()
}

// HasDeploy says whether a deploy of this build is already in the log within
// [from, to): one a pipeline posted, or one the version watcher wrote on an
// earlier tick.
func (s *ChangeStore) HasDeploy(ctx context.Context, service, env, version string, from, to time.Time) (bool, error) {
	var found bool
	err := s.client.Pool.QueryRow(ctx, `SELECT EXISTS (
	SELECT 1 FROM change_events
	WHERE kind = 'deploy' AND service_name = $1 AND deployment_env = $2 AND version = $3
	  AND occurred_at >= $4 AND occurred_at < $5)`,
		service, env, version, from.UTC(), to.UTC()).Scan(&found)
	if err != nil {
		return false, fmt.Errorf("look up deploy %s@%s: %w", service, version, err)
	}
	return found, nil
}

// SaveDeployVerdict keeps a verdict. A second verdict for the same change is
// ignored rather than an error: two replicas racing past the lock judge the
// same minutes the same way, and the first one written stands.
func (s *ChangeStore) SaveDeployVerdict(ctx context.Context, v model.DeployVerdict) error {
	body, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode verdict: %w", err)
	}
	_, err = s.client.Pool.Exec(ctx, `INSERT INTO deploy_verdicts (change_id, verdict, body, judged_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (change_id) DO NOTHING`, v.ChangeID, string(v.Verdict), body, v.JudgedAt.UTC())
	if err != nil {
		return fmt.Errorf("save deploy verdict: %w", err)
	}
	return nil
}

// Insert records one change and returns it as stored, with the identifier the
// database assigned.
func (s *ChangeStore) Insert(ctx context.Context, e model.ChangeEvent) (model.ChangeEvent, error) {
	if e.Service == "" {
		return model.ChangeEvent{}, errors.New("a change event must name a service")
	}
	if e.Kind == "" {
		e.Kind = model.ChangeDeploy
	}
	if e.Environment == "" {
		e.Environment = defaultEnvironment
	}
	if e.OccurredAt.IsZero() {
		return model.ChangeEvent{}, errors.New("a change event must carry the time it happened")
	}
	if e.Source == "" {
		e.Source = "api"
	}

	links, err := marshalMap(e.Links)
	if err != nil {
		return model.ChangeEvent{}, fmt.Errorf("links: %w", err)
	}
	metadata, err := marshalMap(e.Metadata)
	if err != nil {
		return model.ChangeEvent{}, fmt.Errorf("metadata: %w", err)
	}

	const sql = `INSERT INTO change_events
	(kind, service_name, deployment_env, version, previous_version, title, description,
	 author, source, commit_sha, links, metadata, occurred_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
RETURNING id, created_at`

	row := s.client.Pool.QueryRow(ctx, sql,
		e.Kind, e.Service, e.Environment, e.Version, e.PreviousVersion, e.Title, e.Description,
		e.Author, e.Source, e.CommitSHA, links, metadata, e.OccurredAt.UTC())

	if err := row.Scan(&e.ID, &e.CreatedAt); err != nil {
		return model.ChangeEvent{}, fmt.Errorf("insert change event: %w", err)
	}
	e.OccurredAt = e.OccurredAt.UTC()
	e.CreatedAt = e.CreatedAt.UTC()
	return e, nil
}

// row is the part of pgx.Rows scanning needs, so the scan can be tested
// without a database.
type row interface {
	Scan(dest ...any) error
}

func scanChange(r row) (model.ChangeEvent, error) {
	var (
		e               model.ChangeEvent
		links, metadata []byte
	)
	err := r.Scan(&e.ID, &e.Kind, &e.Service, &e.Environment, &e.Version, &e.PreviousVersion,
		&e.Title, &e.Description, &e.Author, &e.Source, &e.CommitSHA,
		&links, &metadata, &e.OccurredAt, &e.CreatedAt)
	if err != nil {
		return model.ChangeEvent{}, fmt.Errorf("scan change event: %w", err)
	}

	if e.Links, err = unmarshalMap(links); err != nil {
		return model.ChangeEvent{}, fmt.Errorf("change event %d links: %w", e.ID, err)
	}
	if e.Metadata, err = unmarshalMap(metadata); err != nil {
		return model.ChangeEvent{}, fmt.Errorf("change event %d metadata: %w", e.ID, err)
	}
	e.OccurredAt = e.OccurredAt.UTC()
	e.CreatedAt = e.CreatedAt.UTC()
	return e, nil
}

func marshalMap(m map[string]string) ([]byte, error) {
	if len(m) == 0 {
		return []byte("{}"), nil
	}
	return json.Marshal(m)
}

// unmarshalMap tolerates a JSONB object whose values are not strings — a
// webhook will eventually post a number — by rendering them rather than
// failing the whole read.
func unmarshalMap(raw []byte) (map[string]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var generic map[string]any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return nil, err
	}
	if len(generic) == 0 {
		return nil, nil
	}

	out := make(map[string]string, len(generic))
	for k, v := range generic {
		switch typed := v.(type) {
		case string:
			out[k] = typed
		case nil:
			out[k] = ""
		default:
			encoded, err := json.Marshal(typed)
			if err != nil {
				return nil, err
			}
			out[k] = string(encoded)
		}
	}
	return out, nil
}
