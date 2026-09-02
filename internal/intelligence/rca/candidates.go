package rca

import "github.com/helios-io/helios/internal/model"

// candidate is one thing that could have caused the symptom: a service that
// reports spans of its own, or a call to something that does not.
type candidate struct {
	kind    string
	service string

	client     string
	server     string
	connection string

	hops int
}

func (c candidate) subject() string {
	if c.kind == model.CauseCall {
		return c.client + " -> " + c.server
	}
	return c.service
}

// services are the names a change event could be logged against for this
// candidate. A call has two ends, and a deploy on either can change what the
// call costs.
func (c candidate) services() []string {
	if c.kind == model.CauseCall {
		return []string{c.server, c.client}
	}
	return []string{c.service}
}

func servicesOf(candidates []candidate) []string {
	out := make([]string, 0, len(candidates))
	for _, c := range candidates {
		out = append(out, c.services()...)
	}
	return out
}

// downstream walks the service graph away from the symptom, breadth first, and
// returns everything within maxHops.
//
// Only the downstream direction is followed. A caller cannot be the cause of
// its callee being slow — it is the one waiting — and including upstreams
// would fill the ranking with services whose latency rose precisely because
// the symptom's did.
//
// A node that reports no spans of its own — a database, a cache, a broker —
// cannot be measured directly, so it enters the candidate set as the call that
// reaches it. That is the only evidence of it there is.
func downstream(topology model.Topology, from string, maxHops int) []candidate {
	kinds := make(map[string]string, len(topology.Nodes))
	for _, n := range topology.Nodes {
		kinds[n.Name] = n.Kind
	}

	outgoing := make(map[string][]model.TopologyEdge, len(topology.Nodes))
	for _, e := range topology.Edges {
		outgoing[e.Client] = append(outgoing[e.Client], e)
	}

	var (
		candidates []candidate
		seenNode   = map[string]bool{from: true}
		seenEdge   = map[string]bool{}
		frontier   = []string{from}
	)
	for hop := 1; hop <= maxHops && len(frontier) > 0; hop++ {
		var next []string
		for _, client := range frontier {
			for _, e := range outgoing[client] {
				if kinds[e.Server] != model.NodeService {
					key := e.Client + "\x00" + e.Server + "\x00" + e.ConnectionType
					if seenEdge[key] {
						continue
					}
					seenEdge[key] = true
					candidates = append(candidates, candidate{
						kind:       model.CauseCall,
						client:     e.Client,
						server:     e.Server,
						connection: e.ConnectionType,
						hops:       hop,
					})
					continue
				}
				if seenNode[e.Server] {
					continue
				}
				seenNode[e.Server] = true
				candidates = append(candidates, candidate{
					kind:    model.CauseService,
					service: e.Server,
					hops:    hop,
				})
				next = append(next, e.Server)
			}
		}
		frontier = next
	}
	return candidates
}
