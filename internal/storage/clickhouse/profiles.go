package clickhouse

import (
	"context"
	"fmt"

	"github.com/helios-io/helios/internal/model"
)

// The profiling pillar's reads and its one write. A frame is stored as
// "function\tfile:line" (profiles.Frame); the function is the part before
// the tab, which is what the top-functions table ranks, and the whole frame
// of a leaf is a source line.

const (
	defaultProfileLimit = 50
	maxProfileLimit     = 500
)

// ProfileWriter inserts profile rows.
type ProfileWriter struct{ client *Client }

func NewProfileWriter(c *Client) *ProfileWriter { return &ProfileWriter{client: c} }

const insertProfiles = `INSERT INTO %s.profiles (
	timestamp, service_name, service_version, deployment_env,
	profile_type, sample_type, sample_unit, stack, value, labels
)`

// WriteProfiles inserts one profile's rows in one batch.
func (w *ProfileWriter) WriteProfiles(ctx context.Context, rows []model.ProfileSample) error {
	if len(rows) == 0 {
		return nil
	}
	batch, err := w.client.Conn.PrepareBatch(ctx, fmt.Sprintf(insertProfiles, quoteIdent(w.client.Database)))
	if err != nil {
		return fmt.Errorf("prepare profile batch: %w", err)
	}
	for i := range rows {
		r := &rows[i]
		stack := r.Stack
		if stack == nil {
			stack = []string{}
		}
		if err := batch.Append(r.Timestamp, r.Service, r.Version, r.Environment,
			r.ProfileType, r.SampleType, r.SampleUnit, stack, r.Value, nonNilMap(r.Labels)); err != nil {
			return fmt.Errorf("append profile sample of %s: %w", r.Service, err)
		}
	}
	if err := batch.Send(); err != nil {
		return fmt.Errorf("send profile batch of %d: %w", len(rows), err)
	}
	return nil
}

func profilePredicates(f model.ProfileFilter) *predicates {
	p := &predicates{}
	p.add("service_name = ?", f.Service)
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)
	return p
}

// buildProfileKindsQuery is every profile and sample type the service sent in
// the window, the most sampled first.
func buildProfileKindsQuery(db string, f model.ProfileFilter) (string, []any) {
	p := profilePredicates(f)
	sql := fmt.Sprintf(`SELECT profile_type, sample_type, any(sample_unit) AS unit,
	count() AS samples, uniqExact(timestamp) AS profiles
FROM %s.profiles%s
GROUP BY profile_type, sample_type
ORDER BY samples DESC, profile_type, sample_type`, db, p.where())
	return sql, p.args
}

// buildProfileFunctionsQuery ranks the functions of one kind by their own
// value. A function is counted once per sample however often it recurses.
func buildProfileFunctionsQuery(db string, f model.ProfileFilter) (string, []any) {
	p := profilePredicates(f)
	p.add("profile_type = ?", f.ProfileType)
	p.add("sample_type = ?", f.SampleType)
	sql := fmt.Sprintf(`SELECT fn AS function,
	sumIf(value, fn = leaf_fn) AS self,
	sum(value) AS total
FROM (
	SELECT value,
		arrayDistinct(arrayMap(f -> splitByChar('\t', f)[1], stack)) AS fns,
		splitByChar('\t', leaf)[1] AS leaf_fn
	FROM %s.profiles%s
)
ARRAY JOIN fns AS fn
GROUP BY fn
ORDER BY self DESC, total DESC, fn
LIMIT %d`, db, p.where(), profileLimit(f.Limit))
	return sql, p.args
}

// buildProfileLinesQuery ranks the leaf frames, function and place, by value:
// the line in a hot function that is hot.
func buildProfileLinesQuery(db string, f model.ProfileFilter) (string, []any) {
	p := profilePredicates(f)
	p.add("profile_type = ?", f.ProfileType)
	p.add("sample_type = ?", f.SampleType)
	sql := fmt.Sprintf(`SELECT splitByChar('\t', leaf)[1] AS function,
	if(length(splitByChar('\t', leaf)) > 1, splitByChar('\t', leaf)[2], '') AS location,
	sum(value) AS self
FROM %s.profiles%s
GROUP BY function, location
ORDER BY self DESC, function, location
LIMIT %d`, db, p.where(), profileLimit(f.Limit))
	return sql, p.args
}

func buildProfileTotalQuery(db string, f model.ProfileFilter) (string, []any) {
	p := profilePredicates(f)
	p.add("profile_type = ?", f.ProfileType)
	p.add("sample_type = ?", f.SampleType)
	return fmt.Sprintf(`SELECT sum(value) FROM %s.profiles%s`, db, p.where()), p.args
}

func profileLimit(limit int) int {
	switch {
	case limit <= 0:
		return defaultProfileLimit
	case limit > maxProfileLimit:
		return maxProfileLimit
	}
	return limit
}

// preferredSampleTypes is the measurement read when the request names none:
// time on CPU, memory held, memory allocated, time waited, then whatever came.
var preferredSampleTypes = []string{"cpu", "inuse_space", "alloc_space", "delay", "contentions", "goroutine", "samples"}

// pickKind is the requested kind, or the one a reader most likely wants.
func pickKind(kinds []model.ProfileKind, profileType, sampleType string) (model.ProfileKind, bool) {
	var candidates []model.ProfileKind
	for _, k := range kinds {
		if (profileType == "" || k.ProfileType == profileType) && (sampleType == "" || k.SampleType == sampleType) {
			candidates = append(candidates, k)
		}
	}
	if len(candidates) == 0 {
		return model.ProfileKind{}, false
	}
	if profileType == "" {
		// The busiest profile type, as the kinds query sorts them.
		profileType = candidates[0].ProfileType
	}
	for _, want := range preferredSampleTypes {
		for _, k := range candidates {
			if k.ProfileType == profileType && k.SampleType == want {
				return k, true
			}
		}
	}
	for _, k := range candidates {
		if k.ProfileType == profileType {
			return k, true
		}
	}
	return candidates[0], true
}

// ProfileTop is one service's profiles of one kind in the window: its kinds,
// its functions and its lines.
func (q *Queries) ProfileTop(ctx context.Context, f model.ProfileFilter) (model.ProfileTop, error) {
	out := model.ProfileTop{Range: f.Range, Kinds: []model.ProfileKind{}, Functions: []model.ProfileFunction{}, Lines: []model.ProfileLine{}}

	sql, args := buildProfileKindsQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return out, fmt.Errorf("query profile kinds: %w", err)
	}
	for rows.Next() {
		var k model.ProfileKind
		if err := rows.Scan(&k.ProfileType, &k.SampleType, &k.Unit, &k.Samples, &k.Profiles); err != nil {
			rows.Close()
			return out, fmt.Errorf("scan profile kind: %w", err)
		}
		out.Kinds = append(out.Kinds, k)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("iterate profile kinds: %w", err)
	}

	kind, ok := pickKind(out.Kinds, f.ProfileType, f.SampleType)
	if !ok {
		return out, nil
	}
	f.ProfileType, f.SampleType = kind.ProfileType, kind.SampleType
	out.ProfileType, out.SampleType, out.Unit = kind.ProfileType, kind.SampleType, kind.Unit

	sql, args = buildProfileTotalQuery(q.db(), f)
	if err := q.client.Conn.QueryRow(ctx, sql, args...).Scan(&out.Total); err != nil {
		return out, fmt.Errorf("query profile total: %w", err)
	}

	sql, args = buildProfileFunctionsQuery(q.db(), f)
	rows, err = q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return out, fmt.Errorf("query profile functions: %w", err)
	}
	for rows.Next() {
		var fn model.ProfileFunction
		if err := rows.Scan(&fn.Function, &fn.Self, &fn.Total); err != nil {
			rows.Close()
			return out, fmt.Errorf("scan profile function: %w", err)
		}
		out.Functions = append(out.Functions, fn)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("iterate profile functions: %w", err)
	}

	sql, args = buildProfileLinesQuery(q.db(), f)
	rows, err = q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return out, fmt.Errorf("query profile lines: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var l model.ProfileLine
		if err := rows.Scan(&l.Function, &l.Location, &l.Self); err != nil {
			return out, fmt.Errorf("scan profile line: %w", err)
		}
		out.Lines = append(out.Lines, l)
	}
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("iterate profile lines: %w", err)
	}
	return out, nil
}
