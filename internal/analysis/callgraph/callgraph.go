// Package callgraph turns one trace into the tree a classic APM calls a
// transaction snapshot: every call with the time it took and the time that
// was its own, repeated calls folded into one row, and the path to the
// heaviest work marked.
//
// The waterfall answers "when"; this answers "where did the time go". A server
// span of 1.8 s whose database and HTTP calls add up to 0.3 s has 1.5 s of its
// own — the business code — and that number is the one the waterfall makes
// the reader work out. Self time is what the tree is built around.
//
// Profiler-made spans (Java's inferred spans, `is_inferred=true`) are ordinary
// spans to this package, with two differences: they are marked, because their
// timing is a sample and not a measurement, and an inferred span may adopt a
// span that was sent before the profiler knew its parent — it says so with a
// link, which is the only way HELIOS stores that relationship.
//
// Pure: no I/O, so it is tested with tables and reused for a page of traces.
package callgraph

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/helios-io/helios/internal/model"
)

// DefaultMaxNodes bounds the tree. Past it the smallest branches fold into
// one row each: a browser drawing ten thousand rows is a browser nobody can
// use, and the folded rows are by construction the ones that did not matter.
const DefaultMaxNodes = 2000

// InferredAttribute marks a span the profiler made rather than the code.
const InferredAttribute = "is_inferred"

// Options tunes Build.
type Options struct {
	// MaxNodes is the tree's size after folding; zero is DefaultMaxNodes.
	MaxNodes int
}

// Node is one row of the tree: one span, or several identical sibling calls.
type Node struct {
	// SpanID is the span the row opens: the slowest member of a folded row.
	SpanID   string `json:"span_id,omitempty"`
	Name     string `json:"name"`
	Service  string `json:"service"`
	Kind     string `json:"kind"`
	Inferred bool   `json:"inferred,omitempty"`
	// Detached is a span whose parent is not in the trace: the sampler cut
	// it, or it has not arrived yet. It is a root it was not meant to be.
	Detached bool `json:"detached,omitempty"`
	Error    bool `json:"error,omitempty"`
	// StartNS is the offset from the start of the trace.
	StartNS int64  `json:"start_ns"`
	TotalNS uint64 `json:"total_ns"`
	SelfNS  uint64 `json:"self_ns"`
	// WallNS is the trace time the row's own time covered: SelfNS with the
	// overlap between its calls counted once. Seven calls that ran at once for
	// 10 ms have 70 ms of self time and 10 ms of wall time.
	WallNS uint64 `json:"wall_ns"`
	// Share is WallNS over the trace's duration, so it never passes 1: the
	// part of the request the row held up, not the sum of parallel calls.
	Share float64 `json:"share"`
	// Count is how many sibling calls the row stands for.
	Count   int    `json:"count"`
	Code    string `json:"code,omitempty"`
	HotPath bool   `json:"hot_path,omitempty"`
	// Other, when set, makes this a fold: the row stands for that many
	// smaller nodes, and its SelfNS is all the time inside them.
	Other    int     `json:"other,omitempty"`
	Children []*Node `json:"children,omitempty"`

	weight uint64
}

// Heavy is one of the calls with the most time of their own.
type Heavy struct {
	SpanID   string  `json:"span_id"`
	Name     string  `json:"name"`
	Service  string  `json:"service"`
	Kind     string  `json:"kind"`
	Inferred bool    `json:"inferred,omitempty"`
	Count    int     `json:"count"`
	SelfNS   uint64  `json:"self_ns"`
	WallNS   uint64  `json:"wall_ns"`
	Share    float64 `json:"share"`
}

// Unexplained is a service's time in its own entry spans that no child span
// accounts for: the business code, as far as the instrumentation can tell.
type Unexplained struct {
	Service string  `json:"service"`
	SpanID  string  `json:"span_id"`
	SelfNS  uint64  `json:"self_ns"`
	Share   float64 `json:"share"`
}

// Graph is a trace as a call tree.
type Graph struct {
	DurationNS uint64 `json:"duration_ns"`
	Spans      int    `json:"spans"`
	Nodes      int    `json:"nodes"`
	// Folded is how many nodes were folded away to stay under MaxNodes.
	Folded int `json:"folded"`
	// Inferred says the trace has profiler-made spans in it.
	Inferred    bool          `json:"inferred"`
	Roots       []*Node       `json:"roots"`
	Heaviest    []Heavy       `json:"heaviest"`
	Unexplained []Unexplained `json:"unexplained"`
}

const heaviestShown = 5

// raw is a span while the tree is being built.
type raw struct {
	span     *model.TraceSpan
	inferred bool
	start    int64 // ns from trace start
	end      int64
	self     uint64
	detached bool
	parent   *raw
	children []*raw
}

// Build makes the call tree of one trace's spans.
func Build(spans []model.TraceSpan, opts Options) Graph {
	maxNodes := opts.MaxNodes
	if maxNodes <= 0 {
		maxNodes = DefaultMaxNodes
	}
	g := Graph{Spans: len(spans), Roots: []*Node{}, Heaviest: []Heavy{}, Unexplained: []Unexplained{}}
	if len(spans) == 0 {
		return g
	}

	origin := spans[0].Start
	for i := range spans {
		if spans[i].Start.Before(origin) {
			origin = spans[i].Start
		}
	}
	var last int64
	nodes := make([]*raw, len(spans))
	byID := make(map[model.SpanID]*raw, len(spans))
	for i := range spans {
		s := &spans[i]
		start := int64(s.Start.Sub(origin))
		n := &raw{span: s, inferred: s.Attributes[InferredAttribute] == "true", start: start, end: start + int64(s.DurationNS)}
		last = max(last, n.end)
		nodes[i] = n
		byID[s.SpanID] = n
		g.Inferred = g.Inferred || n.inferred
	}
	g.DurationNS = uint64(last)

	for _, n := range nodes {
		if p, ok := byID[n.span.ParentSpanID]; ok && p != n {
			n.parent = p
		}
	}
	adopt(nodes, byID)

	var roots []*raw
	for _, n := range nodes {
		if n.parent == nil {
			n.detached = !n.span.ParentSpanID.IsZero()
			roots = append(roots, n)
		} else {
			n.parent.children = append(n.parent.children, n)
		}
	}
	for _, n := range nodes {
		n.self = selfTime(n)
	}

	g.Unexplained = unexplained(nodes, g.DurationNS)

	g.Roots = collapse(roots, g.DurationNS)
	for _, root := range g.Roots {
		weigh(root)
	}
	markHotPath(g.Roots)
	g.Folded = fold(g.Roots, maxNodes)
	g.Nodes = count(g.Roots)
	g.Heaviest = heaviest(g.Roots)
	return g
}

// adopt applies the inferred-span rule: a link from an inferred span to a
// span of this trace makes that span its child. A link that would put a span
// under its own descendant is ignored rather than allowed to make a cycle.
func adopt(nodes []*raw, byID map[model.SpanID]*raw) {
	for _, n := range nodes {
		if !n.inferred {
			continue
		}
		for _, link := range n.span.Links {
			child, ok := byID[link.SpanID]
			if !ok || child == n || isAncestor(child, n) {
				continue
			}
			child.parent = n
		}
	}
}

// isAncestor reports whether a is above n.
func isAncestor(a, n *raw) bool {
	for p := n.parent; p != nil; p = p.parent {
		if p == a {
			return true
		}
	}
	return false
}

// selfTime is a span's duration less the union of its children's intervals,
// each cut to the span's own: parallel children are not subtracted twice, and
// an async child that outlived its parent is charged only for the part the
// parent waited through.
func selfTime(n *raw) uint64 {
	var total int64
	for _, iv := range selfIntervals(n) {
		total += iv[1] - iv[0]
	}
	return uint64(total)
}

// selfIntervals is where in the trace a span was on its own: its extent minus
// the union of its children's, as offsets from the trace's start.
func selfIntervals(n *raw) [][2]int64 {
	if len(n.children) == 0 {
		if n.end > n.start {
			return [][2]int64{{n.start, n.end}}
		}
		return nil
	}
	intervals := make([][2]int64, 0, len(n.children))
	for _, c := range n.children {
		from, to := max(c.start, n.start), min(c.end, n.end)
		if to > from {
			intervals = append(intervals, [2]int64{from, to})
		}
	}
	slices.SortFunc(intervals, func(a, b [2]int64) int { return cmp.Compare(a[0], b[0]) })
	var gaps [][2]int64
	reach := n.start
	for _, iv := range intervals {
		if iv[0] > reach {
			gaps = append(gaps, [2]int64{reach, iv[0]})
		}
		reach = max(reach, iv[1])
	}
	if n.end > reach {
		gaps = append(gaps, [2]int64{reach, n.end})
	}
	return gaps
}

// unionLength is how much of the trace a set of intervals covers, overlap
// counted once.
func unionLength(intervals [][2]int64) uint64 {
	slices.SortFunc(intervals, func(a, b [2]int64) int { return cmp.Compare(a[0], b[0]) })
	var total int64
	reach := int64(math.MinInt64)
	for _, iv := range intervals {
		from := max(iv[0], reach)
		if iv[1] > from {
			total += iv[1] - from
			reach = iv[1]
		}
	}
	return uint64(total)
}

type siblingKey struct {
	service, name, kind string
	inferred            bool
}

// collapse makes rows of sibling spans: every call with the same service,
// name and kind under one parent is one row, at the place of the first. Not
// only consecutive ones — an N+1 loop interleaves its SELECT with the call
// beside it, and two rows of forty-eight are what the reader needs to see.
func collapse(siblings []*raw, traceNS uint64) []*Node {
	slices.SortStableFunc(siblings, func(a, b *raw) int { return cmp.Compare(a.start, b.start) })
	groups := make(map[siblingKey][]*raw, len(siblings))
	order := make([]siblingKey, 0, len(siblings))
	for _, s := range siblings {
		key := siblingKey{s.span.Service, s.span.Operation, s.span.Kind, s.inferred}
		if _, seen := groups[key]; !seen {
			order = append(order, key)
		}
		groups[key] = append(groups[key], s)
	}

	rows := make([]*Node, 0, len(order))
	for _, key := range order {
		members := groups[key]
		slowest := members[0]
		row := &Node{
			Name: key.name, Service: key.service, Kind: key.kind, Inferred: key.inferred,
			StartNS: members[0].start, Count: len(members),
		}
		var children []*raw
		var own [][2]int64
		for _, m := range members {
			row.TotalNS += uint64(m.end - m.start)
			row.SelfNS += m.self
			own = append(own, selfIntervals(m)...)
			row.Error = row.Error || m.span.Status == "error"
			if m.end-m.start > slowest.end-slowest.start {
				slowest = m
			}
			children = append(children, m.children...)
		}
		row.SpanID = slowest.span.SpanID.String()
		row.Detached = slowest.detached
		row.Code = codeOf(slowest.span.Attributes)
		row.WallNS = unionLength(own)
		row.Share = share(row.WallNS, traceNS)
		row.Children = collapse(children, traceNS)
		rows = append(rows, row)
	}
	return rows
}

// weigh is a node's time with everything under it: its own and its
// descendants' self time. It is what the hot path and the fold rank by.
func weigh(n *Node) uint64 {
	n.weight = n.SelfNS
	for _, c := range n.Children {
		n.weight += weigh(c)
	}
	return n.weight
}

// markHotPath walks from the heaviest root to a leaf, each step into the
// heaviest child. That path ends at the largest self time a reader can reach
// by always opening the biggest thing, which is how a person reads the tree.
func markHotPath(roots []*Node) {
	level := roots
	for len(level) > 0 {
		heaviest := level[0]
		for _, n := range level[1:] {
			if n.weight > heaviest.weight {
				heaviest = n
			}
		}
		heaviest.HotPath = true
		level = heaviest.Children
	}
}

// fold keeps the maxNodes heaviest nodes and replaces each parent's other
// children with one row. A node's weight includes its descendants', so a kept
// node's ancestors are kept too and the tree stays connected.
func fold(roots []*Node, maxNodes int) int {
	total := count(roots)
	if total <= maxNodes {
		return 0
	}
	weights := make([]uint64, 0, total)
	var collect func([]*Node)
	collect = func(level []*Node) {
		for _, n := range level {
			weights = append(weights, n.weight)
			collect(n.Children)
		}
	}
	collect(roots)
	slices.SortFunc(weights, func(a, b uint64) int { return cmp.Compare(b, a) })
	cutoff := weights[maxNodes-1]

	folded := 0
	var prune func(*Node)
	prune = func(n *Node) {
		kept := n.Children[:0:0]
		var other *Node
		for _, c := range n.Children {
			if c.weight >= cutoff || c.HotPath {
				prune(c)
				kept = append(kept, c)
				continue
			}
			if other == nil {
				other = &Node{Service: n.Service, Kind: "other", StartNS: c.StartNS}
			}
			size := count([]*Node{c})
			other.Other += size
			other.Count += size
			other.TotalNS += c.TotalNS
			other.SelfNS += c.weight
			other.weight += c.weight
			folded += size
		}
		if other != nil {
			kept = append(kept, other)
		}
		n.Children = kept
	}
	for _, root := range roots {
		prune(root)
	}
	return folded
}

func count(level []*Node) int {
	n := 0
	for _, node := range level {
		n += 1 + count(node.Children)
	}
	return n
}

// heaviest lists the rows with the most self time. Folded rows are left out:
// "other 40 calls" is not a place to go and look.
func heaviest(roots []*Node) []Heavy {
	var all []*Node
	var walk func([]*Node)
	walk = func(level []*Node) {
		for _, n := range level {
			if n.Other == 0 {
				all = append(all, n)
			}
			walk(n.Children)
		}
	}
	walk(roots)
	slices.SortStableFunc(all, func(a, b *Node) int { return cmp.Compare(b.SelfNS, a.SelfNS) })
	out := make([]Heavy, 0, heaviestShown)
	for _, n := range all {
		if len(out) == heaviestShown || n.SelfNS == 0 {
			break
		}
		out = append(out, Heavy{SpanID: n.SpanID, Name: n.Name, Service: n.Service, Kind: n.Kind,
			Inferred: n.Inferred, Count: n.Count, SelfNS: n.SelfNS, WallNS: n.WallNS, Share: n.Share})
	}
	return out
}

// unexplained sums, per service, the self time of its server and consumer
// spans: time between receiving a request and answering it that no child span
// covers. The span id is the entry span with the most of it.
func unexplained(nodes []*raw, traceNS uint64) []Unexplained {
	by := map[string]*Unexplained{}
	worst := map[string]uint64{}
	// Its share is the trace time it covered: two consumers of one service
	// running at once do not hold the trace up twice.
	own := map[string][][2]int64{}
	for _, n := range nodes {
		if n.span.Kind != "server" && n.span.Kind != "consumer" {
			continue
		}
		u := by[n.span.Service]
		if u == nil {
			u = &Unexplained{Service: n.span.Service}
			by[n.span.Service] = u
		}
		u.SelfNS += n.self
		own[n.span.Service] = append(own[n.span.Service], selfIntervals(n)...)
		if n.self >= worst[n.span.Service] {
			worst[n.span.Service] = n.self
			u.SpanID = n.span.SpanID.String()
		}
	}
	out := make([]Unexplained, 0, len(by))
	for _, u := range by {
		if u.SelfNS == 0 {
			continue
		}
		u.Share = share(unionLength(own[u.Service]), traceNS)
		out = append(out, *u)
	}
	slices.SortFunc(out, func(a, b Unexplained) int {
		return cmp.Or(cmp.Compare(b.SelfNS, a.SelfNS), cmp.Compare(a.Service, b.Service))
	})
	return out
}

func share(part, whole uint64) float64 {
	if whole == 0 {
		return 0
	}
	return float64(part) / float64(whole)
}

// codeOf is where a span's code is, from OpenTelemetry's code.* attributes in
// their old and new names, or the first frame of code.stacktrace. An inferred
// span without them is named Class#method already, which says as much.
func codeOf(attributes map[string]string) string {
	pick := func(keys ...string) string {
		for _, key := range keys {
			if v := attributes[key]; v != "" {
				return v
			}
		}
		return ""
	}
	function := pick("code.function.name", "code.function")
	if namespace := attributes["code.namespace"]; namespace != "" && function != "" && !strings.Contains(function, ".") {
		function = namespace + "." + function
	}
	if file := pick("code.file.path", "code.filepath"); file != "" {
		if line := pick("code.line.number", "code.lineno"); line != "" {
			file += ":" + line
		}
		if function != "" {
			return function + " (" + file + ")"
		}
		return file
	}
	if function != "" {
		return function
	}
	if stack := attributes["code.stacktrace"]; stack != "" {
		first, _, _ := strings.Cut(strings.TrimSpace(stack), "\n")
		return strings.TrimSpace(first)
	}
	return ""
}
