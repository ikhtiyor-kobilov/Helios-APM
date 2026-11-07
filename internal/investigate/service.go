package investigate

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/playbook"
)

// The per-service answers: what normal looks like, how healthy it is now, why
// it is red, and what would break if it stopped.
//
// They are on the Engine rather than in causal because each one needs several
// reads in a particular order; the judgements they are made of are all in
// causal, where they can be tested without a store.

// DNA profiles a service against its own recent history.
//
// The reference window is the stretch immediately before the one being asked
// about, four times as wide. Not "the same hour yesterday": a service deployed
// this morning has no yesterday, and a comparison that silently has no data is
// worse than one against a shorter but real baseline.
func (e *Engine) DNA(ctx context.Context, service, environment string, window model.TimeRange, allowed []string) (model.ServiceDNA, error) {
	reference := model.TimeRange{From: baselineWindow(window).From, To: window.From}

	referenceRED, err := e.telemetry.RED(ctx, model.REDFilter{
		Range: reference, Service: service, Environment: environment,
		Kind: model.KindServer.String(), Step: step,
	})
	if err != nil {
		return model.ServiceDNA{}, fmt.Errorf("investigate: reference series for %s: %w", service, err)
	}
	currentRED, err := e.telemetry.RED(ctx, model.REDFilter{
		Range: window, Service: service, Environment: environment,
		Kind: model.KindServer.String(), Step: step,
	})
	if err != nil {
		return model.ServiceDNA{}, fmt.Errorf("investigate: current series for %s: %w", service, err)
	}

	measures := []causal.DNAMeasureInput{
		dnaMeasure("throughput", "per_second", referenceRED, currentRED, model.MetricRate, causal.DirectionBoth),
		dnaMeasure("p50 latency", "ns", referenceRED, currentRED, model.MetricLatencyP50, causal.DirectionUp),
		dnaMeasure("p95 latency", "ns", referenceRED, currentRED, model.MetricLatencyP95, causal.DirectionUp),
		dnaMeasure("p99 latency", "ns", referenceRED, currentRED, model.MetricLatencyP99, causal.DirectionUp),
		dnaMeasure("error rate", "ratio", referenceRED, currentRED, model.MetricErrorRate, causal.DirectionUp),
	}

	// The rest of the profile is not derivable from the request series. A
	// service that is slow because its CPU is full and one that is slow
	// because its database is look identical in RED, and the whole point of a
	// profile is to separate them.
	//
	// Each of these is two bounded aggregates over one named service, which is
	// what the page beside it already costs. Nothing that fails here fails the
	// profile: an estate with no resource exporter gets a shorter profile, not
	// an error.
	filter := model.SignalFilter{
		Range: window, Environment: environment, Service: service, AllowedServices: allowed,
	}
	referenceFilter := filter
	referenceFilter.Range = reference

	measures = append(measures, e.dnaTimeoutRate(ctx, filter, referenceFilter)...)
	measures = append(measures, e.dnaResources(ctx, service, filter, referenceFilter)...)
	measures = append(measures, e.dnaDependencies(ctx, service, environment, window, reference, allowed)...)

	profile := causal.DNA(causal.DNAInput{
		Service:     service,
		Environment: environment,
		Reference:   reference,
		Current:     window,
		Measures:    measures,
	})
	return profile, nil
}

// dnaTimeoutRate is the share of requests that timed out, then and now.
//
// It is its own measure rather than part of the error rate because a timeout
// is the one failure whose cause is always somewhere else: an error rate that
// rose entirely through timeouts is a dependency problem wearing the caller's
// name.
func (e *Engine) dnaTimeoutRate(ctx context.Context, current, reference model.SignalFilter) []causal.DNAMeasureInput {
	now, err := e.signals.SignalCounts(ctx, current)
	if err != nil {
		e.logger.Warn("investigate: timeout rate unavailable", "service", current.Service, "error", err)
		return nil
	}
	measure := causal.DNAMeasureInput{
		Name: "timeout rate", Unit: "ratio", Direction: causal.DirectionUp,
		Current: rateOf(now.Timeouts, now.Requests),
	}
	if before, err := e.signals.SignalCounts(ctx, reference); err == nil && before.Requests > 0 {
		measure.Reference = []float64{rateOf(before.Timeouts, before.Requests)}
	}
	if measure.Current == 0 && len(measure.Reference) == 0 {
		return nil
	}
	return []causal.DNAMeasureInput{measure}
}

// dnaResources adds the saturation measures, and only the ones something
// actually exported. A CPU line reading 0% where no exporter exists is a
// statement about the machine that nobody measured.
func (e *Engine) dnaResources(ctx context.Context, service string, current, reference model.SignalFilter) []causal.DNAMeasureInput {
	now, err := e.signals.Resources(ctx, current)
	if err != nil {
		e.logger.Warn("investigate: resource metrics unavailable", "service", service, "error", err)
		return nil
	}
	before, _ := e.signals.Resources(ctx, reference)

	snapshot, ok := now[service]
	if !ok {
		return nil
	}
	was := before[service]

	out := make([]causal.DNAMeasureInput, 0, 4)
	add := func(name, unit string, currentValue, referenceValue float64, direction int) {
		if currentValue == 0 && referenceValue == 0 {
			return
		}
		measure := causal.DNAMeasureInput{
			Name: name, Unit: unit, Current: currentValue, Direction: direction,
		}
		if referenceValue != 0 {
			measure.Reference = []float64{referenceValue}
		}
		out = append(out, measure)
	}
	add("cpu", "ratio", snapshot.CPU, was.CPU, causal.DirectionUp)
	add("memory", "ratio", snapshot.Memory, was.Memory, causal.DirectionUp)
	add("cpu throttled", "ratio", snapshot.CPUThrottled, was.CPUThrottled, causal.DirectionUp)
	add("queue lag", "seconds", snapshot.QueueLagSeconds, was.QueueLagSeconds, causal.DirectionUp)
	add("cache hit ratio", "ratio", snapshot.CacheHitRatio, was.CacheHitRatio, causal.DirectionDown)
	return out
}

// dnaDependencies profiles what the service calls, split by what kind of thing
// it is calling.
//
// One "dependency latency" number averages a 200µs cache read with a 40ms API
// call and describes neither, so the databases and the caches are separated
// out and the rest is the general figure.
func (e *Engine) dnaDependencies(ctx context.Context, service, environment string, window, reference model.TimeRange, allowed []string) []causal.DNAMeasureInput {
	now, err := e.telemetry.Service(ctx, service, model.ServiceFilter{
		Range: window, Environment: environment, AllowedServices: allowed,
	})
	if err != nil {
		return nil
	}
	before, _ := e.telemetry.Service(ctx, service, model.ServiceFilter{
		Range: reference, Environment: environment, AllowedServices: allowed,
	})

	kinds := []struct {
		name  string
		match func(string) bool
	}{
		{"dependency latency", func(string) bool { return true }},
		{"database latency", func(c string) bool { return c == "db" }},
		{"cache latency", func(c string) bool { return c == "cache" }},
	}

	out := make([]causal.DNAMeasureInput, 0, len(kinds))
	for _, kind := range kinds {
		current, ok := weightedP99(now.Downstreams, kind.match)
		if !ok {
			continue
		}
		measure := causal.DNAMeasureInput{
			Name: kind.name, Unit: "ns", Current: current, Direction: causal.DirectionUp,
		}
		if was, ok := weightedP99(before.Downstreams, kind.match); ok {
			measure.Reference = []float64{was}
		}
		out = append(out, measure)
	}
	return out
}

// weightedP99 is the call-weighted p99 across the matching dependencies. A
// plain mean would let one rarely-called dependency dominate the number that
// describes all of them.
func weightedP99(dependencies []model.Dependency, match func(string) bool) (float64, bool) {
	var weighted, calls float64
	for _, dependency := range dependencies {
		if !match(dependency.ConnectionType) || dependency.Calls == 0 {
			continue
		}
		weighted += float64(dependency.Latency.P99) * float64(dependency.Calls)
		calls += float64(dependency.Calls)
	}
	if calls == 0 {
		return 0, false
	}
	return weighted / calls, true
}

func rateOf(part, whole uint64) float64 {
	if whole == 0 {
		return 0
	}
	return float64(part) / float64(whole)
}

// dnaMeasure projects one metric out of both windows.
//
// The current value is the mean over the window rather than its last bucket: a
// single bucket is one minute of a distribution, and "the p99 changed" should
// not be decided by whichever minute the page happened to load in.
func dnaMeasure(name, unit string, reference, current model.REDSeries, metric model.MetricKind, direction int) causal.DNAMeasureInput {
	return causal.DNAMeasureInput{
		Name:      name,
		Unit:      unit,
		Reference: reference.Metric(metric).Values(),
		Current:   meanOf(current.Metric(metric).Values()),
		Direction: direction,
	}
}

func meanOf(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	var sum float64
	for _, v := range values {
		sum += v
	}
	return sum / float64(len(values))
}

// Health scores one service out of 100.
func (e *Engine) Health(ctx context.Context, service, environment string, window model.TimeRange, allowed []string) (model.HealthScore, error) {
	detail, err := e.telemetry.Service(ctx, service, model.ServiceFilter{
		Range: window, Environment: environment, AllowedServices: allowed,
	})
	if err != nil {
		return model.HealthScore{}, err
	}

	current, err := e.telemetry.RED(ctx, model.REDFilter{
		Range: window, Service: service, Environment: environment,
		Kind: model.KindServer.String(), Step: step,
	})
	if err != nil {
		return model.HealthScore{}, err
	}
	reference, err := e.telemetry.RED(ctx, model.REDFilter{
		Range:   model.TimeRange{From: baselineWindow(window).From, To: window.From},
		Service: service, Environment: environment,
		Kind: model.KindServer.String(), Step: step,
	})
	if err != nil {
		return model.HealthScore{}, err
	}

	in := causal.HealthInput{
		Service: service,
		// Availability here is the share of minutes in which the service
		// answered at all, since it first appeared. It is a proxy and is
		// documented as one: nothing in OTLP reports "requests that got no
		// response", and a service that has gone silent is invisible to every
		// other measure on this list.
		SuccessRate:       answeredShare(current, window),
		LatencyP95NS:      detail.Latency.P95,
		BaselineP95NS:     uint64(meanOf(reference.Metric(model.MetricLatencyP99).Values())),
		ErrorRate:         detail.ErrorRate,
		BaselineErrorRate: meanOf(reference.Metric(model.MetricErrorRate).Values()),
		DependencyHealth:  dependencyHealth(detail),
	}

	// Confirmed anomalies cap the score, because averages hide episodes.
	anomalies := e.detect(ctx, Request{Range: window, Environment: environment}, []string{service}, nil)
	for _, anomaly := range anomalies {
		if anomaly.Severity.AtLeast(model.SeverityMedium) {
			in.RecentAnomalies++
		}
	}
	if resources, err := e.signals.Resources(ctx, model.SignalFilter{
		Range: window, Environment: environment, Service: service, AllowedServices: allowed,
	}); err == nil {
		snapshot := resources[service]
		in.Saturation = maxOf(snapshot.CPU, snapshot.Memory, snapshot.Disk, snapshot.PoolUtilisation)
	}

	return causal.Health(in), nil
}

// answeredShare is the fraction of the minutes since the service first appeared
// in the window that carried traffic.
//
// Counted from its first traffic rather than from the window's start: a service
// started ten minutes into a thirty-minute window was not down for the twenty
// before it existed, and scoring it as if it were marks every new deploy broken.
func answeredShare(series model.REDSeries, window model.TimeRange) float64 {
	var first time.Time
	var answered int
	for _, point := range series.Points {
		if point.Calls == 0 {
			continue
		}
		answered++
		if first.IsZero() || point.Timestamp.Before(first) {
			first = point.Timestamp
		}
	}
	if answered == 0 {
		return 0
	}
	expected := int(math.Ceil(float64(window.To.Sub(first)) / float64(step)))
	if answered >= expected {
		return 1
	}
	return float64(answered) / float64(expected)
}

// dependencyHealth is the mean success rate of what the service calls.
// Negative means it has no dependencies, which is not a deduction.
func dependencyHealth(detail model.ServiceDetail) float64 {
	if len(detail.Downstreams) == 0 {
		return -1
	}
	var sum float64
	for _, dependency := range detail.Downstreams {
		sum += 1 - dependency.ErrorRate
	}
	return sum / float64(len(detail.Downstreams))
}

func maxOf(values ...float64) float64 {
	var best float64
	for _, v := range values {
		if v > best {
			best = v
		}
	}
	return best
}

// ExplainService answers "why is this red" for one service, without needing an
// incident to exist.
func (e *Engine) ExplainService(ctx context.Context, service, environment string, window model.TimeRange, allowed []string) (model.Explanation, error) {
	in := causal.ExplainInput{Subject: service}

	if dna, err := e.DNA(ctx, service, environment, window, allowed); err == nil {
		in.DNA = &dna
	}

	anomalies := e.detect(ctx, Request{Range: window, Environment: environment}, []string{service}, nil)
	in.Anomalies = anomalies

	issues, err := e.signals.Issues(ctx, model.IssueFilter{
		Range: window, Service: service, Environment: environment,
		Limit: 1, AllowedServices: allowed,
	})
	if err == nil && len(issues) > 0 {
		top := issues[0]
		in.TopIssue = &top

		if coverage, err := e.signals.FailingTraceCoverage(ctx, model.SignalFilter{
			Range: window, Environment: environment, Service: service, AllowedServices: allowed,
		}); err == nil && coverage.FailingTraces > 0 {
			// The issue's share of the failing traces, not the service's: this
			// sentence is about the issue, and every failing trace of a service
			// touches that service.
			in.Share = math.Min(1, float64(top.TraceCount)/float64(coverage.FailingTraces))
		}
	}

	in.Cause = e.causeOf(ctx, service, environment, window, allowed)
	in.Hotspots = e.serviceHotspots(ctx, service, environment, window, allowed)
	return causal.Explain(in), nil
}

// errorClasses is the part of the store that links a service's errors to the
// failure they report. It is optional: without it an explanation says what it
// can see in the service itself.
type errorClasses interface {
	Errors(ctx context.Context, f model.ErrorFilter) ([]model.ErrorClass, error)
}

// causeOf finds the failure further down that most of a service's errors
// report. A row with its own cause is not a symptom, however busy it is.
func (e *Engine) causeOf(ctx context.Context, service, environment string, window model.TimeRange, allowed []string) *model.ErrorCause {
	store, ok := e.signals.(errorClasses)
	if !ok {
		return nil
	}
	classes, err := store.Errors(ctx, model.ErrorFilter{
		Range: window, Service: service, Environment: environment, AllowedServices: allowed,
	})
	if err != nil {
		e.logger.Warn("investigate: error classes unavailable", "service", service, "error", err)
		return nil
	}
	var symptoms, own uint64
	var cause *model.ErrorCause
	for _, class := range classes {
		if class.Service != service {
			continue
		}
		if class.CausedBy == nil {
			own += class.Occurrences
			continue
		}
		if class.CausedBy.Service == service {
			continue
		}
		symptoms += class.Occurrences
		if cause == nil {
			cause = class.CausedBy
		}
	}
	if symptoms <= own {
		return nil
	}
	return cause
}

// Playbooks matches the rules against one service's current state, which is
// what the "what should I check" button on a service page asks.
func (e *Engine) Playbooks(ctx context.Context, service, environment string, window model.TimeRange, allowed []string) ([]playbook.Playbook, error) {
	filter := model.SignalFilter{
		Range: window, Environment: environment, Service: service,
		SlowThresholdNS: slowDependencyNS, AllowedServices: allowed,
	}
	events, err := e.signals.FailureEvents(ctx, filter)
	if err != nil {
		return nil, err
	}
	counts, err := e.signals.SignalCounts(ctx, filter)
	if err != nil {
		return nil, err
	}
	resources, err := e.signals.Resources(ctx, filter)
	if err != nil {
		// Resource metrics are optional everywhere else and are here too: the
		// rules that need them simply do not match.
		e.logger.Warn("investigate: resource metrics unavailable", "service", service, "error", err)
	}

	result := Investigation{
		Environment: environment,
		Timeline:    events,
		RootCause:   &model.RootCauseCandidate{Component: service, Service: service},
		Anomalies:   e.detect(ctx, Request{Range: window, Environment: environment}, []string{service}, resources),
	}
	reference := model.TimeRange{From: baselineWindow(window).From, To: window.From}
	var baselineErrorRate float64
	if series, err := e.telemetry.RED(ctx, model.REDFilter{
		Range: reference, Service: service, Environment: environment,
		Kind: model.KindServer.String(), Step: step,
	}); err == nil {
		baselineErrorRate = meanOf(series.Metric(model.MetricErrorRate).Values())
	}
	if e.statements != nil {
		shifts, err := e.statements.StatementShifts(ctx, model.StatementFilter{
			Range: window, Baseline: reference, Environment: environment,
			Services: []string{service}, SlowFactor: causal.StatementSlowFactor, AllowedServices: allowed,
		})
		if err != nil {
			e.logger.Warn("investigate: statements unavailable", "service", service, "error", err)
		} else {
			result.Statements = causal.GradeStatements(shifts)
		}
	}
	signals := e.playbookSignals(result, resources, counts, baselineErrorRate)
	e.applyTimeoutBudget(&signals, result)
	e.applyDependencyLatency(ctx, &signals, environment, window, reference, allowed)
	return playbook.Match(signals), nil
}

// Anomalies runs the detectors over one service, or over the busiest few when
// no service is named.
//
// The unnamed case is what the anomalies page opens with, and it is bounded
// for the same reason the investigation's detection pass is: an estate of a
// hundred services must not turn one page load into a hundred series reads.
func (e *Engine) Anomalies(ctx context.Context, service, environment string, window model.TimeRange, allowed []string) ([]model.Anomaly, error) {
	services := []string{service}
	if service == "" {
		summaries, err := e.telemetry.Services(ctx, model.ServiceFilter{
			Range: window, Environment: environment, AllowedServices: allowed,
		})
		if err != nil {
			return nil, err
		}
		// The busiest first: an anomaly on a service nobody calls is a fact
		// nobody is looking for.
		sort.SliceStable(summaries, func(i, j int) bool { return summaries[i].Calls > summaries[j].Calls })
		services = services[:0]
		for _, summary := range summaries {
			if len(services) == maxAnalysedServices {
				break
			}
			services = append(services, summary.Name)
		}
	}

	resources, err := e.signals.Resources(ctx, model.SignalFilter{
		Range: window, Environment: environment, Service: service, AllowedServices: allowed,
	})
	if err != nil {
		// Saturation only ever promotes a severity; without it the anomalies
		// are still real, they are simply less corroborated.
		e.logger.Warn("investigate: resource metrics unavailable", "error", err)
	}
	return e.detect(ctx, Request{Range: window, Environment: environment, AllowedServices: allowed}, services, resources), nil
}

// Predictions extrapolates the error rate of the busiest services towards
// total failure, and returns only the ones that reach it.
func (e *Engine) Predictions(ctx context.Context, environment string, window model.TimeRange, allowed []string) ([]model.Prediction, error) {
	summaries, err := e.telemetry.Services(ctx, model.ServiceFilter{
		Range: window, Environment: environment, AllowedServices: allowed,
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(summaries, func(i, j int) bool { return summaries[i].Calls > summaries[j].Calls })

	services := make([]string, 0, maxAnalysedServices)
	for _, summary := range summaries {
		if len(services) == maxAnalysedServices {
			break
		}
		services = append(services, summary.Name)
	}
	return e.predictions(ctx, Request{Range: window, Environment: environment, AllowedServices: allowed}, services), nil
}

// Issues lists the error fingerprints of a window.
//
// It is a pass-through to the signal store rather than a method with logic,
// and it exists so the API depends on one investigation interface instead of
// on the storage layer directly — which is what lets the handlers be tested
// against a fake.
func (e *Engine) Issues(ctx context.Context, f model.IssueFilter) ([]model.Issue, error) {
	return e.signals.Issues(ctx, f)
}
