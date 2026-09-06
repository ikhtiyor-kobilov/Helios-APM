package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/investigate"
	"github.com/helios-io/helios/internal/model"
)

// The computed investigations, and the index that makes them comparable.
//
// An investigation is superseded rather than updated: it is evidence, and an
// operator who read one at 03:10 has to be able to find what they read. The
// index on (incident_id, computed_at DESC) makes "the current one" a
// single-row lookup anyway, so keeping the history costs a row rather than a
// query.

const investigationColumns = `id, incident_id, range_from, range_to, root_component,
	root_score, severity, first_bad_at, playbook_id, document, engine, source, computed_at`

// InvestigationStore reads and writes computed investigations.
type InvestigationStore struct {
	client *Client
}

func NewInvestigationStore(c *Client) *InvestigationStore { return &InvestigationStore{client: c} }

// The worker writes through this, so it has to satisfy what the worker needs.
// Asserted here rather than discovered at wiring time.
var _ investigate.Store = (*InvestigationStore)(nil)

// SaveInvestigation stores a new investigation and its links.
//
// Both in one transaction: an investigation whose links did not land would be
// invisible to every cross-incident question, which is a silent half-write
// rather than a failure anybody notices.
func (s *InvestigationStore) SaveInvestigation(ctx context.Context, inv investigate.Investigation, links []investigate.Link) (investigate.Investigation, error) {
	document, err := inv.Document()
	if err != nil {
		return investigate.Investigation{}, fmt.Errorf("encode investigation: %w", err)
	}

	tx, err := s.client.Pool.Begin(ctx)
	if err != nil {
		return investigate.Investigation{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	row := tx.QueryRow(ctx, `
		INSERT INTO investigations
			(incident_id, range_from, range_to, root_component, root_score, severity,
			 first_bad_at, playbook_id, document, engine, source, computed_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		RETURNING `+investigationColumns,
		nullableID(inv.IncidentID), inv.Range.From, inv.Range.To,
		inv.RootComponent(), inv.RootScore(), severityOrDefault(inv.Severity.Level),
		inv.FirstBadAt(), inv.PlaybookID(), document, inv.Engine, sourceOrDefault(inv.Source),
		inv.ComputedAt)

	saved, err := scanInvestigation(row)
	if err != nil {
		return investigate.Investigation{}, fmt.Errorf("insert investigation: %w", err)
	}

	for _, link := range links {
		if _, err := tx.Exec(ctx, `
			INSERT INTO investigation_links (investigation_id, incident_id, kind, reference, weight)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (investigation_id, kind, reference) DO UPDATE SET weight = EXCLUDED.weight`,
			saved.ID, nullableID(inv.IncidentID), link.Kind, link.Reference, link.Weight); err != nil {
			return investigate.Investigation{}, fmt.Errorf("insert investigation link: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return investigate.Investigation{}, fmt.Errorf("commit: %w", err)
	}
	return saved, nil
}

// LatestInvestigation returns the current analysis of one incident.
func (s *InvestigationStore) LatestInvestigation(ctx context.Context, incidentID int64) (investigate.Investigation, error) {
	row := s.client.Pool.QueryRow(ctx,
		"SELECT "+investigationColumns+` FROM investigations
		 WHERE incident_id = $1 ORDER BY computed_at DESC LIMIT 1`, incidentID)

	inv, err := scanInvestigation(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return investigate.Investigation{}, fmt.Errorf("%w: no investigation for incident %d", model.ErrNotFound, incidentID)
	}
	return inv, err
}

// IncidentFeatures reads the past investigations similarity compares against.
//
// It reads the stored documents rather than recomputing: an incident from
// three months ago cannot be re-investigated at all, because the spans it was
// computed from aged out weeks earlier. This is the only copy that still
// exists, which is the whole reason the document is stored.
func (s *InvestigationStore) IncidentFeatures(ctx context.Context, limit int) ([]causal.IncidentFeatures, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}

	// One row per incident: its most recent investigation, joined to the
	// incident's own writing, which is the half a human contributed and the
	// half worth showing when a match is found.
	rows, err := s.client.Pool.Query(ctx, `
		SELECT DISTINCT ON (i.incident_id)
			i.incident_id, i.document, inc.title, inc.root_cause, inc.lessons,
			inc.started_at, inc.resolved_at
		FROM investigations i
		JOIN incidents inc ON inc.id = i.incident_id
		ORDER BY i.incident_id, i.computed_at DESC
		LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("query incident features: %w", err)
	}
	defer rows.Close()

	out := make([]causal.IncidentFeatures, 0, limit)
	for rows.Next() {
		var (
			incidentID                int64
			document                  []byte
			title, rootCause, lessons string
			startedAt                 time.Time
			resolvedAt                *time.Time
		)
		if err := rows.Scan(&incidentID, &document, &title, &rootCause, &lessons, &startedAt, &resolvedAt); err != nil {
			return nil, fmt.Errorf("scan incident features: %w", err)
		}

		var stored investigate.Investigation
		if err := json.Unmarshal(document, &stored); err != nil {
			// A document this build cannot read is a document from a build
			// that wrote it differently. Skipping it loses one comparison;
			// failing here would lose the whole feature.
			continue
		}
		stored.IncidentID = incidentID
		out = append(out, stored.Features(title, rootCause, lessons, startedAt.UTC(), resolvedAt))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate incident features: %w", err)
	}
	return out, nil
}

// IncidentsByReference answers the cross-incident questions from the links
// table: which incidents this deploy caused, where else this fingerprint has
// appeared, what else this dependency has broken.
func (s *InvestigationStore) IncidentsByReference(ctx context.Context, kind, reference string, limit int) ([]int64, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.client.Pool.Query(ctx, `
		SELECT DISTINCT incident_id FROM investigation_links
		WHERE kind = $1 AND reference = $2
		ORDER BY incident_id DESC
		LIMIT $3`, kind, reference, limit)
	if err != nil {
		return nil, fmt.Errorf("query investigation links: %w", err)
	}
	defer rows.Close()

	out := make([]int64, 0, limit)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan investigation link: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func scanInvestigation(row scanner) (investigate.Investigation, error) {
	var (
		id, incidentID int64
		rangeFrom      time.Time
		rangeTo        time.Time
		rootComponent  string
		rootScore      float32
		severity       string
		firstBadAt     *time.Time
		playbookID     string
		document       []byte
		engine, source string
		computedAt     time.Time
	)
	if err := row.Scan(&id, &incidentID, &rangeFrom, &rangeTo, &rootComponent, &rootScore,
		&severity, &firstBadAt, &playbookID, &document, &engine, &source, &computedAt); err != nil {
		return investigate.Investigation{}, err
	}

	var inv investigate.Investigation
	if err := json.Unmarshal(document, &inv); err != nil {
		return investigate.Investigation{}, fmt.Errorf("decode investigation: %w", err)
	}
	// The denormalised columns win over what the document says: they are what
	// every list query reads, and a disagreement between the two would show up
	// as a list that contradicts the page it links to.
	inv.ID = id
	inv.IncidentID = incidentID
	inv.Range = model.TimeRange{From: rangeFrom.UTC(), To: rangeTo.UTC()}
	inv.Engine = engine
	inv.Source = source
	inv.ComputedAt = computedAt.UTC()
	return inv, nil
}

func severityOrDefault(level model.AnomalySeverity) string {
	if level == "" {
		return string(model.SeverityLow)
	}
	return string(level)
}

func sourceOrDefault(source string) string {
	switch source {
	case investigate.SourceWorker, investigate.SourceManual, investigate.SourceDetection:
		return source
	default:
		return investigate.SourceWorker
	}
}

// InvestigatorLockKey is the advisory-lock key the investigation worker holds.
//
// A different constant from the evaluator's, and deliberately so: the two loops
// are independent and either replica may hold either lock. Sharing one key
// would mean the replica running alerting also had to be the one computing
// investigations, and a slow investigation would then delay every alert.
const InvestigatorLockKey int64 = 0x48454C494F5302 // "HELIOS" and the next purpose byte

// InvestigatorLock is the lock this store's investigation worker should hold.
// It hangs off the store for the same reason the evaluator's does: so a caller
// cannot pick a key that collides with another lock.
func (s *InvestigationStore) InvestigatorLock() *AdvisoryLock {
	return NewAdvisoryLock(s.client, InvestigatorLockKey)
}
