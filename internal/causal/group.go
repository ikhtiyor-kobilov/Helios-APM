package causal

import (
	"fmt"
	"sort"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Incident grouping.
//
// Phase 15 opens one incident per alert fingerprint, which is right for an
// alert and wrong for a cascade: eleven alerts firing off one saturated pool
// produce eleven incidents, and the story of the outage is then spread across
// all of them with the cause in none.
//
// Grouping merges events into clusters *before* incidents are opened. The rule
// is that two events join when at least two independent criteria agree.
// Two rather than one is the whole design: temporal proximity alone merges
// every unrelated problem that happens during a busy afternoon, and a shared
// service alone merges a month of unrelated bugs in the same codebase.

// Grouping criteria, as they appear in a cluster's reasons.
const (
	CriterionTemporal    = "temporal proximity"
	CriterionTrace       = "the same trace"
	CriterionDependency  = "the same dependency"
	CriterionTopology    = "an observed call between them"
	CriterionFingerprint = "the same error fingerprint"
	CriterionDeployment  = "the same deployment"
	CriterionComponent   = "the same component"
)

// GroupOptions configures clustering.
type GroupOptions struct {
	Topology model.Topology
	// Window is how close in time two events must be for temporal proximity to
	// count. Five minutes is long enough to cover a slow cascade and short
	// enough that the morning's two unrelated blips stay apart.
	Window time.Duration
	// MinCriteria is how many criteria must agree. Two by default; one would
	// merge everything that happened at once, and three would split a cascade
	// whose middle is uninstrumented.
	MinCriteria int
}

const (
	defaultGroupWindow = 5 * time.Minute
	defaultMinCriteria = 2
)

func (o GroupOptions) withDefaults() GroupOptions {
	if o.Window <= 0 {
		o.Window = defaultGroupWindow
	}
	if o.MinCriteria <= 0 {
		o.MinCriteria = defaultMinCriteria
	}
	return o
}

// Cluster is the set of events that become one incident.
type Cluster struct {
	Events     []model.SignalEvent `json:"events"`
	Components []string            `json:"components"`
	Start      time.Time           `json:"start"`
	End        time.Time           `json:"end"`
	// Reasons are the criteria that merged it, in the order they first
	// applied. They are carried because "why are these one incident" is the
	// first question asked of any grouping that gets it wrong.
	Reasons []string `json:"reasons"`
}

// GroupEvents clusters events into incidents.
func GroupEvents(events []model.SignalEvent, opts GroupOptions) []Cluster {
	opts = opts.withDefaults()

	ordered := make([]model.SignalEvent, 0, len(events))
	for _, e := range events {
		// Context does not merge anything: a request event exists for every
		// service in the window, and letting it vote would join the estate.
		if e.Type == model.EventRequest || e.Type == model.EventSpan {
			continue
		}
		ordered = append(ordered, e)
	}
	if len(ordered) == 0 {
		return nil
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if !ordered[i].Timestamp.Equal(ordered[j].Timestamp) {
			return ordered[i].Timestamp.Before(ordered[j].Timestamp)
		}
		return ordered[i].ID < ordered[j].ID
	})

	parent := make([]int, len(ordered))
	for i := range parent {
		parent[i] = i
	}
	reasons := map[int][]string{}

	for i := 0; i < len(ordered); i++ {
		for j := i + 1; j < len(ordered); j++ {
			// Sorted by time, so once the gap is too wide for temporal
			// proximity every later event is too far as well — and without
			// proximity two criteria can no longer be reached, because every
			// other criterion needs it as its partner.
			if ordered[j].Timestamp.Sub(ordered[i].Timestamp) > opts.Window {
				break
			}
			matched := criteriaFor(ordered[i], ordered[j], opts)
			if len(matched) < opts.MinCriteria {
				continue
			}
			root := union(parent, i, j)
			reasons[root] = mergeReasons(reasons[root], matched)
		}
	}

	members := map[int][]model.SignalEvent{}
	order := []int{}
	for i := range ordered {
		root := find(parent, i)
		if _, seen := members[root]; !seen {
			order = append(order, root)
		}
		members[root] = append(members[root], ordered[i])
	}

	clusters := make([]Cluster, 0, len(order))
	for _, root := range order {
		clusters = append(clusters, buildCluster(members[root], collectReasons(parent, reasons, root)))
	}
	return clusters
}

// criteriaFor lists the independent reasons two events belong together.
func criteriaFor(a, b model.SignalEvent, opts GroupOptions) []string {
	var matched []string

	if b.Timestamp.Sub(a.Timestamp).Abs() <= opts.Window {
		matched = append(matched, CriterionTemporal)
	}
	if a.TraceID != "" && a.TraceID == b.TraceID {
		matched = append(matched, CriterionTrace)
	}
	if a.Dependency != "" && a.Dependency == b.Dependency {
		matched = append(matched, CriterionDependency)
	}
	if a.Fingerprint != "" && a.Fingerprint == b.Fingerprint {
		matched = append(matched, CriterionFingerprint)
	}
	if a.DeploymentID != 0 && a.DeploymentID == b.DeploymentID {
		matched = append(matched, CriterionDeployment)
	}
	if a.Component() != "" && a.Component() == b.Component() {
		matched = append(matched, CriterionComponent)
	}
	if adjacent(opts.Topology, a.Component(), b.Component()) {
		matched = append(matched, CriterionTopology)
	}
	return matched
}

// adjacent reports whether one component calls the other, either way round.
// Direction does not matter for grouping: two ends of a broken call belong to
// the same incident regardless of which end the engine is looking from.
func adjacent(topology model.Topology, a, b string) bool {
	if a == "" || b == "" || a == b {
		return false
	}
	for _, edge := range topology.Edges {
		if (edge.Client == a && edge.Server == b) || (edge.Client == b && edge.Server == a) {
			return true
		}
	}
	return false
}

func buildCluster(events []model.SignalEvent, reasons []string) Cluster {
	cluster := Cluster{Events: events, Reasons: reasons}
	components := map[string]struct{}{}
	for i, e := range events {
		if i == 0 || e.Timestamp.Before(cluster.Start) {
			cluster.Start = e.Timestamp
		}
		if e.Timestamp.After(cluster.End) {
			cluster.End = e.Timestamp
		}
		if c := e.Component(); c != "" {
			components[c] = struct{}{}
		}
	}
	cluster.Components = namesOf(components)
	return cluster
}

// Describe renders a cluster as the one line an incident list shows.
func (c Cluster) Describe() string {
	switch len(c.Components) {
	case 0:
		return fmt.Sprintf("%d events", len(c.Events))
	case 1:
		return fmt.Sprintf("%s: %s", c.Components[0], plural(len(c.Events), "event", "events"))
	default:
		return fmt.Sprintf("%s and %s: %s", c.Components[0],
			plural(len(c.Components)-1, "other component", "other components"),
			plural(len(c.Events), "event", "events"))
	}
}

// --- union-find -------------------------------------------------------------
//
// Clustering by pairwise criteria is a connectivity problem, and union-find is
// the shape of it: A joins B and B joins C makes one incident even when A and
// C share nothing directly, which is exactly what a cascade through an
// uninstrumented middle service looks like.

func find(parent []int, i int) int {
	for parent[i] != i {
		parent[i] = parent[parent[i]] // path halving
		i = parent[i]
	}
	return i
}

func union(parent []int, i, j int) int {
	ri, rj := find(parent, i), find(parent, j)
	if ri == rj {
		return ri
	}
	// The lower index wins, so a cluster's root is its earliest event and the
	// output order is chronological without a second sort.
	if rj < ri {
		ri, rj = rj, ri
	}
	parent[rj] = ri
	return ri
}

func mergeReasons(existing, matched []string) []string {
	seen := make(map[string]struct{}, len(existing))
	for _, r := range existing {
		seen[r] = struct{}{}
	}
	for _, r := range matched {
		if _, dup := seen[r]; dup {
			continue
		}
		seen[r] = struct{}{}
		existing = append(existing, r)
	}
	return existing
}

// collectReasons gathers the reasons recorded against every intermediate root
// a cluster absorbed, because a union rewrites the root as it goes.
func collectReasons(parent []int, reasons map[int][]string, root int) []string {
	var out []string
	for node, list := range reasons {
		if find(parent, node) == root {
			out = mergeReasons(out, list)
		}
	}
	sort.Strings(out)
	return out
}
