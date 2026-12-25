package clickhouse

import (
	"context"
	"fmt"
	"strings"

	"github.com/sirius-io/sirius/internal/model"
)

// buildREDPerServiceQuery is buildREDQuery for many services at once, one
// series each: the same rows, grouped by service as well as by bucket.
//
// The alert evaluator fits a baseline per deviation rule, and default
// protection gives every discovered service one; read one service at a time
// that was, at a thousand services, the busiest query in the system — one
// twelve-hour series per rule per tick.
func buildREDPerServiceQuery(db string, f model.REDFilter) (string, []any) {
	sql, args := buildREDQuery(db, model.REDFilter{
		Range:           f.Range,
		Kind:            f.Kind,
		Environment:     f.Environment,
		Step:            f.Step,
		AllowedServices: f.AllowedServices,
	})
	sql = strings.Replace(sql, "SELECT\n\ttoDateTime(", "SELECT\n\tservice_name,\n\ttoDateTime(", 1)
	sql = strings.Replace(sql, "GROUP BY bucket\nORDER BY bucket", "GROUP BY service_name, bucket\nORDER BY service_name, bucket", 1)
	return sql, args
}

// REDPerService returns one RED series per service named in
// f.AllowedServices, in one query. A service with no rows in the window has
// an empty series rather than no entry, so the caller can tell "read, and
// quiet" from "not read".
func (q *Queries) REDPerService(ctx context.Context, f model.REDFilter) (map[string]model.REDSeries, error) {
	step := boundedStep(f.Step)
	out := make(map[string]model.REDSeries, len(f.AllowedServices))
	for _, name := range f.AllowedServices {
		out[name] = model.REDSeries{Service: name, Range: f.Range, StepSeconds: int(step.Seconds()), Points: []model.REDPoint{}}
	}
	if len(f.AllowedServices) == 0 {
		return out, nil
	}

	sql, args := buildREDPerServiceQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query red series per service: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			service string
			point   model.REDPoint
			calls   uint64
			errs    uint64
			latency []float64
		)
		if err := rows.Scan(&service, &point.Timestamp, &calls, &errs, &latency); err != nil {
			return nil, fmt.Errorf("scan red point: %w", err)
		}
		point.RED = model.NewRED(calls, errs, quantilesFrom(latency), bucketWindow(point.Timestamp, step, f.Range, tierClock()))
		series := out[service]
		series.Points = append(series.Points, point)
		out[service] = series
	}
	return out, rows.Err()
}
