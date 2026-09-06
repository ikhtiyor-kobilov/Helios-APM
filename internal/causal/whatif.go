package causal

import (
	"fmt"
	"sort"

	"github.com/helios-io/helios/internal/model"
)

// "What will this cause" and "what if this fails" are the same traversal run
// in the opposite direction from everything else here.
//
// Root cause analysis walks *down* the call graph from a symptom to the thing
// that broke. Impact analysis walks *up* from a component to everything that
// would notice. Both are over the topology telemetry observed; nothing in this
// file knows the name of a single service.
//
// It is a dry run and nothing else. Nothing is killed, nothing is throttled,
// and there is no adapter that could. A chaos adapter is a deliberate
// non-goal: an observability platform that can take production down is a much
// more interesting target than one that cannot.

// Simulation modes. They differ only in how the impact is described — the
// traversal is the same, because a dependency that is slow and one that is
// gone reach exactly the same callers.
const (
	ModeFail        = "fail"
	ModeSlow        = "slow"
	ModeDropTraffic = "drop_traffic"
	ModeTimeout     = "timeout"
)

var simulationModes = map[string]string{
	ModeFail:        "stops answering",
	ModeSlow:        "answers slowly",
	ModeDropTraffic: "loses its traffic",
	ModeTimeout:     "times out its callers",
}

// SimulateOptions is the question.
type SimulateOptions struct {
	Topology model.Topology
	// Target is the component to fail. It is matched against the observed
	// topology rather than a configured list, so a service that appeared five
	// minutes ago can be simulated.
	Target string
	Mode   string
	// Endpoints maps a service to the endpoints it serves, so the answer can
	// count them. Optional.
	Endpoints map[string][]string
	// Tiers is the registry's criticality per service, for the risk grade.
	// Optional; an unknown tier contributes nothing rather than a guess.
	Tiers map[string]int
	// MaxHops bounds the walk. Beyond three hops in a hundred-service estate
	// the answer is "everything", which is true and useless.
	MaxHops int
}

const defaultSimulationHops = 3

// reached is how far up the graph a caller sits and how much traffic the edge
// into it was carrying, which is how "directly affected" is ranked.
type reached struct {
	hops  int
	calls float64
}

// Simulate reports what would notice if a component stopped working.
func Simulate(opts SimulateOptions) model.Simulation {
	if opts.Mode == "" {
		opts.Mode = ModeFail
	}
	if opts.MaxHops <= 0 {
		opts.MaxHops = defaultSimulationHops
	}

	sim := model.Simulation{
		Target: opts.Target,
		Mode:   opts.Mode,
		DryRun: true,
	}
	if _, known := simulationModes[opts.Mode]; !known {
		sim.Notes = append(sim.Notes,
			fmt.Sprintf("%q is not a known mode; it was treated as a total failure", opts.Mode))
		sim.Mode = ModeFail
	}

	// Callers, not callees: the blast travels up the graph.
	callers := map[string][]model.TopologyEdge{}
	seenNode := map[string]bool{}
	for _, edge := range opts.Topology.Edges {
		callers[edge.Server] = append(callers[edge.Server], edge)
		seenNode[edge.Client], seenNode[edge.Server] = true, true
	}
	for _, node := range opts.Topology.Nodes {
		seenNode[node.Name] = true
	}
	if !seenNode[opts.Target] {
		sim.Notes = append(sim.Notes,
			fmt.Sprintf("%s was not observed in this window, so nothing is known to call it", opts.Target))
		sim.Risk = model.SeverityNone
		sim.Summary = fmt.Sprintf("%s is not in the observed topology", opts.Target)
		return sim
	}

	// Breadth-first up the call graph, remembering the shortest distance and
	// the busiest edge into each caller.
	found := map[string]reached{}
	frontier := []string{opts.Target}
	visited := map[string]bool{opts.Target: true}

	for hop := 1; hop <= opts.MaxHops && len(frontier) > 0; hop++ {
		next := make([]string, 0, len(frontier))
		for _, node := range frontier {
			for _, edge := range callers[node] {
				if visited[edge.Client] {
					continue
				}
				visited[edge.Client] = true
				found[edge.Client] = reached{hops: hop, calls: edge.CallsPerSec}
				next = append(next, edge.Client)
			}
		}
		frontier = next
	}

	endpoints := map[string]struct{}{}
	for service, r := range found {
		node := model.ImpactNode{
			Service:     service,
			Hops:        r.hops,
			CallsPerSec: r.calls,
			Endpoints:   opts.Endpoints[service],
		}
		for _, endpoint := range node.Endpoints {
			endpoints[service+" "+endpoint] = struct{}{}
		}
		if r.hops == 1 {
			sim.DirectlyAffected = append(sim.DirectlyAffected, node)
		} else {
			sim.IndirectlyAffected = append(sim.IndirectlyAffected, node)
		}
	}
	sortImpact(sim.DirectlyAffected)
	sortImpact(sim.IndirectlyAffected)
	sim.AffectedEndpoints = len(endpoints)

	sim.Risk = simulationRisk(len(sim.DirectlyAffected)+len(sim.IndirectlyAffected), found, opts.Tiers)
	if len(found) == 0 {
		sim.Notes = append(sim.Notes, "nothing was observed calling it in this window")
	}
	sim.Summary = fmt.Sprintf("if %s %s: %s directly affected, %s further out, %s",
		opts.Target, simulationModes[sim.Mode],
		plural(len(sim.DirectlyAffected), "service", "services"),
		plural(len(sim.IndirectlyAffected), "service", "services"),
		plural(sim.AffectedEndpoints, "endpoint", "endpoints"))
	return sim
}

func sortImpact(nodes []model.ImpactNode) {
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].Hops != nodes[j].Hops {
			return nodes[i].Hops < nodes[j].Hops
		}
		// The busier caller first: it is where the impact actually lands.
		if nodes[i].CallsPerSec != nodes[j].CallsPerSec {
			return nodes[i].CallsPerSec > nodes[j].CallsPerSec
		}
		return nodes[i].Service < nodes[j].Service
	})
}

// simulationRisk grades the answer on how far it spreads and how critical what
// it reaches is.
func simulationRisk(total int, found map[string]reached, tiers map[string]int) model.AnomalySeverity {
	if total == 0 {
		return model.SeverityNone
	}
	// The most critical thing reached, where the registry knows.
	best := -1
	for service := range found {
		if tier, ok := tiers[service]; ok && (best < 0 || tier < best) {
			best = tier
		}
	}
	switch {
	case best == 0, total >= 8:
		return model.SeverityCritical
	case best == 1, total >= 4:
		return model.SeverityHigh
	case total >= 2:
		return model.SeverityMedium
	default:
		return model.SeverityLow
	}
}
