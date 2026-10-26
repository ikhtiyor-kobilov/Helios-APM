package causal

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Root-cause scoring.
//
// Nine terms, every one of them a number with a unit and a sentence. The score
// is their weighted sum normalised to 0..100, and it is labelled an evidence
// score everywhere it is shown: 92 means "nine terms were evaluable and this
// component earned 92% of what they could award", not "92% likely". The
// difference matters, because the first can be argued with.
//
// The weights are the design's, and they are configurable. They are served
// with every result so a score can be recomputed by hand from the evidence
// printed beside it — which is the only reason anybody trusts a ranking they
// did not compute themselves.

// Weights are the points each term can award. The names match the spec's
// table, and the defaults are its numbers.
type Weights struct {
	FirstAnomaly           float64 `json:"first_anomaly"`
	DirectDependency       float64 `json:"direct_dependency"`
	TemporalRelation       float64 `json:"temporal_relation"`
	TraceEvidence          float64 `json:"trace_evidence"`
	ErrorPropagation       float64 `json:"error_propagation"`
	DeploymentCorrelation  float64 `json:"deployment_correlation"`
	ResourceSaturation     float64 `json:"resource_saturation"`
	BlastRadiusConsistency float64 `json:"blast_radius_consistency"`
	// CompetingEvidence is subtracted. It is a weight like the others so that
	// an operator who thinks two plausible causes should be penalised harder
	// has one number to change.
	CompetingEvidence float64 `json:"competing_evidence"`
}

// DefaultWeights is the design's table.
func DefaultWeights() Weights {
	return Weights{
		FirstAnomaly:           30,
		DirectDependency:       20,
		TemporalRelation:       20,
		TraceEvidence:          15,
		ErrorPropagation:       10,
		DeploymentCorrelation:  10,
		ResourceSaturation:     10,
		BlastRadiusConsistency: 10,
		CompetingEvidence:      20,
	}
}

const (
	// changeHorizon is how far from an event a deploy can be and still be
	// considered related. It matches the RCA package's, deliberately: two
	// answers to "was this the deploy" that disagree is worse than either.
	scoreChangeHorizon = 30 * time.Minute
	// leadPlateau is the lead beyond which being earlier stops being better.
	scoreLeadPlateau = 5 * time.Minute
	// coincident is how close two components' first events have to be before
	// they count as competing rather than sequential.
	coincident = 45 * time.Second
	// defaultMaxCandidates is how many are returned. An operator reads three.
	defaultMaxCandidates = 5
)

// ScoreInput is everything the ranking needs. Every field is optional, and an
// absent one removes its term from the denominator rather than scoring every
// candidate lower — an instance with no change log must not have a ten-point
// hole in every score.
type ScoreInput struct {
	Events   []model.SignalEvent
	Graph    model.CausalGraph
	Topology model.Topology
	Changes  []model.ChangeEvent
	// FirstBadID is the event the first-bad search chose.
	FirstBadID string
	// AffectedServices is the blast radius' service list, which is what the
	// dependency and consistency terms are measured against.
	AffectedServices []string
	// TraceCoverage is the fraction of failing traces that touched each
	// component, counted in the store. Nil means the term was not evaluable —
	// a guess here would be the least honest number in the whole result.
	TraceCoverage map[string]float64
	// Saturation names components with a resource signal in the window. Nil
	// means resource metrics were not readable.
	Saturation map[string]bool
	// ChangeLogAvailable distinguishes "no deploy near this window" from "the
	// change log could not be read", which score very differently.
	ChangeLogAvailable bool
	Environment        string
	Weights            Weights
	Max                int
}

// Score ranks the components the evidence points at.
func Score(in ScoreInput) []model.RootCauseCandidate {
	if in.Weights == (Weights{}) {
		in.Weights = DefaultWeights()
	}
	if in.Max <= 0 {
		in.Max = defaultMaxCandidates
	}

	byComponent := groupByComponent(in.Events)
	if len(byComponent) == 0 {
		return []model.RootCauseCandidate{}
	}

	firstBad, hasFirstBad := eventByID(in.Events, in.FirstBadID)
	firsts := firstEventPerComponent(byComponent)
	reach := callReach(in.Topology)
	hops := hopsFromAffected(in.Topology, in.AffectedServices)
	propagation := crossComponentEdges(in.Graph)
	changes := changesByService(in.Changes)
	kinds := componentKinds(in.Topology)

	candidates := make([]model.RootCauseCandidate, 0, len(byComponent))
	for component, events := range byComponent {
		candidate := model.RootCauseCandidate{
			Component:   component,
			Kind:        kinds[component],
			Service:     serviceOf(events),
			Environment: in.Environment,
			ScoreLabel:  "evidence score out of 100",
			FirstSeen:   firsts[component],
		}
		if earliest, ok := earliestEvent(events); ok {
			candidate.FirstEventID = earliest.ID
		}

		terms := []model.ScoreTerm{
			firstAnomalyTerm(in, component, firsts, firstBad, hasFirstBad),
			directDependencyTerm(in, component, hops),
			temporalTerm(in, component, firsts),
			traceEvidenceTerm(in, component),
			errorPropagationTerm(in, component, propagation),
			deploymentTerm(in, component, firsts, changes, &candidate),
			saturationTerm(in, component),
			blastConsistencyTerm(in, component, reach),
		}
		penalty := competingTerm(in, component, firsts, reach)

		candidate.Terms = append(terms, penalty)
		candidate.Score = normalize(terms, penalty)
		candidate.Evidence = evidenceFor(component, events, terms, penalty)
		candidate.Summary, candidate.SummaryPhrase = summarizeCandidate(candidate, terms)
		candidates = append(candidates, candidate)
	}

	// Score first, then the earlier first event, then the name: two equal
	// scores must not swap places between one refresh and the next.
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		switch {
		case a.Score != b.Score:
			return a.Score > b.Score
		case !a.FirstSeen.Equal(b.FirstSeen):
			return a.FirstSeen.Before(b.FirstSeen)
		default:
			return a.Component < b.Component
		}
	})
	if len(candidates) > in.Max {
		candidates = candidates[:in.Max]
	}
	return candidates
}

// normalize turns the earned points into 0..100 over the terms that could be
// judged at all.
func normalize(terms []model.ScoreTerm, penalty model.ScoreTerm) float64 {
	var earned, available float64
	for _, t := range terms {
		if !t.Evaluable {
			continue
		}
		available += t.Weight
		earned += t.Earned
	}
	if available == 0 {
		return 0
	}

	score := earned / available * 100
	if penalty.Evaluable && available > 0 {
		// The penalty is expressed in the same points as the terms, so it is
		// scaled the same way before being subtracted.
		score -= penalty.Earned / available * 100
	}
	return math.Round(math.Max(0, math.Min(100, score))*10) / 10
}

// --- the terms --------------------------------------------------------------

// firstAnomalyTerm rewards the component that moved first. It is the heaviest
// term because, in a cascade, being first is the strongest single piece of
// evidence there is.
func firstAnomalyTerm(in ScoreInput, component string, firsts map[string]time.Time, firstBad model.SignalEvent, has bool) model.ScoreTerm {
	term := model.ScoreTerm{Name: "first_anomaly", Weight: in.Weights.FirstAnomaly, Evaluable: true}
	if !has {
		term.Evaluable = false
		term.Why = "no confirmed first event was found in this window"
		term.WhyPhrase = model.Say("say.term.firstAnomaly.none")
		return term
	}

	origin := firstBad.Timestamp
	own, ok := firsts[component]
	if !ok {
		term.Why = "this component has no event in the window"
		term.WhyPhrase = model.Say("say.term.firstAnomaly.silent")
		return term
	}
	lead := own.Sub(origin)
	switch {
	case lead <= 0:
		term.Earned = term.Weight
		term.Why = fmt.Sprintf("the first confirmed event of the incident, at %s, is on this component",
			own.UTC().Format("15:04:05"))
		term.WhyPhrase = model.Say("say.term.firstAnomaly.first", "at", own)
	case lead >= scoreLeadPlateau:
		term.Why = fmt.Sprintf("it first appeared %s after the incident began, too late to have started it",
			formatGap(lead))
		term.WhyPhrase = model.Say("say.term.firstAnomaly.late", "gap_ns", lead.Nanoseconds())
	default:
		// Fractional credit, capped at 60% of the term: appearing shortly
		// after the first event is suggestive and is not the same as being it.
		term.Earned = term.Weight * 0.6 * (1 - float64(lead)/float64(scoreLeadPlateau))
		term.Why = fmt.Sprintf("it appeared %s after the first confirmed event", formatGap(lead))
		term.WhyPhrase = model.Say("say.term.firstAnomaly.after", "gap_ns", lead.Nanoseconds())
	}
	return term
}

// directDependencyTerm rewards being close, in the call graph, to what broke.
func directDependencyTerm(in ScoreInput, component string, hops map[string]int) model.ScoreTerm {
	term := model.ScoreTerm{Name: "direct_dependency", Weight: in.Weights.DirectDependency, Evaluable: true}
	if len(in.Topology.Edges) == 0 {
		term.Evaluable = false
		term.Why = "no call graph was observed in this window"
		term.WhyPhrase = model.Say("say.term.dependency.noGraph")
		return term
	}

	distance, ok := hops[component]
	if !ok {
		term.Why = "nothing affected calls this component, directly or otherwise"
		term.WhyPhrase = model.Say("say.term.dependency.unreached")
		return term
	}
	switch distance {
	case 0:
		// The component is itself one of the affected services. It can be the
		// cause, but it is also the population every symptom is drawn from, so
		// this earns less than being something they all call.
		term.Earned = term.Weight * 0.5
		term.Why = "it is one of the affected services"
		term.WhyPhrase = model.Say("say.term.dependency.self")
	case 1:
		term.Earned = term.Weight
		term.Why = "it is called directly by an affected service"
		term.WhyPhrase = model.Say("say.term.dependency.direct")
	case 2:
		term.Earned = term.Weight * 0.6
		term.Why = "it is two calls below an affected service"
		term.WhyPhrase = model.Say("say.term.dependency.hops", "hops", 2)
	case 3:
		term.Earned = term.Weight * 0.3
		term.Why = "it is three calls below an affected service"
		term.WhyPhrase = model.Say("say.term.dependency.hops", "hops", 3)
	default:
		term.Why = fmt.Sprintf("it is %d calls away, too far for the correlation to be causal", distance)
		term.WhyPhrase = model.Say("say.term.dependency.far", "hops", distance)
	}
	return term
}

// temporalTerm rewards moving before the other failing components, which is
// the direction causation runs.
func temporalTerm(in ScoreInput, component string, firsts map[string]time.Time) model.ScoreTerm {
	term := model.ScoreTerm{Name: "temporal_relation", Weight: in.Weights.TemporalRelation, Evaluable: true}
	own, ok := firsts[component]
	if !ok || len(firsts) < 2 {
		term.Evaluable = false
		term.Why = "there is only one component in this incident, so there is no order to judge"
		term.WhyPhrase = model.Say("say.term.temporal.alone")
		return term
	}

	others := make([]time.Time, 0, len(firsts)-1)
	for name, ts := range firsts {
		if name != component {
			others = append(others, ts)
		}
	}
	sort.Slice(others, func(i, j int) bool { return others[i].Before(others[j]) })
	middle := others[len(others)/2]

	lead := middle.Sub(own)
	switch {
	case lead <= 0:
		term.Why = "it moved after most of the other components"
		term.WhyPhrase = model.Say("say.term.temporal.after")
	case lead >= scoreLeadPlateau:
		term.Earned = term.Weight
		term.Why = fmt.Sprintf("it moved %s before the middle of the other components", formatGap(lead))
		term.WhyPhrase = model.Say("say.term.temporal.before", "gap_ns", lead.Nanoseconds())
	default:
		term.Earned = term.Weight * float64(lead) / float64(scoreLeadPlateau)
		term.Why = fmt.Sprintf("it moved %s before the middle of the other components", formatGap(lead))
		term.WhyPhrase = model.Say("say.term.temporal.before", "gap_ns", lead.Nanoseconds())
	}
	return term
}

// traceEvidenceTerm is the fraction of failing requests that actually touched
// the component. It is counted in the store, never estimated here.
func traceEvidenceTerm(in ScoreInput, component string) model.ScoreTerm {
	term := model.ScoreTerm{Name: "trace_evidence", Weight: in.Weights.TraceEvidence}
	if in.TraceCoverage == nil {
		term.Why = "no failing traces were sampled for this window"
		term.WhyPhrase = model.Say("say.term.trace.none")
		return term
	}
	term.Evaluable = true
	share := in.TraceCoverage[component]
	term.Earned = term.Weight * math.Max(0, math.Min(1, share))
	term.Why = fmt.Sprintf("%.0f%% of the failing traces touch it", share*100)
	term.WhyPhrase = model.Say("say.term.trace.share", "share_ratio", share)
	return term
}

// errorPropagationTerm rewards being the source of the causal edges rather
// than their destination.
func errorPropagationTerm(in ScoreInput, component string, propagation map[string]int) model.ScoreTerm {
	term := model.ScoreTerm{Name: "error_propagation", Weight: in.Weights.ErrorPropagation}
	if len(propagation) == 0 {
		term.Why = "no causal edge was established between components"
		term.WhyPhrase = model.Say("say.term.propagation.none")
		return term
	}
	term.Evaluable = true

	var most int
	for _, n := range propagation {
		if n > most {
			most = n
		}
	}
	own := propagation[component]
	if most > 0 {
		term.Earned = term.Weight * float64(own) / float64(most)
	}
	switch own {
	case 0:
		term.Why = "no failure was observed spreading out of it"
		term.WhyPhrase = model.Say("say.term.propagation.zero")
	case 1:
		term.Why = "one other component's failure is attributed to it"
		term.WhyPhrase = model.Say("say.term.propagation.count", "count", 1)
	default:
		term.Why = fmt.Sprintf("%d other components' failures are attributed to it", own)
		term.WhyPhrase = model.Say("say.term.propagation.count", "count", own)
	}
	return term
}

// deploymentTerm rewards a change landing near the component's first event,
// and attaches the change so the console can link to it.
func deploymentTerm(in ScoreInput, component string, firsts map[string]time.Time,
	changes map[string][]model.ChangeEvent, candidate *model.RootCauseCandidate) model.ScoreTerm {

	term := model.ScoreTerm{Name: "deployment_correlation", Weight: in.Weights.DeploymentCorrelation}
	if !in.ChangeLogAvailable {
		term.Why = "the change log was not available, so deploy proximity counted for nothing"
		term.WhyPhrase = model.Say("say.term.deploy.noLog")
		return term
	}
	term.Evaluable = true

	own, ok := firsts[component]
	if !ok {
		return term
	}
	nearest, gap, found := nearestChangeTo(changes[component], own)
	if !found {
		term.Why = "no change was logged near this component"
		term.WhyPhrase = model.Say("say.term.deploy.none")
		return term
	}

	term.Earned = term.Weight * (1 - float64(gap)/float64(scoreChangeHorizon))
	term.Why = fmt.Sprintf("%s was deployed %s before it first moved", nearest.Label(), formatGap(gap))
	term.WhyPhrase = model.Say("say.term.deploy.near", "change", nearest.Label(), "gap_ns", gap.Nanoseconds())
	event := nearest
	candidate.Change = &event
	return term
}

// saturationTerm rewards a resource actually running out, which is the
// difference between "it got slower" and "it stopped accepting work".
func saturationTerm(in ScoreInput, component string) model.ScoreTerm {
	term := model.ScoreTerm{Name: "resource_saturation", Weight: in.Weights.ResourceSaturation}
	if in.Saturation == nil {
		term.Why = "no resource metrics were available for this window"
		term.WhyPhrase = model.Say("say.term.saturation.noData")
		return term
	}
	term.Evaluable = true
	if in.Saturation[component] {
		term.Earned = term.Weight
		term.Why = "a resource on it reached its limit during the window"
		term.WhyPhrase = model.Say("say.term.saturation.hit")
	} else {
		term.Why = "no resource on it reached its limit"
		term.WhyPhrase = model.Say("say.term.saturation.none")
	}
	return term
}

// blastConsistencyTerm asks whether the damage is the shape this component
// would produce: everything affected should be able to reach it.
func blastConsistencyTerm(in ScoreInput, component string, reach map[string]map[string]struct{}) model.ScoreTerm {
	term := model.ScoreTerm{Name: "blast_radius_consistency", Weight: in.Weights.BlastRadiusConsistency}
	if len(in.AffectedServices) == 0 || len(in.Topology.Edges) == 0 {
		term.Why = "the blast radius or the call graph is empty, so consistency could not be judged"
		term.WhyPhrase = model.Say("say.term.blast.noData")
		return term
	}
	term.Evaluable = true

	var consistent int
	for _, service := range in.AffectedServices {
		if service == component {
			consistent++
			continue
		}
		if _, ok := reach[service][component]; ok {
			consistent++
		}
	}
	share := float64(consistent) / float64(len(in.AffectedServices))
	term.Earned = term.Weight * share
	term.Why = fmt.Sprintf("%d of the %d affected services depend on it", consistent, len(in.AffectedServices))
	term.WhyPhrase = model.Say("say.term.blast.share", "count", consistent, "total", len(in.AffectedServices))
	return term
}

// competingTerm is the penalty: another component with an equally early and
// equally unexplained story means this one is less likely to be the answer.
func competingTerm(in ScoreInput, component string, firsts map[string]time.Time, reach map[string]map[string]struct{}) model.ScoreTerm {
	term := model.ScoreTerm{Name: "competing_evidence", Weight: in.Weights.CompetingEvidence}
	own, ok := firsts[component]
	if !ok || len(firsts) < 2 {
		term.Why = "nothing else in this incident competes with it"
		term.WhyPhrase = model.Say("say.term.competing.alone")
		return term
	}
	term.Evaluable = true

	var competitors []string
	for name, ts := range firsts {
		if name == component {
			continue
		}
		if ts.Sub(own).Abs() > coincident {
			continue
		}
		// A competitor this component depends on is not a competitor: it is a
		// better answer, and it will out-score this one on its own terms.
		if _, ok := reach[component][name]; ok {
			continue
		}
		if _, ok := reach[name][component]; ok {
			continue
		}
		competitors = append(competitors, name)
	}
	if len(competitors) == 0 {
		term.Why = "no unrelated component moved at the same moment"
		term.WhyPhrase = model.Say("say.term.competing.none")
		return term
	}

	sort.Strings(competitors)
	// Two independent competitors is already as ambiguous as it gets; more
	// than that says the same thing.
	term.Earned = term.Weight * math.Min(1, float64(len(competitors))/2)
	term.Why = fmt.Sprintf("%s moved at the same moment with no dependency relationship", joinNames(competitors))
	term.WhyPhrase = model.Say("say.term.competing.some", "first", competitors[0], "others", len(competitors)-1)
	return term
}

// --- supporting shapes ------------------------------------------------------

func groupByComponent(events []model.SignalEvent) map[string][]model.SignalEvent {
	out := map[string][]model.SignalEvent{}
	for _, e := range events {
		// Requests and plain spans are context, not accusations: every service
		// in the window has them, and letting them nominate a candidate would
		// put the whole estate on the list.
		if e.Type == model.EventRequest || e.Type == model.EventSpan || e.Type == model.EventDeployment {
			continue
		}
		if c := e.Component(); c != "" {
			out[c] = append(out[c], e)
		}
	}
	return out
}

func firstEventPerComponent(byComponent map[string][]model.SignalEvent) map[string]time.Time {
	out := make(map[string]time.Time, len(byComponent))
	for component, events := range byComponent {
		if earliest, ok := earliestEvent(events); ok {
			out[component] = earliest.Timestamp
		}
	}
	return out
}

func earliestEvent(events []model.SignalEvent) (model.SignalEvent, bool) {
	var best model.SignalEvent
	var found bool
	for _, e := range events {
		if !found || e.Timestamp.Before(best.Timestamp) {
			best, found = e, true
		}
	}
	return best, found
}

func eventByID(events []model.SignalEvent, id string) (model.SignalEvent, bool) {
	if id == "" {
		return model.SignalEvent{}, false
	}
	for _, e := range events {
		if e.ID == id {
			return e, true
		}
	}
	return model.SignalEvent{}, false
}

func serviceOf(events []model.SignalEvent) string {
	for _, e := range events {
		if e.Service != "" {
			return e.Service
		}
	}
	return ""
}

// componentKinds labels a component the way the topology does, so a candidate
// can be highlighted on the map without translation.
func componentKinds(topology model.Topology) map[string]string {
	kinds := make(map[string]string, len(topology.Nodes))
	for _, node := range topology.Nodes {
		kinds[node.Name] = node.Kind
	}
	return kinds
}

// hopsFromAffected is the shortest call distance from any affected service
// down to each component.
func hopsFromAffected(topology model.Topology, affected []string) map[string]int {
	direct := map[string][]string{}
	for _, edge := range topology.Edges {
		direct[edge.Client] = append(direct[edge.Client], edge.Server)
	}

	best := map[string]int{}
	for _, start := range affected {
		if _, seen := best[start]; !seen {
			best[start] = 0
		}
		visited := map[string]bool{start: true}
		queue := []string{start}
		for depth := 1; len(queue) > 0; depth++ {
			next := make([]string, 0, len(queue))
			for _, node := range queue {
				for _, child := range direct[node] {
					if visited[child] {
						continue
					}
					visited[child] = true
					if current, seen := best[child]; !seen || depth < current {
						best[child] = depth
					}
					next = append(next, child)
				}
			}
			queue = next
		}
	}
	return best
}

// crossComponentEdges counts, per component, how many other components' events
// its own events are the causal source of.
func crossComponentEdges(graph model.CausalGraph) map[string]int {
	targets := map[string]map[string]struct{}{}
	for _, edge := range graph.Edges {
		if !edge.Type.Causal() || edge.SourceComponent == edge.TargetComponent {
			continue
		}
		if targets[edge.SourceComponent] == nil {
			targets[edge.SourceComponent] = map[string]struct{}{}
		}
		targets[edge.SourceComponent][edge.TargetComponent] = struct{}{}
	}
	out := make(map[string]int, len(targets))
	for component, set := range targets {
		out[component] = len(set)
	}
	return out
}

func changesByService(changes []model.ChangeEvent) map[string][]model.ChangeEvent {
	out := map[string][]model.ChangeEvent{}
	for _, c := range changes {
		out[c.Service] = append(out[c.Service], c)
	}
	return out
}

// nearestChangeTo finds the change closest to a moment, and only accepts one
// that landed before it or within a bucket after: a deploy that happened after
// the failure cannot have caused it.
func nearestChangeTo(changes []model.ChangeEvent, at time.Time) (model.ChangeEvent, time.Duration, bool) {
	var (
		best  model.ChangeEvent
		gap   time.Duration
		found bool
	)
	for _, c := range changes {
		delta := at.Sub(c.OccurredAt)
		if delta < -time.Minute || delta > scoreChangeHorizon {
			continue
		}
		if abs := delta.Abs(); !found || abs < gap {
			best, gap, found = c, abs, true
		}
	}
	return best, gap, found
}

func joinNames(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	case 2:
		return names[0] + " and " + names[1]
	default:
		return fmt.Sprintf("%s and %d others", names[0], len(names)-1)
	}
}

// evidenceFor turns the terms that earned something, and the events behind
// them, into the cards the incident page shows.
func evidenceFor(component string, events []model.SignalEvent, terms []model.ScoreTerm, penalty model.ScoreTerm) []model.Evidence {
	out := make([]model.Evidence, 0, len(terms))
	for _, term := range terms {
		if !term.Evaluable || term.Earned <= 0 {
			continue
		}
		out = append(out, model.Evidence{
			Kind:          evidenceKindOf(term.Name),
			Source:        component,
			Relation:      model.RelationSupports,
			Summary:       term.Why,
			SummaryPhrase: term.WhyPhrase,
		})
	}
	if penalty.Evaluable && penalty.Earned > 0 {
		out = append(out, model.Evidence{
			Kind:          model.EvidenceCompeting,
			Source:        component,
			Relation:      model.RelationContradicts,
			Summary:       penalty.Why,
			SummaryPhrase: penalty.WhyPhrase,
		})
	}

	// The measurements themselves, so a card carries numbers rather than only
	// a sentence about them.
	for _, e := range events {
		if e.Baseline == 0 && e.Value == 0 {
			continue
		}
		out = append(out, model.Evidence{
			Kind:      evidenceKindOfEvent(e),
			Source:    e.Subject(),
			Timestamp: e.Timestamp,
			Metric:    e.Detector,
			Expected:  e.Baseline,
			Actual:    e.Value,
			Severity:  e.Severity,
			Relation:  model.RelationSupports,
			Summary:   e.Message,
			SummaryPhrase: model.Say("say.evidence.event", "event", EventTerm(e.Type), "subject", e.Subject(),
				"at", e.Timestamp),
			EventID: e.ID,
		})
	}
	return out
}

func evidenceKindOf(term string) model.EvidenceKind {
	switch term {
	case "first_anomaly":
		return model.EvidenceFirstAnomaly
	case "trace_evidence":
		return model.EvidenceTracePattern
	case "deployment_correlation":
		return model.EvidenceDeployment
	case "resource_saturation":
		return model.EvidenceSaturation
	case "error_propagation":
		return model.EvidenceErrorSpike
	default:
		return model.EvidenceTracePattern
	}
}

func evidenceKindOfEvent(e model.SignalEvent) model.EvidenceKind {
	switch e.Type {
	case model.EventDBSlowQuery:
		return model.EvidenceDatabase
	case model.EventQueueLag:
		return model.EvidenceQueueLag
	case model.EventCacheFailure:
		return model.EvidenceCache
	case model.EventPoolExhaustion:
		return model.EvidenceSaturation
	case model.EventTimeout:
		return model.EvidenceTimeout
	case model.EventDependencyFailure:
		return model.EvidenceDependencyFailure
	case model.EventError:
		return model.EvidenceErrorSpike
	default:
		return model.EvidenceLatencySpike
	}
}

func summarizeCandidate(candidate model.RootCauseCandidate, terms []model.ScoreTerm) (string, *model.Phrase) {
	var strongest model.ScoreTerm
	for _, t := range terms {
		if t.Evaluable && t.Earned > strongest.Earned {
			strongest = t
		}
	}
	score := math.Round(candidate.Score)
	if strongest.Why == "" {
		return fmt.Sprintf("%s scores %.0f on the available evidence", candidate.Component, candidate.Score),
			model.Say("say.candidate.plain", "component", candidate.Component, "score", score)
	}
	return fmt.Sprintf("%s scores %.0f: %s", candidate.Component, candidate.Score, strongest.Why),
		model.Say("say.candidate.because", "component", candidate.Component, "score", score, "why", strongest.WhyPhrase)
}
