package clickhouse

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// maxReleaseOperations bounds each build's operation list. The comparison is
// read for its worst rows; the thousandth endpoint is not one of them.
const maxReleaseOperations = 200

// buildReleasesQuery is one row per build and operation of one service.
//
// Server and consumer spans only, like every other service rollup: the build
// is judged on what it was asked to do, not on what it called.
// Releases stay on the minute tier on purpose: first_seen and last_seen are
// when a build appeared and left, and read from the hour tier they would be
// rounded to the hour. One service's rows are few enough not to need it.
func buildReleasesQuery(db string, f model.ReleaseFilter) (string, []any) {
	p := &predicates{}
	p.add("service_name = ?", f.Service)
	p.add("ts >= ? AND ts < ?", f.Range.From, f.Range.To)
	p.add("span_kind IN ('server', 'consumer')")
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)

	sql := fmt.Sprintf(`SELECT
	%s AS version,
	toString(span_name) AS operation,
	min(ts) AS first_seen,
	max(ts) AS last_seen,
	sum(calls) AS calls,
	sum(errors) AS errors,
	%s AS latency
FROM %s.service_ops_1m%s
GROUP BY version, operation
ORDER BY version, calls DESC
LIMIT %d BY version`, releaseSide(f), latencyLevels, db, p.where(), maxReleaseOperations)
	return sql, p.args
}

// buildReleaseTotalsQuery is each build's own RED. It cannot be summed from
// the operation rows: percentiles do not add.
func buildReleaseTotalsQuery(db string, f model.ReleaseFilter) (string, []any) {
	p := &predicates{}
	p.add("service_name = ?", f.Service)
	p.add("ts >= ? AND ts < ?", f.Range.From, f.Range.To)
	p.add("span_kind IN ('server', 'consumer')")
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)

	sql := fmt.Sprintf(`SELECT
	%s AS version,
	min(ts) AS first_seen,
	max(ts) AS last_seen,
	sum(calls) AS calls,
	sum(errors) AS errors,
	%s AS latency
FROM %s.service_ops_1m%s
GROUP BY version`, releaseSide(f), latencyLevels, db, p.where())
	return sql, p.args
}

// releaseSide is what a row is grouped under: its build, or — with SplitAt —
// which side of a deploy it fell on. The instant is written into the SQL as a
// number rather than bound, because it sits in the SELECT list ahead of the
// WHERE clause's placeholders and an integer cannot inject anything.
func releaseSide(f model.ReleaseFilter) string {
	if f.SplitAt.IsZero() {
		return "toString(service_version)"
	}
	return fmt.Sprintf("if(ts < toDateTime(%d), '%s', '%s')", f.SplitAt.Unix(), model.DeployBefore, model.DeployAfter)
}

// Releases lists a service's builds in the window, newest first.
func (q *Queries) Releases(ctx context.Context, f model.ReleaseFilter) ([]model.Release, error) {
	byVersion := map[string]*model.Release{}

	sql, args := buildReleaseTotalsQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query releases: %w", err)
	}
	for rows.Next() {
		var (
			r           model.Release
			calls, errs uint64
			latency     []float64
		)
		if err := rows.Scan(&r.Version, &r.FirstSeen, &r.LastSeen, &calls, &errs, &latency); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan release: %w", err)
		}
		r.RED = model.NewRED(calls, errs, quantilesFrom(latency), activeFor(r.FirstSeen, r.LastSeen))
		r.Operations = []model.ReleaseOperation{}
		byVersion[r.Version] = &r
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate releases: %w", err)
	}

	sql, args = buildReleasesQuery(q.db(), f)
	rows, err = q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query release operations: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			version, name       string
			firstSeen, lastSeen time.Time
			calls, errs         uint64
			latency             []float64
		)
		if err := rows.Scan(&version, &name, &firstSeen, &lastSeen, &calls, &errs, &latency); err != nil {
			return nil, fmt.Errorf("scan release operation: %w", err)
		}
		r, ok := byVersion[version]
		if !ok {
			continue
		}
		r.Operations = append(r.Operations, model.ReleaseOperation{
			Name: name,
			RED:  model.NewRED(calls, errs, quantilesFrom(latency), activeFor(firstSeen, lastSeen)),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate release operations: %w", err)
	}

	out := make([]model.Release, 0, len(byVersion))
	for _, r := range byVersion {
		out = append(out, *r)
	}
	sortReleases(out)
	return out, nil
}

// sortReleases puts the newest build first: the one a deploy just put out is
// the one being asked about.
func sortReleases(releases []model.Release) {
	sort.SliceStable(releases, func(i, j int) bool {
		if !releases[i].FirstSeen.Equal(releases[j].FirstSeen) {
			return releases[i].FirstSeen.After(releases[j].FirstSeen)
		}
		return releases[i].Version > releases[j].Version
	})
}

// activeFor is how long a build was answering, for its rate: a build that ran
// for ten minutes of a day is not a build with a tiny throughput. The last
// bucket counts in full.
func activeFor(first, last time.Time) time.Duration {
	return last.Sub(first) + time.Minute
}
