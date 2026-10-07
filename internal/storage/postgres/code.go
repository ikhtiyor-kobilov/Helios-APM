package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/helios-io/helios/internal/code"
)

// The code intelligence store.
//
// The one decision worth explaining is how an index run is applied: whole
// files at a time, inside a transaction. A parsed file's symbols, relations,
// routes and findings are replaced together, and an incremental run touches
// only the files the commit range changed.
//
// Not row-by-row upserts, because a half-applied index is worse than a stale
// one: the call graph would hold edges into symbols that no longer exist, and
// every path walked through them would be fiction rendered with full
// confidence.

// CodeStore reads and writes the code intelligence tables.
type CodeStore struct {
	client *Client
}

// NewCodeStore returns a store over the pool.
func NewCodeStore(c *Client) *CodeStore { return &CodeStore{client: c} }

// ErrRepositoryNotFound is returned when an id or a service maps to nothing.
var ErrRepositoryNotFound = errors.New("repository not found")

const repositoryColumns = `id, name, provider, url, project_identifier, default_branch, local_path,
	services, languages, auth_secret_ref, indexing_status, indexed_commit, indexed_at, last_error,
	created_at, updated_at, access_token`

func scanRepository(row pgx.Row) (code.Repository, error) {
	var (
		repo      code.Repository
		indexedAt *time.Time
	)
	err := row.Scan(&repo.ID, &repo.Name, &repo.Provider, &repo.URL, &repo.ProjectIdentifier,
		&repo.DefaultBranch, &repo.LocalPath, &repo.Services, &repo.Languages, &repo.AuthSecretRef,
		&repo.Status, &repo.IndexedCommit, &indexedAt, &repo.LastError, &repo.CreatedAt, &repo.UpdatedAt,
		&repo.AccessToken)
	if err != nil {
		return code.Repository{}, err
	}
	repo.HasToken = repo.AccessToken != ""
	if indexedAt != nil {
		repo.IndexedAt = *indexedAt
	}
	return repo, nil
}

// CreateRepository stores a new connected repository.
func (s *CodeStore) CreateRepository(ctx context.Context, repo code.Repository) (code.Repository, error) {
	repo = repo.Normalize()
	if err := repo.Validate(); err != nil {
		return code.Repository{}, err
	}
	const stmt = `INSERT INTO code_repositories
		(name, provider, url, project_identifier, default_branch, local_path, services, auth_secret_ref, indexing_status, access_token)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING ` + repositoryColumns
	return scanRepository(s.client.Pool.QueryRow(ctx, stmt,
		repo.Name, repo.Provider, repo.URL, repo.ProjectIdentifier, repo.DefaultBranch,
		repo.LocalPath, repo.Services, repo.AuthSecretRef, repo.Status, repo.AccessToken))
}

// Repository reads one repository by id.
func (s *CodeStore) Repository(ctx context.Context, id int64) (code.Repository, error) {
	repo, err := scanRepository(s.client.Pool.QueryRow(ctx,
		`SELECT `+repositoryColumns+` FROM code_repositories WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return code.Repository{}, ErrRepositoryNotFound
	}
	return repo, err
}

// RepositoryForService finds the repository that builds a runtime service.
//
// One repository per service: when a service is listed by more than one, the
// oldest wins, deterministically, rather than the query returning whichever
// row the planner reached first.
func (s *CodeStore) RepositoryForService(ctx context.Context, service string) (code.Repository, error) {
	repo, err := scanRepository(s.client.Pool.QueryRow(ctx,
		`SELECT `+repositoryColumns+` FROM code_repositories WHERE $1 = ANY (services) ORDER BY id LIMIT 1`,
		service))
	if errors.Is(err, pgx.ErrNoRows) {
		return code.Repository{}, ErrRepositoryNotFound
	}
	return repo, err
}

// ListRepositories returns every connected repository.
func (s *CodeStore) ListRepositories(ctx context.Context) ([]code.Repository, error) {
	rows, err := s.client.Pool.Query(ctx, `SELECT `+repositoryColumns+` FROM code_repositories ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list repositories: %w", err)
	}
	defer rows.Close()

	repositories := []code.Repository{}
	for rows.Next() {
		repo, err := scanRepository(rows)
		if err != nil {
			return nil, fmt.Errorf("scan repository: %w", err)
		}
		repositories = append(repositories, repo)
	}
	return repositories, rows.Err()
}

// DeleteRepository removes a repository and, by cascade, everything indexed
// from it.
func (s *CodeStore) DeleteRepository(ctx context.Context, id int64) error {
	tag, err := s.client.Pool.Exec(ctx, `DELETE FROM code_repositories WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete repository: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrRepositoryNotFound
	}
	return nil
}

// SetIndexingStatus records where a repository is in its lifecycle.
func (s *CodeStore) SetIndexingStatus(ctx context.Context, id int64, status code.IndexStatus, failure string) error {
	_, err := s.client.Pool.Exec(ctx,
		`UPDATE code_repositories SET indexing_status = $2, last_error = $3, updated_at = now() WHERE id = $1`,
		id, status, failure)
	return err
}

// ApplyIndex writes one index run.
//
// Full runs replace the repository's facts; incremental runs replace only the
// files the run parsed and delete the ones the commit range removed. Both in
// one transaction, for the reason at the top of this file.
func (s *CodeStore) ApplyIndex(ctx context.Context, index code.Index) error {
	tx, err := s.client.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if index.Mode == code.ModeFull {
		for _, table := range []string{"code_symbols", "code_relations", "code_routes", "code_call_budgets"} {
			if _, err := tx.Exec(ctx, `DELETE FROM `+table+` WHERE repository_id = $1`, index.RepositoryID); err != nil {
				return fmt.Errorf("clear %s: %w", table, err)
			}
		}
	} else {
		touched := append(append([]string{}, index.Files...), index.RemovedFiles...)
		for _, table := range []string{"code_symbols", "code_relations", "code_routes", "code_call_budgets"} {
			if _, err := tx.Exec(ctx,
				`DELETE FROM `+table+` WHERE repository_id = $1 AND file = ANY ($2)`,
				index.RepositoryID, touched); err != nil {
				return fmt.Errorf("clear %s: %w", table, err)
			}
		}
	}

	for _, symbol := range index.Symbols {
		if _, err := tx.Exec(ctx,
			`INSERT INTO code_symbols
				(repository_id, file, package, symbol, symbol_type, receiver, start_line, end_line, signature, exported, commit_sha)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
			 ON CONFLICT (repository_id, file, symbol, start_line) DO UPDATE
			 SET end_line = EXCLUDED.end_line, signature = EXCLUDED.signature, commit_sha = EXCLUDED.commit_sha`,
			index.RepositoryID, symbol.File, symbol.Package, symbol.Qualified(), symbol.Kind, symbol.Receiver,
			symbol.StartLine, symbol.EndLine, symbol.Signature, symbol.Exported, index.Commit); err != nil {
			return fmt.Errorf("insert symbol %s: %w", symbol.Qualified(), err)
		}
	}
	for _, relation := range index.Relations {
		if _, err := tx.Exec(ctx,
			`INSERT INTO code_relations (repository_id, source_symbol, target_symbol, relation_type, file, line)
			 VALUES ($1,$2,$3,$4,$5,$6)`,
			index.RepositoryID, relation.From, relation.To, relation.Type, relation.File, relation.Line); err != nil {
			return fmt.Errorf("insert relation: %w", err)
		}
	}
	for _, route := range index.Routes {
		if _, err := tx.Exec(ctx,
			`INSERT INTO code_routes (repository_id, method, route, route_shape, handler, controller, file, line)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
			index.RepositoryID, route.Method, route.Path, code.RouteShape(route.Path),
			route.Handler, route.Controller, route.File, route.Line); err != nil {
			return fmt.Errorf("insert route: %w", err)
		}
	}

	for _, budget := range index.Budgets {
		if _, err := tx.Exec(ctx,
			`INSERT INTO code_call_budgets
				(repository_id, file, line, symbol, callee, call_kind, timeout_ms, commit_sha)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
			 ON CONFLICT (repository_id, file, line, callee) DO UPDATE
			 SET timeout_ms = EXCLUDED.timeout_ms, symbol = EXCLUDED.symbol,
			     call_kind = EXCLUDED.call_kind, commit_sha = EXCLUDED.commit_sha`,
			index.RepositoryID, budget.File, budget.Line, budget.Symbol, budget.Callee,
			budget.Kind, budget.TimeoutMS, index.Commit); err != nil {
			return fmt.Errorf("insert call budget %s:%d: %w", budget.File, budget.Line, err)
		}
	}

	// Findings are upserted rather than replaced, so first_seen survives a
	// re-index and "how long has this been here" stays answerable. The ones
	// that are gone are deleted per parsed file below.
	if len(index.Files) > 0 {
		if _, err := tx.Exec(ctx,
			`DELETE FROM code_findings WHERE repository_id = $1 AND file = ANY ($2)
			 AND finding_id <> ALL ($3)`,
			index.RepositoryID, append(append([]string{}, index.Files...), index.RemovedFiles...),
			findingIDs(index.Findings)); err != nil {
			return fmt.Errorf("clear findings: %w", err)
		}
	}
	for _, finding := range index.Findings {
		if _, err := tx.Exec(ctx,
			`INSERT INTO code_findings
				(repository_id, finding_id, rule_id, rule, severity, file, line, function, evidence, explanation, recommendation, commit_sha)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
			 ON CONFLICT (repository_id, finding_id) DO UPDATE
			 SET severity = EXCLUDED.severity, evidence = EXCLUDED.evidence,
			     commit_sha = EXCLUDED.commit_sha, last_seen = now()`,
			index.RepositoryID, finding.ID, finding.RuleID, finding.Rule, finding.Severity, finding.File,
			finding.Line, finding.Function, finding.Evidence, finding.Explanation, finding.Recommendation,
			index.Commit); err != nil {
			return fmt.Errorf("insert finding %s: %w", finding.ID, err)
		}
	}

	if _, err := tx.Exec(ctx,
		`INSERT INTO code_index_runs
			(repository_id, commit_sha, previous_commit, mode, files_indexed, files_skipped, symbols, findings, duration_ms, error, started_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		index.RepositoryID, index.Commit, index.PreviousCommit, index.Mode, len(index.Files),
		index.FilesSkipped, len(index.Symbols), len(index.Findings),
		index.Duration.Milliseconds(), joinErrors(index.Errors), index.StartedAt); err != nil {
		return fmt.Errorf("record run: %w", err)
	}

	if _, err := tx.Exec(ctx,
		`UPDATE code_repositories
		 SET indexed_commit = $2, indexed_at = now(), indexing_status = 'ready',
		     languages = $3, last_error = '', updated_at = now()
		 WHERE id = $1`,
		index.RepositoryID, index.Commit, index.Languages); err != nil {
		return fmt.Errorf("update repository: %w", err)
	}
	return tx.Commit(ctx)
}

func findingIDs(findings []code.Finding) []string {
	ids := make([]string, 0, len(findings))
	for _, finding := range findings {
		ids = append(ids, finding.ID)
	}
	return ids
}

func joinErrors(errs []string) string {
	if len(errs) == 0 {
		return ""
	}
	out := errs[0]
	for _, err := range errs[1:] {
		out += "; " + err
	}
	return truncateText(out, 2000)
}

func truncateText(in string, limit int) string {
	if len(in) <= limit {
		return in
	}
	return in[:limit]
}

// LoadIndex reads a repository's facts back into the in-memory shape the
// mapping engine queries.
//
// Whole-repository rather than per-query: the symbol index for a service-sized
// repository is a few megabytes, the mapping walks it dozens of times per
// investigation, and a round trip per stack frame would put a database query
// inside a loop — which is a defect this very package has a rule for.
func (s *CodeStore) LoadIndex(ctx context.Context, repositoryID int64) (code.Index, error) {
	index := code.Index{RepositoryID: repositoryID}

	rows, err := s.client.Pool.Query(ctx,
		`SELECT file, package, symbol, symbol_type, receiver, start_line, end_line, signature, exported, commit_sha
		 FROM code_symbols WHERE repository_id = $1 ORDER BY file, start_line`, repositoryID)
	if err != nil {
		return index, fmt.Errorf("load symbols: %w", err)
	}
	for rows.Next() {
		var (
			symbol    code.Symbol
			qualified string
		)
		if err := rows.Scan(&symbol.File, &symbol.Package, &qualified, &symbol.Kind, &symbol.Receiver,
			&symbol.StartLine, &symbol.EndLine, &symbol.Signature, &symbol.Exported, &index.Commit); err != nil {
			rows.Close()
			return index, fmt.Errorf("scan symbol: %w", err)
		}
		symbol.Name = qualified
		if symbol.Receiver != "" {
			symbol.Name = trimPrefix(qualified, symbol.Receiver+".")
		}
		index.Symbols = append(index.Symbols, symbol)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return index, err
	}

	relations, err := s.client.Pool.Query(ctx,
		`SELECT source_symbol, target_symbol, relation_type, file, line
		 FROM code_relations WHERE repository_id = $1`, repositoryID)
	if err != nil {
		return index, fmt.Errorf("load relations: %w", err)
	}
	for relations.Next() {
		var relation code.Relation
		if err := relations.Scan(&relation.From, &relation.To, &relation.Type, &relation.File, &relation.Line); err != nil {
			relations.Close()
			return index, fmt.Errorf("scan relation: %w", err)
		}
		index.Relations = append(index.Relations, relation)
	}
	relations.Close()
	if err := relations.Err(); err != nil {
		return index, err
	}

	routes, err := s.client.Pool.Query(ctx,
		`SELECT method, route, handler, controller, file, line FROM code_routes WHERE repository_id = $1`, repositoryID)
	if err != nil {
		return index, fmt.Errorf("load routes: %w", err)
	}
	for routes.Next() {
		var route code.Route
		if err := routes.Scan(&route.Method, &route.Path, &route.Handler, &route.Controller, &route.File, &route.Line); err != nil {
			routes.Close()
			return index, fmt.Errorf("scan route: %w", err)
		}
		index.Routes = append(index.Routes, route)
	}
	routes.Close()
	if err := routes.Err(); err != nil {
		return index, err
	}

	budgets, err := s.client.Pool.Query(ctx,
		`SELECT file, line, symbol, callee, call_kind, timeout_ms
		 FROM code_call_budgets WHERE repository_id = $1 ORDER BY file, line`, repositoryID)
	if err != nil {
		return index, fmt.Errorf("load call budgets: %w", err)
	}
	for budgets.Next() {
		var budget code.TimeoutBudget
		if err := budgets.Scan(&budget.File, &budget.Line, &budget.Symbol, &budget.Callee,
			&budget.Kind, &budget.TimeoutMS); err != nil {
			budgets.Close()
			return index, fmt.Errorf("scan call budget: %w", err)
		}
		index.Budgets = append(index.Budgets, budget)
	}
	budgets.Close()
	if err := budgets.Err(); err != nil {
		return index, err
	}

	index.Findings, err = s.ListFindings(ctx, code.FindingFilter{RepositoryID: repositoryID})
	if err != nil {
		return index, err
	}
	return index, nil
}

func trimPrefix(value, prefix string) string {
	if len(value) > len(prefix) && value[:len(prefix)] == prefix {
		return value[len(prefix):]
	}
	return value
}

// ListFindings reads static findings, filtered.
func (s *CodeStore) ListFindings(ctx context.Context, filter code.FindingFilter) ([]code.Finding, error) {
	stmt := `SELECT finding_id, rule_id, rule, severity, file, line, function, evidence, explanation, recommendation
		FROM code_findings WHERE repository_id = $1
		AND ($2 = '' OR rule_id = $2) AND ($3 = '' OR file = $3)
		ORDER BY file, line, rule_id`
	args := []any{filter.RepositoryID, filter.RuleID, filter.File}
	if filter.Limit > 0 {
		stmt += fmt.Sprintf(" LIMIT %d", filter.Limit)
	}
	rows, err := s.client.Pool.Query(ctx, stmt, args...)
	if err != nil {
		return nil, fmt.Errorf("list findings: %w", err)
	}
	defer rows.Close()

	findings := []code.Finding{}
	for rows.Next() {
		var finding code.Finding
		if err := rows.Scan(&finding.ID, &finding.RuleID, &finding.Rule, &finding.Severity, &finding.File,
			&finding.Line, &finding.Function, &finding.Evidence, &finding.Explanation, &finding.Recommendation); err != nil {
			return nil, fmt.Errorf("scan finding: %w", err)
		}
		findings = append(findings, finding)
	}
	return findings, rows.Err()
}

// SaveHotspots stores one scoring window's results.
func (s *CodeStore) SaveHotspots(ctx context.Context, repositoryID int64, service string, from, to time.Time, hotspots []code.Hotspot) error {
	batch := &pgx.Batch{}
	for _, hotspot := range hotspots {
		var lastChange *time.Time
		if !hotspot.LastChange.IsZero() {
			changed := hotspot.LastChange
			lastChange = &changed
		}
		batch.Queue(
			`INSERT INTO code_hotspots
				(repository_id, service, file, line, function, hotspot_score, runtime_error_score,
				 latency_score, frequency_score, change_score, errors, executions, latency_ns,
				 last_change, window_from, window_to)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
			 ON CONFLICT (repository_id, service, file, line, window_from, window_to) DO UPDATE
			 SET hotspot_score = EXCLUDED.hotspot_score, runtime_error_score = EXCLUDED.runtime_error_score,
			     latency_score = EXCLUDED.latency_score, frequency_score = EXCLUDED.frequency_score,
			     change_score = EXCLUDED.change_score, errors = EXCLUDED.errors,
			     executions = EXCLUDED.executions, latency_ns = EXCLUDED.latency_ns,
			     computed_at = now()`,
			repositoryID, service, hotspot.File, hotspot.Line, hotspot.Function, hotspot.Score,
			hotspot.ErrorScore, hotspot.LatencyScore, hotspot.FrequencyScore, hotspot.ChangeScore,
			hotspot.Errors, hotspot.Executions, hotspot.LatencyNS, lastChange, from, to)
	}
	if batch.Len() == 0 {
		return nil
	}
	results := s.client.Pool.SendBatch(ctx, batch)
	defer results.Close()
	for range hotspots {
		if _, err := results.Exec(); err != nil {
			return fmt.Errorf("save hotspot: %w", err)
		}
	}
	return nil
}

// ListHotspots reads the most recent scoring window, hottest first.
func (s *CodeStore) ListHotspots(ctx context.Context, repositoryID int64, limit int) ([]code.Hotspot, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.client.Pool.Query(ctx,
		`SELECT file, line, function, hotspot_score, runtime_error_score, latency_score,
		        frequency_score, change_score, errors, executions, latency_ns, last_change
		 FROM code_hotspots WHERE repository_id = $1
		 ORDER BY computed_at DESC, hotspot_score DESC LIMIT $2`, repositoryID, limit)
	if err != nil {
		return nil, fmt.Errorf("list hotspots: %w", err)
	}
	defer rows.Close()

	hotspots := []code.Hotspot{}
	for rows.Next() {
		var (
			hotspot    code.Hotspot
			lastChange *time.Time
		)
		if err := rows.Scan(&hotspot.File, &hotspot.Line, &hotspot.Function, &hotspot.Score,
			&hotspot.ErrorScore, &hotspot.LatencyScore, &hotspot.FrequencyScore, &hotspot.ChangeScore,
			&hotspot.Errors, &hotspot.Executions, &hotspot.LatencyNS, &lastChange); err != nil {
			return nil, fmt.Errorf("scan hotspot: %w", err)
		}
		if lastChange != nil {
			hotspot.LastChange = *lastChange
		}
		hotspot.Grade = code.Grade(hotspot.Score)
		hotspots = append(hotspots, hotspot)
	}
	return hotspots, rows.Err()
}

// The service depends on exactly this surface; asserted here rather than
// discovered at wiring time.
var _ code.Store = (*CodeStore)(nil)
