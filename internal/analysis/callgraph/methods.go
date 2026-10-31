package callgraph

import (
	"cmp"
	"slices"
)

// MaxMethods bounds the slow-methods list. It is ranked by total self time,
// and the twentieth method is already a small part of it.
const MaxMethods = 20

// Sample is one trace's graph, for Methods.
type Sample struct {
	TraceID string
	Graph   Graph
}

// Method is one piece of code across a set of slow traces: how often it was
// in them and how much of their time was its own.
type Method struct {
	Service  string `json:"service"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Inferred bool   `json:"inferred,omitempty"`
	Code     string `json:"code,omitempty"`
	// Traces is how many of the sample it was in, and TraceShare that over
	// the sample's size.
	Traces     int     `json:"traces"`
	TraceShare float64 `json:"trace_share"`
	// AvgSelfNS is its self time per trace it was in; SelfShare is its self
	// time over the sample's total duration.
	AvgSelfNS uint64  `json:"avg_self_ns"`
	SelfShare float64 `json:"self_share"`
	// WorstTrace and WorstSpan are where it had the most time of its own:
	// the trace to open to see it at its worst.
	WorstTrace string `json:"worst_trace_id"`
	WorstSpan  string `json:"worst_span_id"`
}

// Methods gathers the code-level rows of a sample of traces: inferred spans
// and internal spans, the ones that are code rather than a call to something
// else. A database statement and an outbound HTTP call have pages of their
// own; this is the list that has none.
func Methods(samples []Sample) []Method {
	type acc struct {
		Method
		total uint64
		worst uint64
	}
	by := map[siblingKey]*acc{}
	var sampleNS uint64

	for _, s := range samples {
		sampleNS += s.Graph.DurationNS
		inTrace := map[siblingKey]uint64{}
		spanOf := map[siblingKey]string{}
		codeOf := map[siblingKey]string{}
		var walk func([]*Node)
		walk = func(level []*Node) {
			for _, n := range level {
				if n.Other == 0 && (n.Inferred || n.Kind == "internal") {
					key := siblingKey{n.Service, n.Name, n.Kind, n.Inferred}
					inTrace[key] += n.SelfNS
					if _, ok := spanOf[key]; !ok || n.SelfNS > 0 {
						spanOf[key], codeOf[key] = n.SpanID, n.Code
					}
				}
				walk(n.Children)
			}
		}
		walk(s.Graph.Roots)

		for key, self := range inTrace {
			a := by[key]
			if a == nil {
				a = &acc{Method: Method{Service: key.service, Name: key.name, Kind: key.kind, Inferred: key.inferred}}
				by[key] = a
			}
			a.Traces++
			a.total += self
			if self >= a.worst {
				a.worst = self
				a.WorstTrace, a.WorstSpan, a.Code = s.TraceID, spanOf[key], codeOf[key]
			}
		}
	}

	out := make([]Method, 0, len(by))
	for _, a := range by {
		if a.total == 0 {
			continue
		}
		a.AvgSelfNS = a.total / uint64(a.Traces)
		a.TraceShare = share(uint64(a.Traces), uint64(len(samples)))
		a.SelfShare = share(a.total, sampleNS)
		out = append(out, a.Method)
	}
	slices.SortFunc(out, func(a, b Method) int {
		return cmp.Or(cmp.Compare(b.SelfShare, a.SelfShare), cmp.Compare(a.Name, b.Name))
	})
	if len(out) > MaxMethods {
		out = out[:MaxMethods]
	}
	return out
}
