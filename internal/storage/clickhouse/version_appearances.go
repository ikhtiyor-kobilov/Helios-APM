package clickhouse

import (
	"context"
	"fmt"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// A deploy no pipeline reported is still in the telemetry: the spans of a new
// build carry a service.version nobody sent before. These reads find those
// builds for the version watcher, which writes them into the change log.

const (
	// versionGap is how far before a build's first minute the service is read
	// for the build it replaced. A build that served anywhere in it is not
	// new: a pod restarting, or one replica of a mixed fleet coming back.
	versionGap = time.Hour
	// maxVersionCandidates bounds one read. A fleet that rolls out more builds
	// than this in one window is worked through over the next ticks.
	maxVersionCandidates = 100
)

// buildVersionCandidatesQuery is every build whose first minute in the window
// is after `cutoff`: one that was already serving when the window opened has
// its first minute at the window's start and is left out here.
func buildVersionCandidatesQuery(db string, window model.TimeRange, cutoff time.Time) (string, []any) {
	sql := fmt.Sprintf(`SELECT
	service_name,
	deployment_env,
	toString(service_version) AS version,
	min(ts) AS first_seen
FROM %s.service_ops_1m
WHERE ts >= ? AND ts < ?
  AND span_kind IN ('server', 'consumer')
  AND service_version != ''
GROUP BY service_name, deployment_env, version
HAVING first_seen >= ?
ORDER BY first_seen
LIMIT %d`, db, maxVersionCandidates)
	return sql, []any{window.From, window.To, cutoff}
}

// buildVersionsBeforeQuery is what one service served in the gap before a
// build's first minute: the one still serving last comes first, and of two
// serving side by side the busier. By calls alone, a build that lived twelve
// minutes lost to the one before it, and the next deploy named the wrong one.
func buildVersionsBeforeQuery(db string, service, env string, before time.Time) (string, []any) {
	sql := fmt.Sprintf(`SELECT
	toString(service_version) AS version,
	sum(calls) AS calls
FROM %s.service_ops_1m
WHERE service_name = ? AND deployment_env = ?
  AND ts >= ? AND ts < ?
  AND span_kind IN ('server', 'consumer')
GROUP BY version
ORDER BY max(ts) DESC, calls DESC, version`, db)
	return sql, []any{service, env, before.Add(-versionGap), before}
}

// buildFirstSpanQuery is a build's first span inside its first minute: the
// instant the change is recorded at, and the trace that proves it.
func buildFirstSpanQuery(db string, service, env, version string, minute time.Time) (string, []any) {
	sql := fmt.Sprintf(`SELECT
	min(timestamp) AS first,
	lower(hex(argMin(trace_id, timestamp))) AS trace
FROM %s.spans
WHERE service_name = ? AND deployment_env = ? AND service_version = ?
  AND span_kind IN ('server', 'consumer')
  AND timestamp >= ? AND timestamp < ?`, db)
	return sql, []any{service, env, version, minute, minute.Add(time.Minute)}
}

// VersionAppearances lists the builds first seen in the window, oldest first.
// A build counts when the service served a different one in the hour before
// it and this one not at all: a service that was silent for that hour gives
// no build to compare with, and is left out rather than guessed at.
func (q *Queries) VersionAppearances(ctx context.Context, window model.TimeRange) ([]model.VersionAppearance, error) {
	// Two minutes in: the window's first bucket is the one that holds
	// From, and a build serving then has its first minute there or in the
	// next one, which a late rollup row can still fill.
	cutoff := window.From.Truncate(time.Minute).Add(2 * time.Minute)
	sql, args := buildVersionCandidatesQuery(q.db(), window, cutoff)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query version candidates: %w", err)
	}
	var candidates []model.VersionAppearance
	for rows.Next() {
		var c model.VersionAppearance
		if err := rows.Scan(&c.Service, &c.Environment, &c.Version, &c.FirstSeen); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan version candidate: %w", err)
		}
		candidates = append(candidates, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate version candidates: %w", err)
	}

	out := make([]model.VersionAppearance, 0, len(candidates))
	for _, c := range candidates {
		previous, fresh, err := q.versionBefore(ctx, c)
		if err != nil {
			return nil, err
		}
		if !fresh {
			continue
		}
		c.PreviousVersion = previous
		if err := q.firstSpan(ctx, &c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// versionBefore is the build that served last in the gap before c, and
// whether c is new: absent from the gap while something else served.
func (q *Queries) versionBefore(ctx context.Context, c model.VersionAppearance) (string, bool, error) {
	sql, args := buildVersionsBeforeQuery(q.db(), c.Service, c.Environment, c.FirstSeen)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return "", false, fmt.Errorf("query versions before %s@%s: %w", c.Service, c.Version, err)
	}
	defer rows.Close()
	var (
		previous string
		served   bool
	)
	for rows.Next() {
		var (
			version string
			calls   uint64
		)
		if err := rows.Scan(&version, &calls); err != nil {
			return "", false, fmt.Errorf("scan version before: %w", err)
		}
		if version == c.Version {
			return "", false, rows.Err()
		}
		if !served {
			previous, served = version, true
		}
	}
	return previous, served, rows.Err()
}

// firstSpan refines c's first minute to its first span. A rollup row whose
// spans have aged out keeps the minute and names no trace.
func (q *Queries) firstSpan(ctx context.Context, c *model.VersionAppearance) error {
	sql, args := buildFirstSpanQuery(q.db(), c.Service, c.Environment, c.Version, c.FirstSeen)
	var (
		first time.Time
		trace string
	)
	if err := q.client.Conn.QueryRow(ctx, sql, args...).Scan(&first, &trace); err != nil {
		return fmt.Errorf("query first span of %s@%s: %w", c.Service, c.Version, err)
	}
	// min() over no rows is the epoch, not an error.
	if first.After(c.FirstSeen.Add(-time.Second)) {
		c.FirstSeen = first.UTC()
		c.FirstTraceID = trace
	}
	return nil
}
