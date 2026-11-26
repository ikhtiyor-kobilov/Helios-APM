package investigate

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"time"

	"github.com/helios-io/helios/internal/causal"
	"github.com/helios-io/helios/internal/model"
	"github.com/helios-io/helios/internal/parallel"
	"github.com/helios-io/helios/internal/playbook"
)

// Telemetry is the span store's read side.
type Telemetry interface {
	Topology(ctx context.Context, f model.TopologyFilter) (model.Topology, error)
	RED(ctx context.Context, f model.REDFilter) (model.REDSeries, error)
	EdgeRED(ctx context.Context, f model.EdgeREDFilter) (model.REDSeries, error)
	Services(ctx context.Context, f model.ServiceFilter) ([]model.ServiceSummary, error)
	Service(ctx context.Context, name string, f model.ServiceFilter) (model.ServiceDetail, error)
}

// SignalStore is the phase 19 query set.
type SignalStore interface {
	FailureEvents(ctx context.Context, f model.SignalFilter) ([]model.SignalEvent, error)
	Issues(ctx context.Context, f model.IssueFilter) ([]model.Issue, error)
	FailingTraceCoverage(ctx context.Context, f model.SignalFilter) (model.TraceCoverage, error)
	SignalCounts(ctx context.Context, f model.SignalFilter) (model.SignalCounts, error)
	Resources(ctx context.Context, f model.SignalFilter) (map[string]model.ResourceSnapshot, error)
}

// StatementStore compares each database statement with its own history.
// Optional: without it a database is only on the timeline when it failed or
// crossed the fixed slow line, and the investigation says so.
type StatementStore interface {
	StatementShifts(ctx context.Context, f model.StatementFilter) ([]model.StatementShift, error)
}

// HostStore reads the hosts' own metrics. Optional: without it an incident
// where every path slowed together can only say that nothing HELIOS measures
// stands out, not whether the machine underneath did.
type HostStore interface {
	Hosts(ctx context.Context, f model.SignalFilter) (map[string]model.ResourceSnapshot, error)
}

// ChangeLog is the deploy half of the control plane. Optional: an instance
// without one still investigates, and says that deploy proximity counted for
// nothing rather than silently scoring every candidate lower.
type ChangeLog interface {
	Changes(ctx context.Context, f model.ChangeFilter) ([]model.ChangeEvent, error)
}

// LogPatternStore reads the log pattern rollup. Optional: without it an
// investigation says nothing about logs, which is what it did before.
type LogPatternStore interface {
	LogPatterns(ctx context.Context, f model.LogPatternFilter) ([]model.LogPattern, error)
	LogPatternSpikes(ctx context.Context, f model.LogPatternSpikeFilter) ([]model.LogPatternSpike, error)
}

// HotspotStore reads a service's nodes and requests, each already compared
// with its peers or its own history. Optional: without it the answer names a
// service and stops there.
type HotspotStore interface {
	Instances(ctx context.Context, f model.InstanceFilter) ([]model.ServiceInstance, error)
	Transactions(ctx context.Context, f model.TransactionFilter) ([]model.BusinessTransaction, error)
}

// TransactionRules is what operators set on the transaction list: the
// detection rules that leave a transaction out (a health check, a probe) and
// the static thresholds it is graded by. The API applies the same two to
// every list; without them here an excluded health check could be named as
// the request that stands out. Optional.
type TransactionRules interface {
	TransactionRules(ctx context.Context) ([]model.TransactionRule, error)
	TransactionThresholds(ctx context.Context) ([]model.TransactionThresholds, error)
}

// UserStore counts the people behind requests, from the attributes the
// application puts on its spans (enduser.id and the like). Optional: without
// it, or with no such attribute, the severity says no user count was
// available rather than estimating one.
type UserStore interface {
	Business(ctx context.Context, f model.BusinessFilter) (model.BusinessReport, error)
}

// Registry supplies service criticality. Optional.
type Registry interface {
	Registry(ctx context.Context, environment string) ([]model.ServiceRegistryEntry, error)
}

// Options configures an Engine.
type Options struct {
	Telemetry Telemetry
	Signals   SignalStore
	Changes   ChangeLog
	// Statements is optional; see StatementStore.
	Statements StatementStore
	// Hosts is optional; see HostStore.
	Hosts    HostStore
	Registry Registry
	// Logs is optional; see LogPatternStore.
	Logs LogPatternStore
	// Hotspots is optional; see HotspotStore.
	Hotspots HotspotStore
	// TransactionRules is optional; see TransactionRules.
	TransactionRules TransactionRules
	// Users is optional; see UserStore. UserAttributes names the attributes
	// that identify a person, in order of preference; empty is the defaults.
	Users          UserStore
	UserAttributes []string
	Logger         *slog.Logger
	// Weights overrides the scoring weights. The zero value uses the design's,
	// and whichever is in force is served with every result.
	Weights causal.Weights
	Now     func() time.Time
}

// Engine runs the pipeline.
type Engine struct {
	telemetry  Telemetry
	signals    SignalStore
	changes    ChangeLog
	statements StatementStore
	hosts      HostStore
	registry   Registry
	logs       LogPatternStore
	hotspots   HotspotStore
	rules      TransactionRules
	users      UserStore
	userAttrs  []string
	logger     *slog.Logger
	weights    causal.Weights
	now        func() time.Time
}

const (
	// defaultWindow is how much of the past an investigation reads when the
	// caller does not say. Thirty minutes covers the incident and the quiet
	// stretch before it that the baselines are measured against.
	defaultWindow = 30 * time.Minute
	// baselineMultiple is how much history the detectors get on top of the
	// window. Four times means twenty minutes of an incident is judged against
	// the two hours before it rather than against itself.
	baselineMultiple = 4
	// minimumBaseline keeps a short window from being judged against almost
	// nothing.
	minimumBaseline = 2 * time.Hour

	// step is the resolution every series is read at. One minute is what every
	// rollup in this codebase stores.
	step = time.Minute

	// slowDependencyNS is the duration above which a dependency call is
	// treated as slow enough to be why its caller failed. It is a constant
	// rather than a learned threshold on purpose: the sampler learns per
	// operation p95s for a different job, and a threshold that moves would
	// make two investigations of the same window disagree.
	slowDependencyNS = 1_000_000_000

	// maxAnalysedServices bounds how many services get their own detector
	// pass. Twelve is more than any single incident spans, and it is what
	// keeps a hundred-service estate from turning one investigation into a
	// hundred series reads.
	maxAnalysedServices = 12

	// maxStatementFindings is how many moved statements an investigation
	// keeps. They are ranked by the extra time they cost; the tenth is
	// already a footnote.
	maxStatementFindings = 10

	// failureEventLimit is the failure sample an investigation reads. It is
	// asked for explicitly because a full sample changes what can be
	// concluded from it: see separateChronic.
	failureEventLimit = 1000

	// changeHorizon matches the RCA package's, deliberately: two answers to
	// "was this the deploy" that disagree is worse than either.
	changeHorizon = 30 * time.Minute
)

// New builds an Engine. Telemetry and Signals are required; everything else
// removes a term or a section rather than failing.
func New(opts Options) (*Engine, error) {
	if opts.Telemetry == nil {
		return nil, errors.New("investigate: an Engine requires a telemetry store")
	}
	if opts.Signals == nil {
		return nil, errors.New("investigate: an Engine requires a signal store")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	userAttrs := opts.UserAttributes
	if len(userAttrs) == 0 {
		userAttrs = model.DefaultUserAttributes
	}
	weights := opts.Weights
	if weights == (causal.Weights{}) {
		weights = causal.DefaultWeights()
	}
	return &Engine{
		telemetry:  opts.Telemetry,
		signals:    opts.Signals,
		changes:    opts.Changes,
		statements: opts.Statements,
		hosts:      opts.Hosts,
		registry:   opts.Registry,
		logs:       opts.Logs,
		hotspots:   opts.Hotspots,
		rules:      opts.TransactionRules,
		users:      opts.Users,
		userAttrs:  userAttrs,
		logger:     opts.Logger,
		weights:    weights,
		now:        func() time.Time { return opts.Now().UTC() },
	}, nil
}

// Request is one investigation.
type Request struct {
	IncidentID  int64
	Range       model.TimeRange
	Environment string
	// Service and Services narrow the window. Both empty investigates the
	// whole estate, which is what the incident centre's overview wants.
	Service    string
	Services   []string
	Source     string
	StartedAt  time.Time
	ResolvedAt *time.Time

	AllowedServices []string
}

func (e *Engine) normalize(req Request) Request {
	if !req.Range.To.After(req.Range.From) {
		to := e.now()
		if !req.Range.To.IsZero() {
			to = req.Range.To.UTC()
		}
		req.Range = model.TimeRange{From: to.Add(-defaultWindow), To: to}
	}
	if req.Source == "" {
		req.Source = SourceWorker
	}
	return req
}

// Investigate runs the whole pipeline.
//
// It is deliberately sequential. Every step depends on the one before it — the
// scoring needs the graph, the graph needs the first bad event, the first bad
// event needs the anomalies — and the two steps that could run in parallel are
// the two cheapest. It also never runs on a request thread: the API enqueues
// and the worker calls this.
func (e *Engine) Investigate(ctx context.Context, req Request) (Investigation, error) {
	req = e.normalize(req)

	result := Investigation{
		IncidentID:  req.IncidentID,
		Range:       req.Range,
		Environment: req.Environment,
		Engine:      EngineVersion,
		Source:      req.Source,
		ComputedAt:  e.now(),
		Weights:     e.weights,
		Candidates:  []model.RootCauseCandidate{},
		Timeline:    []model.SignalEvent{},
		Issues:      []model.Issue{},
		Anomalies:   []model.Anomaly{},
		Deployments: []model.ChangeEvent{},
		Playbooks:   []playbook.Playbook{},
	}

	filter := model.SignalFilter{
		Range:           req.Range,
		Environment:     req.Environment,
		Service:         req.Service,
		Services:        req.Services,
		SlowThresholdNS: slowDependencyNS,
		Limit:           failureEventLimit,
		AllowedServices: req.AllowedServices,
	}

	// 1. What the window holds.
	events, err := e.signals.FailureEvents(ctx, filter)
	if err != nil {
		return Investigation{}, fmt.Errorf("investigate: failure events: %w", err)
	}
	counts, err := e.signals.SignalCounts(ctx, filter)
	if err != nil {
		return Investigation{}, fmt.Errorf("investigate: counts: %w", err)
	}
	result.Issues = e.issues(ctx, req, &result)
	coverage := e.coverage(ctx, filter, &result)

	// 2. Who calls whom, always from telemetry and never from configuration.
	topology, err := e.telemetry.Topology(ctx, model.TopologyFilter{
		Range:           req.Range,
		Environment:     req.Environment,
		AllowedServices: req.AllowedServices,
	})
	if err != nil {
		return Investigation{}, fmt.Errorf("investigate: topology: %w", err)
	}
	if len(topology.Edges) == 0 {
		result.note("no call between services was observed in this window, so causation could not be established structurally", model.Say("say.note.noTopology"))
	}

	// Resources are read for everything the incident's service reaches: a
	// database reports its own metrics under its own name, below the service
	// the incident was seen on.
	resourceFilter := filter
	if services := incidentScope(req, topology); services != nil {
		resourceFilter.Service, resourceFilter.Services = "", services
	}
	resources := e.resources(ctx, resourceFilter, &result)

	// The failures that were already happening before the incident started,
	// at the rate they happen since. They are the background, and the
	// earliest of them would otherwise be the "first bad event".
	events, chronic := e.separateChronic(req, events, &result)

	// 3. The services worth analysing: the ones that actually failed, not the
	// ones that exist.

	affected := affectedServices(events, req)

	// 4. Anomalies, per service, over a window wide enough to have a baseline.
	result.Anomalies = e.detect(ctx, req, affected, resources)
	for _, anomaly := range result.Anomalies {
		events = append(events, anomaly.Event())
	}

	// 4b. The database statements, each against its own history. This is
	// what puts a database that got slower without failing on the timeline.
	result.Statements = e.statementFindings(ctx, req, topology, &result)
	events = append(events, causal.StatementEvents(result.Statements, req.Environment)...)

	// 5. Deploys, which are events too: a timeline that cannot show the deploy
	// beside the spike is a timeline that hides the answer.
	result.Deployments = e.deployments(ctx, req, affected, &result)
	for _, change := range result.Deployments {
		events = append(events, changeEvent(change))
	}

	sortEvents(events)

	// 6. Where it started.
	firstBad, found := causal.FirstBad(events, causal.FirstBadOptions{Topology: topology})
	if found {
		result.FirstBad = &firstBad
		events = causal.MarkFirstBad(events, causal.FirstBadOptions{Topology: topology})
	} else {
		result.note("no confirmed failure was found in this window, so there is no first bad event to start from", model.Say("say.note.noFirstBad"))
	}
	// New log shapes go on the timeline but not into `events`: the first-bad
	// search and the score were calibrated without logs, and a log line is
	// shown as evidence until they are recalibrated with it.
	newLogs := e.newLogShapes(ctx, req, incidentScope(req, topology), &result)
	result.Timeline = append(append(make([]model.SignalEvent, 0, len(events)+len(chronic)+len(newLogs)), events...), chronic...)
	result.Timeline = append(result.Timeline, newLogs...)
	sortEvents(result.Timeline)

	// 7. How it spread, and 8. what it reached.
	result.Graph = causal.BuildGraph(events, causal.GraphOptions{Topology: topology})
	result.Blast = causal.BlastRadius(events, causal.BlastCounts{
		Traces:   counts.Traces,
		Requests: counts.Requests,
		Errors:   counts.Errors,
		Timeouts: counts.Timeouts,
	})
	result.Blast.AffectedUsers = e.affectedUsers(ctx, req, result.Blast.Services)

	// 9. Which component, and why.
	firstBadID := ""
	if result.FirstBad != nil {
		firstBadID = result.FirstBad.Event.ID
	}
	result.Candidates = causal.Score(causal.ScoreInput{
		Events:             events,
		Graph:              result.Graph,
		Topology:           topology,
		Changes:            result.Deployments,
		FirstBadID:         firstBadID,
		AffectedServices:   result.Blast.Services,
		TraceCoverage:      coverage.Shares,
		Saturation:         saturationSet(resources),
		ChangeLogAvailable: e.changes != nil,
		Environment:        req.Environment,
		Weights:            e.weights,
	})
	nameStatements(result.Candidates, result.Statements)
	attachNewLogs(result.Candidates, newLogs)
	if len(result.Candidates) > 0 {
		top := result.Candidates[0]
		result.RootCause = &top
	}
	result.Certainty = certainty(result.Candidates)

	noteUniformLatency(&result, resources, e.hostResources(ctx, filter), counts)

	// 10. How bad, 11. what to do, 12. how to say it.
	result.Severity = e.grade(ctx, req, result, counts)
	signals := e.playbookSignals(result, resources, counts, e.baselineErrorRate(ctx, req, result))
	e.applyTimeoutBudget(&signals, result)
	e.applyDependencyLatency(ctx, &signals, req.Environment, req.Range, baselineWindow(req.Range), req.AllowedServices)
	result.Playbooks = playbook.Match(signals)
	result.Explanation = e.explain(ctx, req, result)
	result.TraceSamples = traceSamples(result.Issues, events)
	result.Predictions = e.predictions(ctx, req, affected)

	return result, nil
}

// incidentScope is the services an incident's evidence may come from: the
// ones it names and everything they reach. Nil when it names none, which
// means the whole estate.
func incidentScope(req Request, topology model.Topology) []string {
	switch {
	case req.Service != "":
		return downstreamOf(topology, []string{req.Service})
	case len(req.Services) > 0:
		return downstreamOf(topology, req.Services)
	}
	return nil
}

// downstreamOf is the named services and everything they reach through the
// topology, in no particular order.
func downstreamOf(topology model.Topology, from []string) []string {
	calls := map[string][]string{}
	for _, edge := range topology.Edges {
		calls[edge.Client] = append(calls[edge.Client], edge.Server)
	}
	seen := map[string]bool{}
	queue := append([]string(nil), from...)
	out := make([]string, 0, len(from))
	for len(queue) > 0 {
		next := queue[0]
		queue = queue[1:]
		if seen[next] {
			continue
		}
		seen[next] = true
		out = append(out, next)
		queue = append(queue, calls[next]...)
	}
	return out
}

// separateChronic takes the chronic failures out of events, marked, so they
// can go back on the timeline without taking part in the reasoning.
func (e *Engine) separateChronic(req Request, events []model.SignalEvent, result *Investigation) (kept, chronic []model.SignalEvent) {
	if !req.StartedAt.After(req.Range.From) || !req.StartedAt.Before(req.Range.To) {
		return events, nil
	}
	if len(events) >= failureEventLimit {
		// The sample is cut at the limit in time order, so the stretch after
		// the start is the part missing, and every rate there would read low.
		result.note("the failure sample was full, so failures already happening before the incident started could not be told apart from new ones", model.Say("say.note.chronicSampleFull"))
		return events, nil
	}
	fingerprints := causal.ChronicFingerprints(events, req.Range, req.StartedAt)
	if len(fingerprints) == 0 {
		return events, nil
	}
	kept = make([]model.SignalEvent, 0, len(events))
	for _, event := range events {
		if fingerprints[event.Fingerprint] {
			event.Chronic = true
			chronic = append(chronic, event)
			continue
		}
		kept = append(kept, event)
	}
	result.note(fmt.Sprintf(
		"%d failures of %d kinds were already happening before the incident started, at the rate they happen since; they are on the timeline and left out of the ranking",
		len(chronic), len(fingerprints)),
		model.Say("say.note.chronic", "count", len(chronic), "kinds", len(fingerprints)))
	return kept, chronic
}

// statementOn is the costliest moved statement against a component. The
// findings are already ranked, so the first match is it.
func statementOn(findings []model.StatementFinding, component string) (model.StatementFinding, bool) {
	for _, f := range findings {
		if f.Dependency == component {
			return f, true
		}
	}
	return model.StatementFinding{}, false
}

// nameStatements adds to each database candidate's summary the statement
// that moved on it. "postgres" is where to look; the statement is what to
// look at.
func nameStatements(candidates []model.RootCauseCandidate, findings []model.StatementFinding) {
	for i := range candidates {
		if finding, ok := statementOn(findings, candidates[i].Component); ok {
			candidates[i].Summary += ". The statement: " + finding.Summary
		}
	}
}

// statementFindings reads and grades the statements, and records why it could
// not rather than failing the investigation.
func (e *Engine) statementFindings(ctx context.Context, req Request, topology model.Topology, result *Investigation) []model.StatementFinding {
	if e.statements == nil {
		return nil
	}
	// Each side of the incident's start, when it has one inside the window:
	// the lead-in before it is normal traffic, and counting it as the
	// incident would dilute the very regression being looked for.
	window := req.Range
	baseline := baselineWindow(req.Range)
	if req.StartedAt.After(req.Range.From) && req.StartedAt.Before(req.Range.To) {
		window.From = req.StartedAt.UTC()
	}
	baseline.To = window.From

	// The service an incident is declared on is where it was seen; the
	// statement that slowed it is usually made further down.
	services := incidentScope(req, topology)
	shifts, err := e.statements.StatementShifts(ctx, model.StatementFilter{
		Range:           window,
		Baseline:        baseline,
		Environment:     req.Environment,
		Services:        services,
		SlowFactor:      causal.StatementSlowFactor,
		AllowedServices: req.AllowedServices,
	})
	if err != nil {
		e.logger.Warn("investigate: statements unavailable", "error", err)
		result.note("the database statements could not be read, so a database is only named here if its calls failed or took over a second", model.Say("say.note.noStatements"))
		return nil
	}
	findings := causal.GradeStatements(shifts)
	if len(findings) > maxStatementFindings {
		findings = findings[:maxStatementFindings]
	}
	return findings
}

// issues reads the error fingerprints, and records why it could not rather
// than reporting an incident with no errors in it.
func (e *Engine) issues(ctx context.Context, req Request, result *Investigation) []model.Issue {
	issues, err := e.signals.Issues(ctx, model.IssueFilter{
		Range:           req.Range,
		Service:         req.Service,
		Environment:     req.Environment,
		AllowedServices: req.AllowedServices,
	})
	if err != nil {
		e.logger.Warn("investigate: issues unavailable", "error", err)
		result.note("the error fingerprints could not be read for this window", model.Say("say.note.noIssues"))
		return []model.Issue{}
	}
	return issues
}

func (e *Engine) coverage(ctx context.Context, filter model.SignalFilter, result *Investigation) model.TraceCoverage {
	coverage, err := e.signals.FailingTraceCoverage(ctx, filter)
	if err != nil {
		e.logger.Warn("investigate: trace coverage unavailable", "error", err)
		result.note("no failing traces were sampled, so trace evidence counted for nothing in the ranking", model.Say("say.note.noTraces"))
		return model.TraceCoverage{}
	}
	return coverage
}

func (e *Engine) resources(ctx context.Context, filter model.SignalFilter, result *Investigation) map[string]model.ResourceSnapshot {
	resources, err := e.signals.Resources(ctx, filter)
	if err != nil {
		e.logger.Warn("investigate: resource metrics unavailable", "error", err)
		result.note("no resource metrics were readable, so saturation counted for nothing in the ranking", model.Say("say.note.noResources"))
		return nil
	}
	return resources
}

// hostResources reads every host the caller may see, across the estate. Nil
// when there is no host store or it failed, which the uniform-latency note
// reads as "the hosts were not measured".
func (e *Engine) hostResources(ctx context.Context, filter model.SignalFilter) map[string]model.ResourceSnapshot {
	if e.hosts == nil {
		return nil
	}
	hostFilter := model.SignalFilter{
		Range: filter.Range, Environment: filter.Environment, AllowedServices: filter.AllowedServices,
	}
	hosts, err := e.hosts.Hosts(ctx, hostFilter)
	if err != nil {
		e.logger.Warn("investigate: host metrics unavailable", "error", err)
		return nil
	}
	return hosts
}

// saturationSet is the components whose resources reached their limits. Nil
// when no resource metrics were available at all, which is what removes the
// term from the denominator rather than scoring every candidate zero on it.
func saturationSet(resources map[string]model.ResourceSnapshot) map[string]bool {
	if resources == nil {
		return nil
	}
	out := make(map[string]bool, len(resources))
	for service, snapshot := range resources {
		out[service] = snapshot.Saturated()
	}
	return out
}

// affectedServices is the set worth analysing: what actually failed, plus
// whatever the caller named.
func affectedServices(events []model.SignalEvent, req Request) []string {
	set := map[string]struct{}{}
	for _, e := range events {
		if e.Service != "" {
			set[e.Service] = struct{}{}
		}
	}
	if req.Service != "" {
		set[req.Service] = struct{}{}
	}
	for _, service := range req.Services {
		set[service] = struct{}{}
	}

	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	sort.Strings(out)
	if len(out) > maxAnalysedServices {
		out = out[:maxAnalysedServices]
	}
	return out
}

// detect runs the detectors over each affected service's latency and error
// rate, and confirms each anomaly against the other families.
func (e *Engine) detect(ctx context.Context, req Request, services []string, resources map[string]model.ResourceSnapshot) []model.Anomaly {
	window := baselineWindow(req.Range)
	// The series are read side by side; confirming against resources stays
	// in order below, so the output is the same as a sequential scan.
	series := parallel.Map(ctx, services, parallel.Reads, func(ctx context.Context, service string) *model.REDSeries {
		red, err := model.EntryRED(ctx, e.telemetry, model.REDFilter{
			Range:       window,
			Service:     service,
			Environment: req.Environment,
			Step:        step,
		})
		if err != nil {
			// One unreadable series must not lose the others: a partial
			// answer during an incident beats no answer.
			e.logger.Warn("investigate: series unavailable", "service", service, "error", err)
			return nil
		}
		return &red
	})

	out := make([]model.Anomaly, 0, len(services)*2)
	for i, service := range services {
		red := series[i]
		if red == nil {
			continue
		}

		latency := causal.Detect(red.Metric(model.MetricLatencyP99), causal.DetectOptions{
			Direction: causal.DirectionUp, Service: service,
			Subject: service, Metric: string(model.MetricLatencyP99),
		})
		errorRate := causal.Detect(red.Metric(model.MetricErrorRate), causal.DetectOptions{
			Direction: causal.DirectionUp, Service: service,
			Subject: service, Metric: string(model.MetricErrorRate),
			// An error rate moving from 0.01% to 0.04% is a fourfold rise and
			// is not an incident.
			Floor: 0.005,
		})

		signals := confirmationSignals(service, latency, errorRate, resources)
		out = append(out, causal.Confirm(latency, signals, 0)...)
		out = append(out, causal.Confirm(errorRate, signals, 0)...)
	}

	// Only the anomalies inside the window the caller asked about: the extra
	// history exists to give the detectors a baseline, not to report last
	// night's incident as part of this one.
	kept := out[:0]
	for _, anomaly := range out {
		if anomaly.Timestamp.Before(req.Range.From) || anomaly.Timestamp.After(req.Range.To) {
			continue
		}
		kept = append(kept, anomaly)
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].Timestamp.Before(kept[j].Timestamp) })
	return kept
}

// confirmationSignals turns everything that is not the series under test into
// the independent evidence that can corroborate it.
func confirmationSignals(service string, latency, errorRate []model.Anomaly, resources map[string]model.ResourceSnapshot) []causal.ConfirmationSignal {
	signals := make([]causal.ConfirmationSignal, 0, len(latency)+len(errorRate)+1)
	for _, a := range errorRate {
		signals = append(signals, causal.ConfirmationSignal{
			At: a.Timestamp, Family: causal.FamilyErrors, Subject: service, Description: a.Summary,
		})
	}
	for _, a := range latency {
		signals = append(signals, causal.ConfirmationSignal{
			At: a.Timestamp, Family: causal.FamilyLatency, Subject: service, Description: a.Summary,
		})
	}
	if snapshot, ok := resources[service]; ok && snapshot.Saturated() {
		// A saturated resource has no timestamp of its own here — the query
		// returns the window's peak — so it corroborates anything in the
		// window. That is honest: the resource was at its limit for some of
		// it, and which minute is a question for the metric chart.
		for _, a := range append(append([]model.Anomaly{}, latency...), errorRate...) {
			signals = append(signals, causal.ConfirmationSignal{
				At: a.Timestamp, Family: causal.FamilySaturation, Subject: service,
				Description: fmt.Sprintf("a resource on %s reached its limit in this window", service),
			})
			break
		}
	}
	return signals
}

// baselineWindow widens the read so the detectors have history to judge
// against. The anomalies outside the caller's window are dropped afterwards.
func baselineWindow(window model.TimeRange) model.TimeRange {
	lookback := time.Duration(baselineMultiple) * window.Duration()
	if lookback < minimumBaseline {
		lookback = minimumBaseline
	}
	return model.TimeRange{From: window.From.Add(-lookback), To: window.To}
}

func (e *Engine) deployments(ctx context.Context, req Request, services []string, result *Investigation) []model.ChangeEvent {
	if e.changes == nil {
		result.note("no change log is configured, so deploy proximity did not contribute to any score", model.Say("say.note.noChangeLog"))
		return nil
	}
	changes, err := e.changes.Changes(ctx, model.ChangeFilter{
		Range: model.TimeRange{
			From: req.Range.From.Add(-changeHorizon),
			To:   req.Range.To.Add(changeHorizon),
		},
		Services:    services,
		Environment: req.Environment,
	})
	if err != nil {
		e.logger.Warn("investigate: change log unavailable", "error", err)
		result.note("the change log could not be read, so deploy proximity did not contribute to any score", model.Say("say.note.changeLogFailed"))
		return nil
	}
	return changes
}

// newLogLookback is how long a log shape must have been absent to count as
// new. A day covers the nightly jobs and the morning peak, so a line those
// write every day is not news when an incident happens to follow them.
const newLogLookback = 24 * time.Hour

// newLogShapes is the warn-and-above log patterns first written inside the
// window, as timeline events at their first sighting, limited to the
// services the incident can reach when it names any.
func (e *Engine) newLogShapes(ctx context.Context, req Request, scope []string, result *Investigation) []model.SignalEvent {
	if e.logs == nil {
		return nil
	}
	patterns, err := e.logs.LogPatterns(ctx, model.LogPatternFilter{
		Range:           req.Range,
		Environment:     req.Environment,
		MinSeverity:     model.SeverityWarn,
		Lookback:        newLogLookback,
		Limit:           newLogLimit,
		AllowedServices: req.AllowedServices,
	})
	if err != nil {
		e.logger.Warn("investigate: log patterns unavailable", "error", err)
		result.note("the log patterns could not be read, so new log lines are not on the timeline", model.Say("say.note.noLogPatterns"))
		return nil
	}
	inScope := make(map[string]bool, len(scope))
	for _, service := range scope {
		inScope[service] = true
	}
	events := make([]model.SignalEvent, 0, len(patterns))
	events = append(events, e.logSpikes(ctx, req, scope, inScope, result)...)
	for _, pattern := range patterns {
		if scope != nil && !inScope[pattern.Service] {
			continue
		}
		severity := model.SeverityMedium
		if pattern.Errors > 0 {
			severity = model.SeverityHigh
		}
		event := model.SignalEvent{
			Timestamp:   pattern.FirstSeen.UTC(),
			Type:        model.EventLog,
			Severity:    severity,
			Service:     pattern.Service,
			Environment: pattern.Environment,
			Message:     pattern.Template,
			Fingerprint: "log:" + pattern.Hash,
			Value:       float64(pattern.Count),
			Attributes:  map[string]string{"pattern": pattern.Hash, "new": "true"},
		}
		causal.RedactEvent(&event)
		events = append(events, event.DeriveID())
	}
	return events
}

// logSpikeRatio is how many times its usual rate a known line has to be written
// at to be worth a place on the timeline. Log volume wanders by a factor of two
// or three with traffic alone; five is a change in what the code is doing.
const logSpikeRatio = 5

// logSpikeMinLines keeps a line written three times instead of never out: a
// ratio over almost nothing is noise.
const logSpikeMinLines = 20

// logSpikes is the warn-and-above lines that were already being written, at many
// times their rate before the window. A failure often says what it always says,
// only far more of it, and a list of new lines alone would not see it.
func (e *Engine) logSpikes(ctx context.Context, req Request, scope []string, inScope map[string]bool, result *Investigation) []model.SignalEvent {
	spikes, err := e.logs.LogPatternSpikes(ctx, model.LogPatternSpikeFilter{
		Range:           req.Range,
		Environment:     req.Environment,
		MinSeverity:     model.SeverityWarn,
		Lookback:        newLogLookback,
		MinRatio:        logSpikeRatio,
		MinLines:        logSpikeMinLines,
		Limit:           newLogLimit,
		AllowedServices: req.AllowedServices,
	})
	if err != nil {
		e.logger.Warn("investigate: log spikes unavailable", "error", err)
		result.note("the log patterns could not be read, so log spikes are not on the timeline", model.Say("say.note.noLogPatterns"))
		return nil
	}
	events := make([]model.SignalEvent, 0, len(spikes))
	for _, spike := range spikes {
		if scope != nil && !inScope[spike.Service] {
			continue
		}
		severity := model.SeverityMedium
		if spike.Errors > 0 {
			severity = model.SeverityHigh
		}
		event := model.SignalEvent{
			Timestamp:   spike.FirstSeen.UTC(),
			Type:        model.EventLog,
			Severity:    severity,
			Service:     spike.Service,
			Environment: spike.Environment,
			Message:     spike.Template,
			Fingerprint: "log:" + spike.Hash,
			Value:       float64(spike.Count),
			Attributes:  map[string]string{"pattern": spike.Hash, "spike": strconv.FormatFloat(spike.Ratio, 'f', 1, 64)},
		}
		causal.RedactEvent(&event)
		events = append(events, event.DeriveID())
	}
	return events
}

// newLogLimit bounds how many new shapes one investigation shows. Past a few
// dozen it is a deploy that changed every log line, which the deploy says.
const newLogLimit = 25

// attachNewLogs adds a supporting fact to each candidate that wrote a line of a
// shape it had never written before, or a known one far more often. It adds no
// score: see newLogShapes.
func attachNewLogs(candidates []model.RootCauseCandidate, logs []model.SignalEvent) {
	for i := range candidates {
		for _, event := range logs {
			if event.Service != candidates[i].Component {
				continue
			}
			if ratio := event.Attributes["spike"]; ratio != "" {
				candidates[i].Evidence = append(candidates[i].Evidence, model.Evidence{
					Kind:      model.EvidenceNewLogPattern,
					Source:    "logs",
					Timestamp: event.Timestamp,
					Severity:  event.Severity,
					Relation:  model.RelationSupports,
					Summary: fmt.Sprintf("%s wrote a known log line at %s times its usual rate, %.0f times in the window: %q",
						event.Service, ratio, event.Value, event.Message),
					SummaryPhrase: model.Say("say.evidence.logSpike", "service", event.Service, "ratio", ratio,
						"count", event.Value, "line", event.Message),
					EventID: event.ID,
				})
				continue
			}
			candidates[i].Evidence = append(candidates[i].Evidence, model.Evidence{
				Kind:      model.EvidenceNewLogPattern,
				Source:    "logs",
				Timestamp: event.Timestamp,
				Severity:  event.Severity,
				Relation:  model.RelationSupports,
				Summary: fmt.Sprintf("%s wrote a log line not seen in the %s before, first at %s, %.0f times: %q",
					event.Service, newLogLookback, event.Timestamp.Format("15:04:05"), event.Value, event.Message),
				SummaryPhrase: model.Say("say.evidence.newLog", "service", event.Service,
					"lookback_ns", newLogLookback.Nanoseconds(), "at", event.Timestamp, "count", event.Value,
					"line", event.Message),
				EventID: event.ID,
			})
		}
	}
}

func changeEvent(change model.ChangeEvent) model.SignalEvent {
	event := model.SignalEvent{
		Timestamp:      change.OccurredAt.UTC(),
		Type:           model.EventDeployment,
		Service:        change.Service,
		ServiceVersion: change.Version,
		Environment:    change.Environment,
		DeploymentID:   change.ID,
		Message:        change.Label(),
	}
	causal.RedactEvent(&event)
	return event.DeriveID()
}

func sortEvents(events []model.SignalEvent) {
	sort.SliceStable(events, func(i, j int) bool {
		if !events[i].Timestamp.Equal(events[j].Timestamp) {
			return events[i].Timestamp.Before(events[j].Timestamp)
		}
		return events[i].ID < events[j].ID
	})
}

// grade computes the incident severity from what the window actually held.
func (e *Engine) grade(ctx context.Context, req Request, result Investigation, counts model.SignalCounts) model.IncidentSeverity {
	in := causal.SeverityInput{
		Blast:        result.Blast,
		LatencyRatio: worstLatencyRatio(result.Anomalies),
		Tier:         -1,
		Recovered:    req.ResolvedAt != nil,
	}
	if counts.Requests > 0 {
		in.ErrorRate = float64(counts.Errors) / float64(counts.Requests)
	}
	if services, err := e.telemetry.Services(ctx, model.ServiceFilter{
		Range: req.Range, Environment: req.Environment, AllowedServices: req.AllowedServices,
	}); err == nil {
		in.TotalServices = len(services)
	}
	if tier, ok := e.tierOf(ctx, req.Environment, result.RootComponent()); ok {
		in.Tier = tier
	}
	return causal.GradeSeverity(in)
}

func worstLatencyRatio(anomalies []model.Anomaly) float64 {
	worst := 1.0
	for _, a := range anomalies {
		if causal.FamilyOf(a.Metric) != causal.FamilyLatency || a.Baseline == 0 {
			continue
		}
		if ratio := a.Current / a.Baseline; ratio > worst {
			worst = ratio
		}
	}
	return worst
}

// tierOf reads the registry's criticality for a component. The second return
// is false when the registry does not know, which is different from tier 5 and
// scores differently.
func (e *Engine) tierOf(ctx context.Context, environment, component string) (int, bool) {
	if e.registry == nil || component == "" {
		return 0, false
	}
	entries, err := e.registry.Registry(ctx, environment)
	if err != nil {
		e.logger.Warn("investigate: registry unavailable", "error", err)
		return 0, false
	}
	for _, entry := range entries {
		if entry.Service == component {
			return entry.Tier, true
		}
	}
	return 0, false
}

// playbookSignals flattens the investigation into the measurements the rules
// read.
func (e *Engine) playbookSignals(result Investigation, resources map[string]model.ResourceSnapshot, counts model.SignalCounts, baselineErrorRate float64) playbook.Signals {
	signals := playbook.Signals{
		Component:    result.RootComponent(),
		Environment:  result.Environment,
		EventCounts:  map[model.EventType]int{},
		LatencyRatio: worstLatencyRatio(result.Anomalies),
		// Counted, not reported: a retry is an attempt that repeats a call
		// already made in the same trace. Nothing in OTLP marks one, and a
		// rule about retry storms that reads a field nobody populates is a
		// rule that can never fire.
		RetryRatio:        counts.RetryRatio(),
		BaselineErrorRate: baselineErrorRate,
	}
	if result.RootCause != nil {
		signals.Service = result.RootCause.Service
		if result.RootCause.Kind == model.NodeInfrastructure {
			signals.Dependency = result.RootCause.Component
		}
	}
	for _, event := range result.Timeline {
		signals.EventCounts[event.Type]++
		if signals.Dependency == "" && event.Dependency != "" && event.Component() == result.RootComponent() {
			signals.Dependency = event.Dependency
		}
		if signals.Caller == "" && event.Dependency != "" && event.Service != "" {
			signals.Caller = event.Service
		}
		// A statement made too often is on the timeline as a database event
		// too, and each of its calls may be fast.
		if event.Type == model.EventDBSlowQuery && event.Detector != "statement_calls_per_trace" {
			signals.SlowQueries++
		}
		if event.HTTPStatus >= 500 {
			signals.ConnectionType = "http"
		}
		// Which database or broker was called decides which CLI the generated
		// commands are written in. The classifier carried it here under its
		// OTLP name; nothing else in the pipeline knows it.
		if event.Component() == result.RootComponent() {
			if system := event.Attributes["db.system"]; system != "" && signals.DBSystem == "" {
				signals.DBSystem = system
			}
			if system := event.Attributes["messaging.system"]; system != "" && signals.MessagingSystem == "" {
				signals.MessagingSystem = system
			}
		}
	}
	if counts.Requests > 0 {
		signals.ErrorRate = float64(counts.Errors) / float64(counts.Requests)
	}
	if counts.HTTPRequests > 0 {
		signals.HTTP5xxShare = float64(counts.HTTP5xx) / float64(counts.HTTPRequests)
	}
	for _, issue := range result.Issues {
		if issue.Dependency != "" && signals.Dependency == "" {
			signals.Dependency = issue.Dependency
		}
	}
	if finding, ok := statementOn(result.Statements, result.RootComponent()); ok {
		signals.Statement = finding.Statement
	}
	for _, finding := range result.Statements {
		// The component is the database in an incident and the caller on a
		// service page. The same statement is the answer to both.
		onRoot := finding.Dependency == result.RootComponent() || finding.Service == result.RootComponent()
		if onRoot && (finding.Has(model.StatementAmplified) || finding.Has(model.StatementRepeated)) {
			signals.AmplifiedStatement = finding.Statement
			break
		}
	}
	if snapshot, ok := resources[signals.Service]; ok {
		signals.CPU = snapshot.CPU
		signals.Memory = snapshot.Memory
		signals.CPUThrottled = snapshot.CPUThrottled
		signals.Disk = snapshot.Disk
		signals.PoolUtilisation = snapshot.PoolUtilisation
		signals.WaitingConnections = int(snapshot.WaitingConnections)
		signals.QueueLagSeconds = snapshot.QueueLagSeconds
		signals.QueueLagMessages = snapshot.QueueLagMessages
		signals.CacheHitRatio = snapshot.CacheHitRatio
	}
	applyDeployment(&signals, result)
	if signals.ConnectionType == "" {
		signals.ConnectionType = connectionTypeOfComponent(result)
	}
	return signals
}

// applyDependencyLatency reads what the rules say about a dependency from that
// dependency: the p99 and the ratio of the calls to it, not the worst anomaly
// the service happened to have.
//
// Nothing that fails here fails the playbook. A value it could not read stays
// zero, and a rule treats zero as not measured.
func (e *Engine) applyDependencyLatency(ctx context.Context, signals *playbook.Signals, environment string, window, reference model.TimeRange, allowed []string) {
	// When the cause is the dependency itself the investigation names it as the
	// service. The calls to it are measured from whoever makes them.
	service := signals.Service
	if service == "" || service == signals.Dependency {
		service = signals.Caller
	}
	if service == "" {
		return
	}
	now, err := e.telemetry.Service(ctx, service, model.ServiceFilter{
		Range: window, Environment: environment, AllowedServices: allowed,
	})
	if err != nil {
		e.logger.Warn("investigate: dependency latency unavailable", "service", service, "error", err)
		return
	}
	signals.P99NS = now.Latency.P99
	for _, dependency := range now.Downstreams {
		if dependency.Service == signals.Dependency {
			signals.P99NS = dependency.Latency.P99
		}
	}

	before, err := e.telemetry.Service(ctx, service, model.ServiceFilter{
		Range: reference, Environment: environment, AllowedServices: allowed,
	})
	if err != nil {
		return
	}
	signals.DBLatencyRatio = latencyRatioOf(now.Downstreams, before.Downstreams, "db")
	signals.CacheLatencyRatio = latencyRatioOf(now.Downstreams, before.Downstreams, "cache")
}

// latencyRatioOf is one kind of dependency's p99 over its baseline. Zero means
// there was nothing to compare, which a rule reads as not measured.
func latencyRatioOf(now, before []model.Dependency, kind string) float64 {
	match := func(connection string) bool { return connection == kind }
	current, ok := weightedP99(now, match)
	if !ok {
		return 0
	}
	baseline, ok := weightedP99(before, match)
	if !ok || baseline == 0 {
		return 0
	}
	return current / baseline
}

// applyDeployment records the nearest deploy and which side of the failure it
// landed on.
//
// The sign is the point. A deploy before the first bad event is a suspect; the
// same deploy afterwards is a coincidence, and a regression rule that ignored
// the ordering would send somebody to roll back a version that was fine.
func applyDeployment(signals *playbook.Signals, result Investigation) {
	signals.DeploymentRelated = len(result.Deployments) > 0
	if len(result.Deployments) == 0 || result.FirstBad == nil {
		return
	}

	onset := result.FirstBad.Event.Timestamp
	var nearest *model.ChangeEvent
	for i := range result.Deployments {
		deploy := &result.Deployments[i]
		if deploy.Kind != model.ChangeDeploy {
			continue
		}
		// A deploy of an unrelated service is not this incident's suspect,
		// unless nothing narrower is known.
		if signals.Service != "" && deploy.Service != "" && deploy.Service != signals.Service {
			continue
		}
		if nearest == nil ||
			absDuration(onset.Sub(deploy.OccurredAt)) < absDuration(onset.Sub(nearest.OccurredAt)) {
			nearest = deploy
		}
	}
	if nearest == nil {
		return
	}
	signals.DeploymentLeadSeconds = onset.Sub(nearest.OccurredAt).Seconds()
	signals.DeploymentVersion = nearest.Version
	signals.DeploymentPrevious = nearest.PreviousVersion
	signals.DeploymentCommit = nearest.CommitSHA
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// baselineErrorRate is the error rate over the stretch immediately before the
// window, which is what "far above baseline" is measured against.
//
// It is a read rather than a field on the investigation because no other step
// needs it, and an unavailable one costs a rule a condition rather than
// failing the investigation.
// affectedUsers counts the distinct people whose request failed in the
// incident's services, read from the attributes the application puts on its
// spans. Zero when no store answers or no span carried one: the severity then
// says no user count was available rather than estimating one.
func (e *Engine) affectedUsers(ctx context.Context, req Request, services []string) uint64 {
	if e.users == nil || len(services) == 0 {
		return 0
	}
	report, err := e.users.Business(ctx, model.BusinessFilter{
		Range: req.Range, Environment: req.Environment, Services: services, UserAttributes: e.userAttrs,
	})
	if err != nil {
		e.logger.Warn("investigate: affected users", "error", err)
		return 0
	}
	return report.Total.UsersFailed
}

func (e *Engine) baselineErrorRate(ctx context.Context, req Request, result Investigation) float64 {
	service := result.RootComponent()
	if result.RootCause != nil && result.RootCause.Service != "" {
		service = result.RootCause.Service
	}
	if service == "" {
		return 0
	}
	reference := model.TimeRange{From: baselineWindow(req.Range).From, To: req.Range.From}
	series, err := e.telemetry.RED(ctx, model.REDFilter{
		Range: reference, Service: service, Environment: req.Environment,
		Kind: model.KindServer.String(), Step: step,
	})
	if err != nil {
		e.logger.Warn("investigate: baseline error rate unavailable", "service", service, "error", err)
		return 0
	}
	return meanOf(series.Metric(model.MetricErrorRate).Values())
}

// connectionTypeOfComponent finds what kind of thing the root component is,
// from the events that named it.
func connectionTypeOfComponent(result Investigation) string {
	root := result.RootComponent()
	for _, event := range result.Timeline {
		if event.Dependency != root {
			continue
		}
		switch event.Type {
		case model.EventCacheFailure:
			return "cache"
		case model.EventQueueLag:
			return "messaging"
		case model.EventDBSlowQuery:
			return "db"
		}
	}
	return ""
}

// explain assembles the deterministic answer to "why is this red".
func (e *Engine) explain(ctx context.Context, req Request, result Investigation) model.Explanation {
	in := causal.ExplainInput{
		Subject:   result.RootComponent(),
		Candidate: result.RootCause,
		Chain:     result.Graph.ChainLabels,
		Anomalies: result.Anomalies,
		Blast:     &result.Blast,
	}
	if result.FirstBad != nil {
		in.FirstBad = result.FirstBad.Reason
		in.FirstBadPhrase = result.FirstBad.ReasonPhrase
	}
	if len(result.Issues) > 0 {
		top := result.Issues[0]
		in.TopIssue = &top
	}
	if service := explainSubject(result); service != "" {
		in.Subject = service
		if dna, err := e.DNA(ctx, service, req.Environment, req.Range, req.AllowedServices); err == nil {
			in.DNA = &dna
		}
		in.Hotspots = e.serviceHotspots(ctx, service, req.Environment, req.Range, req.AllowedServices)
	}
	return causal.Explain(in)
}

// serviceHotspots is which of a service's nodes and requests stand out. A
// store that fails costs only this part of the answer.
//
// The requests are read as the transaction list reads them: without what the
// operators excluded, graded by their static thresholds. When those rules
// cannot be read the requests are left out of the answer rather than read
// without them — an excluded health check named as the request that stands
// out is a wrong answer that looks like a right one, as the API says of the
// list itself.
func (e *Engine) serviceHotspots(ctx context.Context, service, environment string, window model.TimeRange, allowed []string) []model.Hotspot {
	if e.hotspots == nil || service == "" {
		return nil
	}
	instances, err := e.hotspots.Instances(ctx, model.InstanceFilter{Range: window, Service: service, Environment: environment})
	if err != nil {
		e.logger.Warn("investigate: instances unavailable", "service", service, "error", err)
	}

	filter := model.TransactionFilter{Range: window, Environment: environment, Service: service, AllowedServices: allowed}
	readable := true
	if e.rules != nil {
		if filter.Exclude, err = e.rules.TransactionRules(ctx); err != nil {
			e.logger.Warn("investigate: transaction rules unavailable, requests left out of the hotspots", "error", err)
			readable = false
		} else if filter.Thresholds, err = e.rules.TransactionThresholds(ctx); err != nil {
			e.logger.Warn("investigate: transaction thresholds unavailable, requests left out of the hotspots", "error", err)
			readable = false
		}
	}

	var transactions []model.BusinessTransaction
	if readable {
		transactions, err = e.hotspots.Transactions(ctx, filter)
		if err != nil {
			e.logger.Warn("investigate: transactions unavailable", "service", service, "error", err)
		}
	}
	return causal.Hotspots(service, instances, transactions)
}

// explainSubject is the service to profile: the root candidate's own service,
// which for an infrastructure root cause is the service that called it.
func explainSubject(result Investigation) string {
	if result.RootCause == nil {
		return ""
	}
	if result.RootCause.Service != "" {
		return result.RootCause.Service
	}
	return result.RootCause.Component
}

func traceSamples(issues []model.Issue, events []model.SignalEvent) []string {
	const wanted = 5
	out := make([]string, 0, wanted)
	seen := map[string]bool{}
	add := func(id string) {
		if id == "" || seen[id] || len(out) >= wanted {
			return
		}
		seen[id] = true
		out = append(out, id)
	}
	// The dominant issue's traces first: they are the ones most likely to show
	// the failure rather than a bystander.
	for _, issue := range issues {
		for _, id := range issue.AffectedTraces {
			add(id)
		}
	}
	for _, event := range events {
		if event.Type.IsFailure() {
			add(event.TraceID)
		}
	}
	return out
}

// predictions extrapolates the error rate of each affected service towards
// total failure.
//
// Only the error rate: it is the one series with a ceiling that means the same
// thing everywhere. A latency prediction would need a per-service timeout
// budget nobody has configured, and inventing one would produce a confident
// number about the wrong threshold.
func (e *Engine) predictions(ctx context.Context, req Request, services []string) []model.Prediction {
	predictions := parallel.Map(ctx, services, parallel.Reads, func(ctx context.Context, service string) *model.Prediction {
		red, err := e.telemetry.RED(ctx, model.REDFilter{
			Range: req.Range, Service: service, Environment: req.Environment,
			Kind: model.KindServer.String(), Step: step,
		})
		if err != nil {
			return nil
		}
		prediction, ok := causal.Predict(red.Metric(model.MetricErrorRate), 1.0, causal.PredictOptions{
			Metric: string(model.MetricErrorRate), Service: service,
		})
		if !ok {
			return nil
		}
		return &prediction
	})

	out := make([]model.Prediction, 0, len(services))
	for _, prediction := range predictions {
		if prediction != nil {
			out = append(out, *prediction)
		}
	}
	return out
}
