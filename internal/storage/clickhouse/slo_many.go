package clickhouse

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/slo"
)

// SLIWindowsMany counts every window for every objective in one query per
// subject kind — the SLO list and the burn evaluator's read.
//
// Per objective, even batched by window, a thousand objectives were a
// thousand queries: the list timed out and the evaluator could not finish a
// tick inside its interval. Here the rollup is grouped by what an objective
// can select on — service, operation, environment — and by band, and each
// objective sums the groups it covers in Go. Counts add, and the latency
// ladder comes back as the merged array, so an objective's answer is the
// answer its own query gave.

type sliGroup struct {
	service, operation, environment string
	band                            int
	total, errors                   uint64
	fast                            []uint64
}

func buildSLIManyQuery(db string, source sliSource, services, environments []string, now time.Time, windows []time.Duration) (string, []any) {
	var band strings.Builder
	args := make([]any, 0, len(windows))
	band.WriteString("multiIf(")
	for i, w := range windows[:len(windows)-1] {
		fmt.Fprintf(&band, "ts >= ?, %d, ", i)
		args = append(args, now.Add(-w))
	}
	fmt.Fprintf(&band, "%d)", len(windows)-1)

	longest := model.TimeRange{From: now.Add(-windows[len(windows)-1]), To: now}
	var minuteFrom time.Time
	if len(windows) > 1 {
		minuteFrom = now.Add(-windows[len(windows)-2])
	}
	src, srcArgs := tieredSourceFrom(db, source.base, longest, 0, minuteFrom)
	args = append(args, srcArgs...)

	p := &predicates{}
	p.add("ts >= ? AND ts < ?", longest.From, longest.To)
	p.addIf(source.byKind, "span_kind = 'server'")
	p.addIn(source.service, services)
	if environments != nil {
		p.addIn("deployment_env", environments)
	}

	sql := fmt.Sprintf(`SELECT
	toString(%s) AS service,
	toString(%s) AS operation,
	toString(deployment_env) AS environment,
	%s AS band,
	sum(%s) AS events,
	sum(errors) AS failed,
	sumForEachMerge(fast) AS under
FROM %s%s
GROUP BY service, operation, environment, band`, source.service, source.name, band.String(), source.total, src, p.where())
	return sql, append(args, p.args...)
}

func (q *Queries) SLIWindowsMany(ctx context.Context, objectives []slo.Objective, now time.Time, windows []time.Duration) (map[int64]map[time.Duration]slo.Counts, error) {
	all := append([]time.Duration{}, windows...)
	for _, o := range objectives {
		all = append(all, o.Window())
	}
	sorted := sortedWindows(all)
	out := make(map[int64]map[time.Duration]slo.Counts, len(objectives))
	if len(sorted) == 0 || len(objectives) == 0 {
		return out, nil
	}

	bySubject := map[slo.Subject][]slo.Objective{}
	for _, o := range objectives {
		bySubject[o.Subject.OrDefault()] = append(bySubject[o.Subject.OrDefault()], o)
	}
	for subject, group := range bySubject {
		source := sourceFor(SLIFilter{Subject: subject})
		services, environments := selectors(group)
		sql, args := buildSLIManyQuery(q.db(), source, services, environments, now, sorted)
		rows, err := q.client.Conn.Query(ctx, sql, args...)
		if err != nil {
			return nil, fmt.Errorf("query sli windows for %d objectives: %w", len(group), err)
		}
		var groups []sliGroup
		for rows.Next() {
			var g sliGroup
			var b uint8
			var under []uint64
			if err := rows.Scan(&g.service, &g.operation, &g.environment, &b, &g.total, &g.errors, &under); err != nil {
				rows.Close()
				return nil, fmt.Errorf("scan sli group: %w", err)
			}
			g.band, g.fast = int(b), under
			groups = append(groups, g)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		for _, o := range group {
			out[o.ID] = cumulate(sorted, bandsFor(o, groups))
		}
	}
	return out, nil
}

// selectors are the services and environments a set of objectives names;
// environments is nil when any objective spans every environment.
func selectors(objectives []slo.Objective) ([]string, []string) {
	services := map[string]bool{}
	environments := map[string]bool{}
	anyEnvironment := false
	for _, o := range objectives {
		services[o.Service] = true
		if o.Environment == "" {
			anyEnvironment = true
		}
		environments[o.Environment] = true
	}
	list := func(m map[string]bool) []string {
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		return out
	}
	if anyEnvironment {
		return list(services), nil
	}
	return list(services), list(environments)
}

// bandsFor sums the groups one objective covers, band by band.
func bandsFor(o slo.Objective, groups []sliGroup) map[int]slo.Counts {
	index, _ := slo.LadderIndex(o.LatencyThresholdMs)
	bands := map[int]slo.Counts{}
	for _, g := range groups {
		if g.service != o.Service ||
			(o.Operation != "" && g.operation != o.Operation) ||
			(o.Environment != "" && g.environment != o.Environment) {
			continue
		}
		good := g.total - min(g.errors, g.total)
		if o.Kind == slo.KindLatency {
			good = 0
			if index < len(g.fast) {
				good = g.fast[index]
			}
		}
		c := bands[g.band]
		c.Total += g.total
		c.Good += good
		bands[g.band] = c
	}
	return bands
}
