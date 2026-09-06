package clickhouse

import (
	"context"
	"fmt"
	"time"

	"github.com/helios-io/helios/internal/model"
)

const (
	// defaultStackLimit is how many distinct stacks a flamegraph returns. A
	// real CPU profile of a busy service has a few thousand; past that the
	// rows are worth a fraction of a percent each and cost more to draw than
	// they explain.
	defaultStackLimit = 2000
	maxStackLimit     = 20000
)

func boundedStackLimit(n int) int {
	switch {
	case n <= 0:
		return defaultStackLimit
	case n > maxStackLimit:
		return maxStackLimit
	default:
		return n
	}
}

// profilePredicates is shared by every profile query so the flamegraph and its
// total can never be computed over different rows.
func profilePredicates(f model.ProfileFilter) *predicates {
	p := &predicates{}
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.addIf(f.Service != "", "service_name = ?", f.Service)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addIf(f.ProfileType != "", "profile_type = ?", f.ProfileType)
	p.addIf(f.SampleType != "", "sample_type = ?", f.SampleType)
	p.addScope("service_name", f.AllowedServices)
	return p
}

func buildFlamegraphQuery(db string, f model.ProfileFilter) (string, []any) {
	p := profilePredicates(f)
	limit := boundedStackLimit(f.Limit)

	sql := fmt.Sprintf(`SELECT
	stack,
	sum(value) AS value
FROM %s.profiles%s
GROUP BY stack
ORDER BY value DESC
LIMIT ?`, db, p.where())

	return sql, append(p.args, limit)
}

// buildFlamegraphTotalQuery sums every matching row, including the stacks the
// limit cuts. Percentages in the console are computed against this and not
// against the rows it received.
func buildFlamegraphTotalQuery(db string, f model.ProfileFilter) (string, []any) {
	p := profilePredicates(f)
	sql := fmt.Sprintf(`SELECT
	sum(value) AS total,
	any(sample_unit) AS unit
FROM %s.profiles%s`, db, p.where())
	return sql, p.args
}

// Flamegraph returns the ranked stacks of one measurement.
//
// The sample type is resolved first when the caller did not name one: a
// console opening a service for the first time knows the profile type at most,
// and summing alloc_objects with alloc_space would produce a number that means
// nothing.
func (q *Queries) Flamegraph(ctx context.Context, f model.ProfileFilter) (model.Flamegraph, error) {
	if f.SampleType == "" {
		resolved, err := q.defaultSampleType(ctx, f)
		if err != nil {
			return model.Flamegraph{}, err
		}
		f.SampleType = resolved
	}

	out := model.Flamegraph{
		Service:     f.Service,
		ProfileType: f.ProfileType,
		SampleType:  f.SampleType,
	}
	if f.SampleType == "" {
		// Nothing was ever received for this filter; an empty graph is the
		// honest answer and costs no further queries.
		return out, nil
	}

	sql, args := buildFlamegraphQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return model.Flamegraph{}, fmt.Errorf("query flamegraph: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var row model.FlameRow
		if err := rows.Scan(&row.Stack, &row.Value); err != nil {
			return model.Flamegraph{}, fmt.Errorf("scan flame row: %w", err)
		}
		out.Shown += row.Value
		out.Rows = append(out.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return model.Flamegraph{}, fmt.Errorf("iterate flame rows: %w", err)
	}

	totalSQL, totalArgs := buildFlamegraphTotalQuery(q.db(), f)
	if err := q.client.Conn.QueryRow(ctx, totalSQL, totalArgs...).Scan(&out.Total, &out.Unit); err != nil {
		return model.Flamegraph{}, fmt.Errorf("query flamegraph total: %w", err)
	}
	out.Truncated = len(out.Rows) >= boundedStackLimit(f.Limit) && out.Shown < out.Total

	return out, nil
}

func buildProfileTypesQuery(db string, f model.ProfileFilter) (string, []any) {
	p := &predicates{}
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.addIf(f.Service != "", "service_name = ?", f.Service)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	p.addScope("service_name", f.AllowedServices)

	sql := fmt.Sprintf(`SELECT
	service_name,
	deployment_env,
	profile_type,
	sample_type,
	sample_unit,
	count() AS samples,
	max(timestamp) AS last_seen
FROM %s.profiles%s
GROUP BY service_name, deployment_env, profile_type, sample_type, sample_unit
ORDER BY service_name, profile_type, sample_type`, db, p.where())

	return sql, p.args
}

// ProfileTypes lists what the instance has actually received, so the console's
// pickers only ever offer a combination that returns rows.
func (q *Queries) ProfileTypes(ctx context.Context, f model.ProfileFilter) ([]model.ProfileTypeSummary, error) {
	sql, args := buildProfileTypesQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query profile types: %w", err)
	}
	defer rows.Close()

	var out []model.ProfileTypeSummary
	for rows.Next() {
		var (
			s    model.ProfileTypeSummary
			last time.Time
		)
		if err := rows.Scan(&s.Service, &s.Environment, &s.ProfileType, &s.SampleType, &s.Unit, &s.Samples, &last); err != nil {
			return nil, fmt.Errorf("scan profile type: %w", err)
		}
		s.LastSeen = last.UTC()
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate profile types: %w", err)
	}
	return out, nil
}

// defaultSampleType picks the measurement with the most rows for the filter.
// For a CPU profile that is the only one; for a heap profile it is whichever
// the runtime writes most of, and the console overrides it as soon as the user
// picks.
func (q *Queries) defaultSampleType(ctx context.Context, f model.ProfileFilter) (string, error) {
	types, err := q.ProfileTypes(ctx, model.ProfileFilter{
		Range:           f.Range,
		Service:         f.Service,
		Environment:     f.Environment,
		AllowedServices: f.AllowedServices,
	})
	if err != nil {
		return "", err
	}

	var (
		best  string
		count uint64
	)
	for _, t := range types {
		if f.ProfileType != "" && t.ProfileType != f.ProfileType {
			continue
		}
		if t.Samples > count {
			best, count = t.SampleType, t.Samples
		}
	}
	return best, nil
}
