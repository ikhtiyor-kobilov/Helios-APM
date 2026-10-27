// Package rca answers "why" with numbers.
//
// Given a symptom — one metric of one service over one window — it walks the
// service graph downstream, measures every candidate against the symptom, and
// returns a ranked list in which every score carries the evidence that
// produced it: how closely the two series moved, how much of the symptom's
// change the candidate accounts for, whether it moved first, and what was
// deployed nearby.
//
// The ranking is deliberately a weighted sum of four legible terms rather than
// a model. An operator at 3am will act on "payment moved 60 seconds earlier
// and accounts for 87% of the added latency"; nobody acts on 0.86 from a
// network they cannot inspect.
package rca

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/helios-io/helios/internal/intelligence/changepoint"
	"github.com/helios-io/helios/internal/intelligence/correlate"
	"github.com/helios-io/helios/internal/model"
)

// SpanStore is the read side RCA needs from the span store.
type SpanStore interface {
	Topology(ctx context.Context, f model.TopologyFilter) (model.Topology, error)
	RED(ctx context.Context, f model.REDFilter) (model.REDSeries, error)
	EdgeRED(ctx context.Context, f model.EdgeREDFilter) (model.REDSeries, error)
}

// ChangeLog is the change-event side, and is optional: the API serves the span
// store even when the control plane is unreachable, so RCA has to be able to
// answer without it and say that it did.
type ChangeLog interface {
	Changes(ctx context.Context, f model.ChangeFilter) ([]model.ChangeEvent, error)
}

// Defaults for a request that does not pin them down.
const (
	defaultStep      = time.Minute
	defaultMaxHops   = 3
	defaultMaxCauses = 5

	// minSeriesPoints is the shortest series worth analysing. Below this the
	// detector has no warmup and a correlation is an accident.
	minSeriesPoints = 12

	// minScore drops candidates that no term supports. Listing them would bury
	// the two that matter.
	minScore = 0.05

	// changeHorizon is how far from a regime shift a deploy can be and still be
	// considered related. Thirty minutes is the window the design specifies.
	changeHorizon = 30 * time.Minute

	// leadTolerance is how long after the symptom a candidate may move and
	// still be considered: clocks differ between hosts and a rollup bucket is
	// a minute wide, so "simultaneous" has a width.
	leadTolerance = 2 * time.Minute
	// leadPlateau is the lead beyond which moving earlier stops being better.
	leadPlateau = 5 * time.Minute
	// leadHorizon is the lead past which a candidate moved too long before the
	// symptom to be its cause.
	leadHorizon = 30 * time.Minute

	// maxContribution caps a reported contribution. A candidate whose own
	// change is three times the symptom's is not three times as guilty; the
	// ratio has stopped meaning anything.
	maxContribution = 3
)

// defaultWeights are the design's weights. They sum to one, so a score is
// directly readable as a fraction of the available evidence.
var defaultWeights = model.RCAWeights{
	Correlation:     0.30,
	Contribution:    0.35,
	LeadTime:        0.20,
	ChangeProximity: 0.15,
}

// Options configures an Analyzer.
type Options struct {
	Store   SpanStore
	Changes ChangeLog
	Logger  *slog.Logger
	// Weights overrides the scoring weights. The zero value uses the design's.
	Weights model.RCAWeights
}

// Analyzer runs root cause analysis against a store.
type Analyzer struct {
	store   SpanStore
	changes ChangeLog
	logger  *slog.Logger
	weights model.RCAWeights
}

func New(opts Options) (*Analyzer, error) {
	if opts.Store == nil {
		return nil, errors.New("rca: an Analyzer requires a store")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	weights := opts.Weights
	if weights == (model.RCAWeights{}) {
		weights = defaultWeights
	}
	return &Analyzer{
		store:   opts.Store,
		changes: opts.Changes,
		logger:  opts.Logger,
		weights: weights,
	}, nil
}

// Analyze ranks the causes of one symptom.
func (a *Analyzer) Analyze(ctx context.Context, req model.RCARequest) (model.RCAResult, error) {
	req, err := normalize(req)
	if err != nil {
		return model.RCAResult{}, err
	}

	symptom, err := a.serviceSeries(ctx, req, req.Symptom.Service, req.Symptom.Operation)
	if err != nil {
		return model.RCAResult{}, err
	}
	if len(symptom.Points) < minSeriesPoints {
		return model.RCAResult{}, fmt.Errorf(
			"%w: %s has fewer than %d buckets of %s in this window",
			model.ErrNotFound, req.Symptom.Service, minSeriesPoints, req.Symptom.Metric)
	}

	result := model.RCAResult{
		Algorithm:   model.RCAAlgorithm,
		Symptom:     req.Symptom,
		Range:       req.Range,
		StepSeconds: int(req.Step.Seconds()),
		Environment: req.Environment,
		Weights:     a.weights,
		Symptoms:    symptom.Points,
		Causes:      []model.RCACause{},
	}

	shift, found := changepoint.FirstInSeries(symptom, changepoint.Options{})
	if !found {
		// Nothing to explain. Ranking candidates against a symptom that never
		// moved would produce a list of innocents with real-looking scores.
		note(&result, "say.rca.note.noShift",
			"no regime shift was found in the symptom series, so there is nothing to attribute")
		result.Narrative = fmt.Sprintf("%s %s did not change regime in this window: no cause to find.",
			subjectOf(req.Symptom), req.Symptom.Metric)
		result.NarrativePhrase = unchangedPhrase(req.Symptom)
		return result, nil
	}
	result.ChangePoint = &shift

	topology, err := a.store.Topology(ctx, model.TopologyFilter{
		Range:       req.Range,
		Environment: req.Environment,
	})
	if err != nil {
		return model.RCAResult{}, fmt.Errorf("rca: topology: %w", err)
	}

	candidates := downstream(topology, req.Symptom.Service, req.MaxHops)
	if len(candidates) == 0 {
		note(&result, "say.rca.note.noDownstream",
			"no downstream dependency was observed for this service in this window")
	}

	changes := a.changesNear(ctx, req, candidates, &result)

	for _, cand := range candidates {
		cause, ok, err := a.evaluate(ctx, req, symptom, shift, cand, changes)
		if err != nil {
			// One unreadable series must not lose the other candidates: a
			// partial answer during an incident beats no answer.
			a.logger.Warn("rca: candidate skipped", "candidate", cand.subject(), "error", err)
			continue
		}
		if ok {
			result.Causes = append(result.Causes, cause)
		}
	}

	rank(result.Causes)
	if len(result.Causes) > req.MaxCauses {
		result.Causes = result.Causes[:req.MaxCauses]
	}
	result.Narrative = narrate(req.Symptom, shift, result.Causes)
	result.NarrativePhrase = narratePhrase(req.Symptom, shift, result.Causes)
	return result, nil
}

// normalize fills in the defaults and rejects a request that cannot be served.
func normalize(req model.RCARequest) (model.RCARequest, error) {
	if req.Symptom.Service == "" {
		return req, errors.New("rca: a symptom service is required")
	}
	if req.Symptom.Metric == "" {
		req.Symptom.Metric = model.MetricLatencyP99
	}
	if !req.Symptom.Metric.Valid() {
		return req, fmt.Errorf("rca: unknown metric %q", req.Symptom.Metric)
	}
	if !req.Range.To.After(req.Range.From) {
		return req, errors.New("rca: the window must end after it starts")
	}
	if req.Step <= 0 {
		req.Step = defaultStep
	}
	if req.MaxHops <= 0 {
		req.MaxHops = defaultMaxHops
	}
	if req.MaxCauses <= 0 {
		req.MaxCauses = defaultMaxCauses
	}
	return req, nil
}

// serviceSeries reads one service's own throughput: its server spans, which is
// what was asked of it rather than what it asked of others.
func (a *Analyzer) serviceSeries(ctx context.Context, req model.RCARequest, service, operation string) (model.Series, error) {
	red, err := a.store.RED(ctx, model.REDFilter{
		Range:       req.Range,
		Service:     service,
		Operation:   operation,
		Environment: req.Environment,
		Kind:        model.KindServer.String(),
		Step:        req.Step,
	})
	if err != nil {
		return model.Series{}, fmt.Errorf("rca: series for %s: %w", service, err)
	}
	return red.Metric(req.Symptom.Metric), nil
}

// callSeries reads one call relationship, which is the only series an
// uninstrumented dependency has.
func (a *Analyzer) callSeries(ctx context.Context, req model.RCARequest, c candidate) (model.Series, error) {
	red, err := a.store.EdgeRED(ctx, model.EdgeREDFilter{
		Range:          req.Range,
		Client:         c.client,
		Server:         c.server,
		ConnectionType: c.connection,
		Environment:    req.Environment,
		Step:           req.Step,
	})
	if err != nil {
		return model.Series{}, fmt.Errorf("rca: series for %s: %w", c.subject(), err)
	}
	series := red.Metric(req.Symptom.Metric)
	series.Subject = c.subject()
	return series, nil
}

// evaluate scores one candidate against the symptom.
func (a *Analyzer) evaluate(
	ctx context.Context,
	req model.RCARequest,
	symptom model.Series,
	shift model.ChangePoint,
	cand candidate,
	changes map[string][]model.ChangeEvent,
) (model.RCACause, bool, error) {
	var (
		series model.Series
		err    error
	)
	if cand.kind == model.CauseCall {
		series, err = a.callSeries(ctx, req, cand)
	} else {
		series, err = a.serviceSeries(ctx, req, cand.service, "")
	}
	if err != nil {
		return model.RCACause{}, false, err
	}
	if len(series.Points) < minSeriesPoints {
		return model.RCACause{}, false, nil
	}

	corr, pairs := correlate.Series(symptom, series)

	evidence := model.RCAEvidence{
		Correlation: corr,
		SampleCount: pairs,
	}

	// Where the candidate changed, if it changed. A candidate that drifted
	// without a clean shift still gets a before and an after, measured either
	// side of the symptom's own change point.
	candShift, hasShift := changepoint.FirstInSeries(series, changepoint.Options{})
	if hasShift {
		evidence.ChangePoint = &candShift
		evidence.Before, evidence.After = candShift.Before, candShift.After
		evidence.LeadSeconds = shift.Timestamp.Sub(candShift.Timestamp).Seconds()
	} else {
		evidence.Before, evidence.After = meansAround(series, shift.Timestamp)
	}
	evidence.Delta = evidence.After - evidence.Before

	if symptomDelta := shift.Delta(); symptomDelta != 0 {
		evidence.Contribution = clamp(evidence.Delta/symptomDelta, -maxContribution, maxContribution)
	}

	// The change nearest the moment this candidate moved, which is the moment
	// a deploy would have to explain.
	reference := shift.Timestamp
	if hasShift {
		reference = candShift.Timestamp
	}
	change, gap, hasChange := nearestChange(changes, cand, reference)
	if hasChange {
		seconds := gap.Seconds()
		evidence.ChangeProximitySeconds = &seconds
	}

	evidence.Components = model.RCAComponents{
		Correlation:  a.weights.Correlation * clamp(corr, 0, 1),
		Contribution: a.weights.Contribution * clamp(evidence.Contribution, 0, 1),
		LeadTime:     a.weights.LeadTime * leadScore(evidence.LeadSeconds, hasShift),
	}
	if hasChange {
		evidence.Components.ChangeProximity = a.weights.ChangeProximity * proximityScore(gap)
	}

	score := evidence.Components.Correlation + evidence.Components.Contribution +
		evidence.Components.LeadTime + evidence.Components.ChangeProximity
	if score < minScore {
		return model.RCACause{}, false, nil
	}

	cause := model.RCACause{
		Kind:        cand.kind,
		Service:     cand.service,
		Client:      cand.client,
		Server:      cand.server,
		Hops:        cand.hops,
		Score:       score,
		Evidence:    evidence,
		MetricLabel: req.Symptom.Metric,
		Series:      series.Points,
	}
	if hasChange {
		event := change
		cause.Change = &event
	}
	cause.Summary = summarize(req.Symptom, shift, cause)
	cause.SummaryPhrase = summaryPhrase(req.Symptom, shift, cause)
	return cause, true, nil
}

// changesNear reads the change log around the window, and records why it could
// not when it could not. A quiet absence of change evidence would read as "no
// deploy happened", which is a different and much more misleading claim.
func (a *Analyzer) changesNear(
	ctx context.Context,
	req model.RCARequest,
	candidates []candidate,
	result *model.RCAResult,
) map[string][]model.ChangeEvent {
	if a.changes == nil {
		note(result, "say.rca.note.noChangeLog",
			"no change log is configured, so deploy proximity did not contribute to any score")
		return nil
	}

	services := make([]string, 0, len(candidates)+1)
	seen := map[string]bool{}
	for _, name := range append([]string{req.Symptom.Service}, servicesOf(candidates)...) {
		if name != "" && !seen[name] {
			seen[name] = true
			services = append(services, name)
		}
	}

	events, err := a.changes.Changes(ctx, model.ChangeFilter{
		Range: model.TimeRange{
			From: req.Range.From.Add(-changeHorizon),
			To:   req.Range.To.Add(changeHorizon),
		},
		Services:    services,
		Environment: req.Environment,
	})
	if err != nil {
		a.logger.Warn("rca: change log unavailable", "error", err)
		note(result, "say.rca.note.changeLogDown",
			"the change log could not be read, so deploy proximity did not contribute to any score")
		return nil
	}
	if len(events) == 0 {
		note(result, "say.rca.note.noChanges",
			"no change was logged near this window for any candidate")
		return nil
	}

	byService := make(map[string][]model.ChangeEvent, len(events))
	for _, e := range events {
		byService[e.Service] = append(byService[e.Service], e)
	}
	return byService
}

// nearestChange finds the change closest to a moment, among the services a
// candidate covers. For a call that is both ends of it: a deploy on either
// side can change what the call costs.
func nearestChange(changes map[string][]model.ChangeEvent, c candidate, at time.Time) (model.ChangeEvent, time.Duration, bool) {
	var (
		best  model.ChangeEvent
		gap   = time.Duration(1<<62 - 1)
		found bool
	)
	for _, name := range c.services() {
		for _, e := range changes[name] {
			d := e.OccurredAt.Sub(at).Abs()
			if d < gap {
				best, gap, found = e, d, true
			}
		}
	}
	if !found || gap > changeHorizon {
		return model.ChangeEvent{}, 0, false
	}
	return best, gap, true
}

// meansAround splits a series at a moment and averages each side, for a
// candidate that has no clean regime shift of its own.
func meansAround(s model.Series, at time.Time) (before, after float64) {
	var (
		sumBefore, sumAfter float64
		nBefore, nAfter     int
	)
	for _, p := range s.Points {
		if p.Timestamp.Before(at) {
			sumBefore += p.Value
			nBefore++
			continue
		}
		sumAfter += p.Value
		nAfter++
	}
	if nBefore > 0 {
		before = sumBefore / float64(nBefore)
	}
	if nAfter > 0 {
		after = sumAfter / float64(nAfter)
	}
	return before, after
}

// leadScore shapes the lead time into [0, 1].
//
// A candidate that moved first is the direction causation runs, but only up to
// a point: something that changed half an hour before the symptom is a
// different event, and something that changed after it is an effect.
func leadScore(seconds float64, known bool) float64 {
	if !known {
		return 0
	}
	lead := time.Duration(seconds * float64(time.Second))
	switch {
	case lead < -leadTolerance:
		return 0
	case lead < 0:
		// Inside a bucket's width of simultaneous: partial credit, because the
		// rollup cannot say which came first.
		return 0.5 * (1 - float64(-lead)/float64(leadTolerance))
	case lead <= leadPlateau:
		return 1
	case lead >= leadHorizon:
		return 0
	default:
		return 1 - float64(lead-leadPlateau)/float64(leadHorizon-leadPlateau)
	}
}

// proximityScore decays linearly from a change that landed exactly at the
// shift to one at the edge of the horizon.
func proximityScore(gap time.Duration) float64 {
	if gap < 0 {
		gap = -gap
	}
	if gap >= changeHorizon {
		return 0
	}
	return 1 - float64(gap)/float64(changeHorizon)
}

// rank orders causes by score, then by distance, then by name, so two equal
// scores do not swap places between one refresh and the next.
func rank(causes []model.RCACause) {
	sort.SliceStable(causes, func(i, j int) bool {
		a, b := causes[i], causes[j]
		switch {
		case a.Score != b.Score:
			return a.Score > b.Score
		case a.Hops != b.Hops:
			return a.Hops < b.Hops
		default:
			return a.Subject() < b.Subject()
		}
	})
}

func clamp(v, lo, hi float64) float64 {
	switch {
	case v < lo:
		return lo
	case v > hi:
		return hi
	default:
		return v
	}
}

func subjectOf(s model.RCASymptom) string {
	if s.Operation != "" {
		return s.Service + " " + s.Operation
	}
	return s.Service
}

// note records why an answer is thin, in English and as a phrase, one for one.
func note(result *model.RCAResult, key, english string) {
	result.Notes = append(result.Notes, english)
	result.NotePhrases = append(result.NotePhrases, model.Say(key))
}
