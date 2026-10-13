package alerting

import (
	"context"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// The history a deviation rule fits against, kept for one baseline step.
//
// Keyed by what the series is of — service, operation, environment — not by
// rule: three rules on one service's latency, errors and throughput fit the
// same series, and default protection writes exactly that.

type baselineKey struct {
	service, operation, environment string
}

type baselineCache struct {
	// step is the baseline step the entries were read in; a new step
	// empties the cache, since the newest point has closed.
	step   time.Time
	series map[baselineKey]model.REDSeries
}

func (r *Runner) cachedBaselines(now time.Time) map[baselineKey]model.REDSeries {
	step := now.Truncate(baselineStep)
	if !r.baselines.step.Equal(step) || r.baselines.series == nil {
		r.baselines = baselineCache{step: step, series: map[baselineKey]model.REDSeries{}}
	}
	return r.baselines.series
}

// prefetchBaselines reads, in one query per environment, the history of
// every service a deviation rule watches as a whole (no operation) and the
// cache does not already hold.
func (r *Runner) prefetchBaselines(ctx context.Context, rules []Rule, now time.Time) {
	batch, ok := r.opts.Series.(BatchSeries)
	if !ok {
		return
	}
	r.baselineMu.Lock()
	defer r.baselineMu.Unlock()
	cached := r.cachedBaselines(now)

	wanted := map[string][]string{} // environment -> services
	seen := map[baselineKey]bool{}
	for _, rule := range rules {
		if rule.Kind != KindBaselineDeviation || rule.Service == "" || rule.Operation != "" {
			continue
		}
		key := baselineKey{service: rule.Service, environment: rule.Environment}
		if _, ok := cached[key]; ok || seen[key] {
			continue
		}
		seen[key] = true
		wanted[rule.Environment] = append(wanted[rule.Environment], rule.Service)
	}
	for environment, services := range wanted {
		got, err := batch.REDPerService(ctx, model.REDFilter{
			Environment:     environment,
			Range:           model.TimeRange{From: now.Add(-baselineWindow), To: now},
			Step:            baselineStep,
			AllowedServices: services,
		})
		if err != nil {
			// Left to the per-rule read, which will log it if it fails too.
			r.logger.Warn("baseline series could not be read in one batch", "services", len(services), "error", err)
			continue
		}
		for service, series := range got {
			cached[baselineKey{service: service, environment: environment}] = series
		}
	}
}

// baselineSeries is one rule's history: from the cache, or read and cached.
func (r *Runner) baselineSeries(ctx context.Context, rule Rule, now time.Time) (model.REDSeries, error) {
	key := baselineKey{service: rule.Service, operation: rule.Operation, environment: rule.Environment}
	r.baselineMu.Lock()
	series, ok := r.cachedBaselines(now)[key]
	r.baselineMu.Unlock()
	if ok {
		return series, nil
	}
	series, err := r.opts.Series.RED(ctx, model.REDFilter{
		Service:     rule.Service,
		Operation:   rule.Operation,
		Environment: rule.Environment,
		Range:       model.TimeRange{From: now.Add(-baselineWindow), To: now},
		Step:        baselineStep,
	})
	if err != nil {
		return model.REDSeries{}, err
	}
	r.baselineMu.Lock()
	r.cachedBaselines(now)[key] = series
	r.baselineMu.Unlock()
	return series, nil
}
