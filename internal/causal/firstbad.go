package causal

import (
	"fmt"
	"sort"
	"time"

	"github.com/sirius-io/sirius/internal/model"
)

// First bad event detection.
//
// The single most valuable thing this layer does, and the one an operator
// consistently gets wrong under pressure: during a cascade the loudest signal
// is the gateway's 500 rate, and the gateway is never the cause. The last
// error is not the cause either — it is the end of the chain.
//
// The earliest timestamp alone is not enough either. Clocks differ between
// hosts, rollup buckets are a minute wide, and a gateway can easily stamp its
// 500 twenty milliseconds before the payment timeout that caused it. So the
// search is over time *and* structure: the winner has to be somewhere the
// causation could have started from.

// FirstBadOptions configures the search.
type FirstBadOptions struct {
	// Topology is the observed call graph. It is required: without it there is
	// no way to tell a caller from a callee, and the search degenerates into
	// "the earliest event", which is the mistake it exists to avoid.
	Topology model.Topology
	// MinSeverity is how confirmed an anomaly has to be to be considered. High
	// is the default, which is exactly the level Confirm promotes to when an
	// independent signal agreed — a single noisy detector cannot win.
	MinSeverity model.AnomalySeverity
	// TieWindow is how close two events have to be to count as simultaneous,
	// at which point depth decides. One rollup bucket by default.
	TieWindow time.Duration
}

const defaultTieWindow = time.Minute

func (o FirstBadOptions) withDefaults() FirstBadOptions {
	if o.MinSeverity == "" {
		o.MinSeverity = model.SeverityHigh
	}
	if o.TieWindow <= 0 {
		o.TieWindow = defaultTieWindow
	}
	return o
}

// FirstBadResult is the chosen event and the reasoning that chose it.
//
// Rejected is carried because "why is the gateway not the cause" is asked
// during every incident review, and an engine that cannot answer it is one
// nobody trusts the next time.
type FirstBadResult struct {
	Event        model.SignalEvent `json:"event"`
	Reason       string            `json:"reason"`
	ReasonPhrase *model.Phrase     `json:"reason_phrase,omitempty"`
	Rejected     []string          `json:"rejected,omitempty"`
	// RejectedPhrases is Rejected in catalogue form, index for index.
	RejectedPhrases []model.Phrase `json:"rejected_phrases,omitempty"`
}

// FirstBad returns the earliest event that could have started the incident.
func FirstBad(events []model.SignalEvent, opts FirstBadOptions) (FirstBadResult, bool) {
	opts = opts.withDefaults()

	candidates := make([]model.SignalEvent, 0, len(events))
	for _, e := range events {
		if qualifies(e, opts.MinSeverity) {
			candidates = append(candidates, e)
		}
	}
	if len(candidates) == 0 {
		return FirstBadResult{}, false
	}

	// Earliest first; among simultaneous events the deeper dependency first,
	// because that is the direction causation runs in a request tree.
	reach := callReach(opts.Topology)
	depth := dependencyDepth(opts.Topology)
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if gap := a.Timestamp.Sub(b.Timestamp).Abs(); gap > opts.TieWindow {
			return a.Timestamp.Before(b.Timestamp)
		}
		if da, db := depth[a.Component()], depth[b.Component()]; da != db {
			return da > db
		}
		return a.Timestamp.Before(b.Timestamp)
	})

	var rejected []string
	var phrases []model.Phrase
	for i, c := range candidates {
		if downstream, of, ok := callsALaterCandidate(c, candidates[i+1:], reach, opts.TieWindow); ok {
			rejected = append(rejected, fmt.Sprintf(
				"%s at %s was not first: %s calls %s, so its failure is downstream of %s",
				c.Subject(), c.Timestamp.UTC().Format("15:04:05"), downstream, of, of))
			phrases = append(phrases, *model.Say("say.firstBad.rejected", "subject", c.Subject(), "at", c.Timestamp,
				"caller", downstream, "callee", of))
			continue
		}
		chosen := c
		chosen.FirstBad = true
		reason, phrase := firstBadReason(chosen, opts)
		return FirstBadResult{Event: chosen, Reason: reason, ReasonPhrase: phrase, Rejected: rejected, RejectedPhrases: phrases}, true
	}

	// Every candidate calls another one, which means the graph has a cycle or
	// the window caught only one side of it. The earliest still beats nothing,
	// and the rejections explain the doubt.
	chosen := candidates[0]
	chosen.FirstBad = true
	return FirstBadResult{
		Event: chosen,
		Reason: fmt.Sprintf(
			"%s at %s is the earliest qualifying event; the dependency graph could not order the candidates",
			chosen.Subject(), chosen.Timestamp.UTC().Format("15:04:05")),
		ReasonPhrase: model.Say("say.firstBad.unordered", "subject", chosen.Subject(), "event", EventTerm(chosen.Type),
			"at", chosen.Timestamp),
		Rejected: rejected, RejectedPhrases: phrases,
	}, true
}

// MarkFirstBad returns the events with the chosen one flagged, leaving the
// order alone. The console draws the timeline in the order it was given.
func MarkFirstBad(events []model.SignalEvent, opts FirstBadOptions) []model.SignalEvent {
	result, ok := FirstBad(events, opts)
	if !ok {
		return events
	}
	out := make([]model.SignalEvent, len(events))
	copy(out, events)
	for i := range out {
		out[i].FirstBad = out[i].ID == result.Event.ID
	}
	return out
}

// qualifies is the confirmation filter: an anomaly has to have been
// corroborated, and a failure event counts on its own because an error is not
// a statistical judgement.
func qualifies(e model.SignalEvent, min model.AnomalySeverity) bool {
	if e.Type.IsFailure() {
		return true
	}
	if e.Type == model.EventDeployment {
		// A deploy is a cause, not a symptom. It belongs on the timeline and
		// in the deployment-correlation term, but calling it the first *bad*
		// event would mean every deploy is an incident.
		return false
	}
	return e.Severity != "" && e.Severity.AtLeast(min)
}

// callsALaterCandidate reports whether this event's component calls the
// component of an event that follows it — which makes this one the caller, and
// therefore the effect rather than the cause.
func callsALaterCandidate(
	c model.SignalEvent,
	later []model.SignalEvent,
	reach map[string]map[string]struct{},
	tie time.Duration,
) (string, string, bool) {
	from := c.Component()
	for _, other := range later {
		to := other.Component()
		if to == from {
			continue
		}
		// Only events that are genuinely later, or simultaneous: an event ten
		// minutes afterwards is a consequence and must not disqualify its own
		// cause.
		if other.Timestamp.Sub(c.Timestamp) > tie {
			continue
		}
		if _, ok := reach[from][to]; ok {
			return from, to, true
		}
	}
	return "", "", false
}

func firstBadReason(e model.SignalEvent, opts FirstBadOptions) (string, *model.Phrase) {
	when := e.Timestamp.UTC().Format("15:04:05")
	switch {
	case e.Type.IsFailure():
		return fmt.Sprintf("%s at %s is the earliest failure on a component nothing else in this incident depends on it through",
				e.Subject(), when),
			model.Say("say.firstBad.failure", "subject", e.Subject(), "event", EventTerm(e.Type), "at", e.Timestamp)
	default:
		return fmt.Sprintf("%s at %s is the earliest anomaly confirmed at %s or above, and no earlier candidate is a dependency of it",
				e.Subject(), when, opts.MinSeverity),
			model.Say("say.firstBad.anomaly", "subject", e.Subject(), "event", EventTerm(e.Type), "at", e.Timestamp,
				"severity", model.Term("say.severity."+string(opts.MinSeverity)))
	}
}

// EventTerm names an event type in the reader's language.
func EventTerm(t model.EventType) string { return model.Term("say.event." + string(t)) }

// callReach is the transitive closure of "calls": reach[a][b] means a request
// entering a can end up in b.
//
// It is computed once per search rather than per comparison because an
// incident with fifty events over a hundred-service topology would otherwise
// walk the graph a few thousand times.
func callReach(topology model.Topology) map[string]map[string]struct{} {
	direct := map[string][]string{}
	for _, edge := range topology.Edges {
		direct[edge.Client] = append(direct[edge.Client], edge.Server)
	}

	reach := make(map[string]map[string]struct{}, len(direct))
	for start := range direct {
		seen := map[string]struct{}{}
		queue := append([]string(nil), direct[start]...)
		for len(queue) > 0 {
			node := queue[0]
			queue = queue[1:]
			if _, done := seen[node]; done {
				continue
			}
			seen[node] = struct{}{}
			queue = append(queue, direct[node]...)
		}
		reach[start] = seen
	}
	return reach
}

// dependencyDepth is how far down the call graph a component sits: an entry
// point is 0 and a database three calls in is 3.
//
// It is the tie-break when two events share a bucket. Cycles are bounded by
// the visit set rather than rejected: a retry loop between two services is a
// real topology and refusing to rank it would leave the tie unbroken.
func dependencyDepth(topology model.Topology) map[string]int {
	direct := map[string][]string{}
	indegree := map[string]int{}
	nodes := map[string]struct{}{}
	for _, edge := range topology.Edges {
		direct[edge.Client] = append(direct[edge.Client], edge.Server)
		indegree[edge.Server]++
		nodes[edge.Client] = struct{}{}
		nodes[edge.Server] = struct{}{}
	}
	for _, node := range topology.Nodes {
		nodes[node.Name] = struct{}{}
	}

	depth := make(map[string]int, len(nodes))
	for name := range nodes {
		depth[name] = 0
	}

	// A breadth-first relaxation from every entry point. Each node is only
	// re-queued when its depth actually grows, which terminates even with a
	// cycle because the depth is bounded by the node count.
	queue := make([]string, 0, len(nodes))
	for name := range nodes {
		if indegree[name] == 0 {
			queue = append(queue, name)
		}
	}
	if len(queue) == 0 {
		// Every node has a caller: the window caught a cycle and nothing else.
		// Start everywhere; the relaxation still orders callees below callers.
		for name := range nodes {
			queue = append(queue, name)
		}
	}
	sort.Strings(queue)

	limit := len(nodes) * len(nodes)
	for steps := 0; len(queue) > 0 && steps < limit; steps++ {
		node := queue[0]
		queue = queue[1:]
		for _, next := range direct[node] {
			if depth[next] < depth[node]+1 {
				depth[next] = depth[node] + 1
				queue = append(queue, next)
			}
		}
	}
	return depth
}
