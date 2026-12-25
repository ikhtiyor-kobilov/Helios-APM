package clickhouse

import (
	"context"
	"fmt"

	"github.com/sirius-io/sirius/internal/model"
)

// TransactionSeries is one transaction over time: its RED numbers per bucket,
// and its calls per bucket sorted into the scorecard.
//
// Every bucket is graded against the same baseline — the transaction's median
// over the week before the window — so the stacked bars read as one ruler laid
// along the window. Grading each bucket against itself would make a slow hour
// look normal by definition.
//
// Three reads: the buckets, the baseline, and the window as a whole for the
// case the baseline is missing, where the transaction is graded against its
// own median and the answer says so.
func (q *Queries) TransactionSeries(ctx context.Context, f model.TransactionSeriesFilter) (model.TransactionSeries, error) {
	step := boundedStep(f.Step)
	series := model.TransactionSeries{
		Service: f.Service, Name: f.Name, Range: f.Range,
		StepSeconds: int(step.Seconds()),
		Points:      make([]model.TransactionPoint, 0, 64),
	}

	sql, args := buildTransactionSeriesQuery(q.db(), f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return model.TransactionSeries{}, fmt.Errorf("query transaction series: %w", err)
	}
	ladders := make([][]uint64, 0, 64)
	for rows.Next() {
		var (
			point   model.TransactionPoint
			calls   uint64
			errs    uint64
			latency []float64
			under   []float64
		)
		if err := rows.Scan(&point.Timestamp, &calls, &errs, &latency, &under); err != nil {
			rows.Close()
			return model.TransactionSeries{}, fmt.Errorf("scan transaction point: %w", err)
		}
		point.RED = model.NewRED(calls, errs, quantilesFrom(latency), bucketWindow(point.Timestamp, step, f.Range, tierClock()))
		series.Points = append(series.Points, point)
		ladders = append(ladders, countsFrom(under))
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return model.TransactionSeries{}, err
	}
	if len(series.Points) == 0 {
		return series, nil
	}

	one := model.TransactionFilter{Range: f.Range, Environment: f.Environment, Service: f.Service, Name: f.Name}
	baselines, err := q.transactionBaselines(ctx, one)
	if err != nil {
		return model.TransactionSeries{}, err
	}
	whole, wholeLadders, err := q.transactions(ctx, one, f.Range)
	if err != nil {
		return model.TransactionSeries{}, err
	}

	key := [2]string{f.Service, f.Name}
	baseline, known := baselines[key]
	if !known && len(whole) > 0 {
		baseline = whole[0].Latency.P50
	}
	if len(whole) > 0 {
		health := model.ClassifyTransactionWith(whole[0].Calls, whole[0].Errors, wholeLadders[key],
			model.LatencyLadder, baseline, !known, f.Thresholds)
		series.Health = &health
	}

	gradeTransactionPoints(series.Points, ladders, baseline, !known, f.Thresholds)
	return series, nil
}

// gradeTransactionPoints sorts each bucket's calls into the scorecard against
// one baseline.
func gradeTransactionPoints(points []model.TransactionPoint, ladders [][]uint64, baselineNs uint64, estimated bool, fixed *model.TransactionThresholds) {
	for i := range points {
		var under []uint64
		if i < len(ladders) {
			under = ladders[i]
		}
		health := model.ClassifyTransactionWith(points[i].Calls, points[i].Errors, under,
			model.LatencyLadder, baselineNs, estimated, fixed)
		points[i].Normal = health.Normal
		points[i].Slow = health.Slow
		points[i].VerySlow = health.VerySlow
		points[i].Stalled = health.Stalled
		points[i].Failed = health.Failed
	}
}

func buildTransactionSeriesQuery(db string, f model.TransactionSeriesFilter) (string, []any) {
	stepSeconds := int64(boundedStep(f.Step).Seconds())
	src, srcArgs := tieredSource(db, "transactions", f.Range, boundedStep(f.Step))

	p := &predicates{}
	p.add("service = ?", f.Service)
	p.add("name = ?", f.Name)
	p.add("ts >= ? AND ts < ?", f.Range.From, f.Range.To)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)

	sql := fmt.Sprintf(`SELECT
	toDateTime(intDiv(toUnixTimestamp(ts), ?) * ?) AS bucket,
	sum(calls)  AS calls,
	sum(errors) AS errors,
	%s AS latency,
	arrayMap(count -> toFloat64(count), sumForEachMerge(fast)) AS under
FROM %s%s
GROUP BY bucket
ORDER BY bucket`, transactionQuantiles, src, p.where())

	args := append([]any{stepSeconds, stepSeconds}, srcArgs...)
	return sql, append(args, p.args...)
}
