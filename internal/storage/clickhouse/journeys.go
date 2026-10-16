package clickhouse

import (
	"context"
	"fmt"
	"strings"

	"github.com/helios-io/helios/internal/model"
)

// entryPredicate is what makes a span a business transaction's entry point,
// the same test migration 014 writes into transactions_1m: a server or
// consumer root, and not the pass Next.js closes with next.bubble.
const entryPredicate = "empty(parent_span_id) AND span_kind IN ('server', 'consumer') AND span_attrs['next.bubble'] != 'true'"

// JourneyFunnel reads one journey over a window: how many users reached each
// step, having done every earlier one in order inside the journey's window.
//
// ClickHouse's windowFunnel does the walk: per user, the deepest step reached
// by a chain of entry spans in step order, each within the window of the
// first. The read is over spans, not a rollup — a rollup cannot keep the user
// — so a funnel reaches back as far as spans are kept.
func (q *Queries) JourneyFunnel(ctx context.Context, journey model.Journey, f model.JourneyFilter) (model.Funnel, error) {
	sql, args := buildJourneyFunnelQuery(q.db(), journey, f)
	rows, err := q.client.Conn.Query(ctx, sql, args...)
	if err != nil {
		return model.Funnel{}, fmt.Errorf("query journey funnel: %w", err)
	}
	defer rows.Close()
	byLevel := map[int]uint64{}
	for rows.Next() {
		var (
			level uint8
			users uint64
		)
		if err := rows.Scan(&level, &users); err != nil {
			return model.Funnel{}, fmt.Errorf("scan journey funnel: %w", err)
		}
		byLevel[int(level)] = users
	}
	if err := rows.Err(); err != nil {
		return model.Funnel{}, fmt.Errorf("journey funnel: %w", err)
	}

	funnel := model.Funnel{Journey: journey, Range: f.Range, Steps: model.FunnelFromLevels(journey.Steps, byLevel)}
	sql, args = buildJourneyCoverageQuery(q.db(), journey.Steps[0], f)
	if err := q.client.Conn.QueryRow(ctx, sql, args...).Scan(&funnel.Calls, &funnel.Identified); err != nil {
		return model.Funnel{}, fmt.Errorf("query journey coverage: %w", err)
	}
	return funnel, nil
}

// journeySource is the entry spans of the journey's services, each with its
// user and its transaction's name, over the window.
func journeySource(db string, services []string, f model.JourneyFilter) (string, []any) {
	who, whoArgs := firstAttribute(f.UserAttributes)
	p := &predicates{}
	p.add("timestamp >= ? AND timestamp < ?", f.Range.From, f.Range.To)
	p.add(entryPredicate)
	p.addIn("service_name", services)
	p.addIf(f.Environment != "", "deployment_env = ?", f.Environment)

	args := append([]any{}, whoArgs...)
	args = append(args, p.args...)
	return fmt.Sprintf(`(
	SELECT
		toUInt32(toUnixTimestamp(timestamp)) AS at,
		%s AS who,
		toString(service_name) AS service,
		%s AS name
	FROM %s.spans%s
)`, who, fmt.Sprintf(transactionNameExpr, "toString(span_name)"), db, p.where()), args
}

func buildJourneyFunnelQuery(db string, journey model.Journey, f model.JourneyFilter) (string, []any) {
	source, args := journeySource(db, journey.Services(), f)
	conds := make([]string, len(journey.Steps))
	for i, step := range journey.Steps {
		conds[i] = "(service = ? AND name = ?)"
		args = append(args, step.Service, step.Transaction)
	}
	// The window is a parameter of the aggregate, which ClickHouse takes as
	// a literal only; it is an integer the journey validated, never text.
	return fmt.Sprintf(`SELECT level, count() AS users
FROM (
	SELECT who, windowFunnel(%d)(at, %s) AS level
	FROM %s
	WHERE who != ''
	GROUP BY who
)
WHERE level > 0
GROUP BY level`, journey.WindowMinutes*60, strings.Join(conds, ", "), source), reorder(args, len(args)-2*len(journey.Steps))
}

// reorder moves the step arguments in front of the source's: the step
// conditions appear in the text before the subquery they read from, and
// placeholders bind in the order they appear.
func reorder(args []any, split int) []any {
	out := make([]any, 0, len(args))
	out = append(out, args[split:]...)
	return append(out, args[:split]...)
}

// buildJourneyCoverageQuery counts the first step's entry spans and how many
// carried a user: the difference between "nobody walked through" and "the
// spans do not say who did".
func buildJourneyCoverageQuery(db string, first model.JourneyStep, f model.JourneyFilter) (string, []any) {
	source, args := journeySource(db, []string{first.Service}, f)
	args = append(args, first.Transaction)
	return fmt.Sprintf(`SELECT count() AS calls, countIf(who != '') AS identified
FROM %s
WHERE name = ?`, source), args
}
