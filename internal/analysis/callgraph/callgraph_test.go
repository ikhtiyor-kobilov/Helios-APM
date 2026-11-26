package callgraph

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

var t0 = time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)

// span is a test span: id and parent by number, times in milliseconds from t0.
func span(id, parent uint64, name, kind string, startMs, endMs int) model.TraceSpan {
	s := model.TraceSpan{
		SpanID: sid(id), Service: "checkout", Operation: name, Kind: kind,
		Start: t0.Add(time.Duration(startMs) * time.Millisecond), DurationNS: uint64(endMs-startMs) * uint64(time.Millisecond),
		Status: "ok",
	}
	if parent != 0 {
		s.ParentSpanID = sid(parent)
	}
	return s
}

func sid(n uint64) model.SpanID {
	var id model.SpanID
	for i := 7; i >= 0; i-- {
		id[i] = byte(n)
		n >>= 8
	}
	return id
}

func ms(n uint64) uint64 { return n * uint64(time.Millisecond) }

func find(nodes []*Node, name string) *Node {
	for _, n := range nodes {
		if n.Name == name {
			return n
		}
		if found := find(n.Children, name); found != nil {
			return found
		}
	}
	return nil
}

func TestSelfTimeSubtractsTheUnionOfTheChildren(t *testing.T) {
	// Two children that overlap for 20 ms cover 60 ms of the parent, not 80:
	// subtracting each would charge the parent for time it never spent.
	g := Build([]model.TraceSpan{
		span(1, 0, "GET /checkout", "server", 0, 100),
		span(2, 1, "SELECT orders", "client", 10, 50),
		span(3, 1, "GET /stock", "client", 30, 70),
	}, Options{})

	root := g.Roots[0]
	if root.SelfNS != ms(40) {
		t.Errorf("root self = %d ms, want 40", root.SelfNS/ms(1))
	}
	if root.TotalNS != ms(100) || g.DurationNS != ms(100) {
		t.Errorf("total = %d, trace = %d", root.TotalNS, g.DurationNS)
	}
	if got := root.Share; got < 0.399 || got > 0.401 {
		t.Errorf("root share = %v, want 0.4 of the trace", got)
	}
}

func TestAnAsyncChildIsCutAtItsParentsEnd(t *testing.T) {
	// The parent returned at 100 ms and its child ran on to 300: the parent
	// waited for 20 ms of it, not 220.
	g := Build([]model.TraceSpan{
		span(1, 0, "POST /order", "server", 0, 100),
		span(2, 1, "publish", "producer", 80, 300),
	}, Options{})

	if self := g.Roots[0].SelfNS; self != ms(80) {
		t.Errorf("parent self = %d ms, want 80", self/ms(1))
	}
	if child := find(g.Roots, "publish"); child.TotalNS != ms(220) {
		t.Errorf("child total = %d ms, want its own 220", child.TotalNS/ms(1))
	}
}

func TestAChildCoveringItsParentLeavesNoSelfTime(t *testing.T) {
	g := Build([]model.TraceSpan{
		span(1, 0, "GET /a", "server", 0, 100),
		span(2, 1, "GET /b", "client", 0, 100),
	}, Options{})
	if self := g.Roots[0].SelfNS; self != 0 {
		t.Errorf("self = %d, want 0", self)
	}
}

func TestAnInferredSpanAdoptsTheSpanItLinksTo(t *testing.T) {
	// The profiler saw OrderService#load running from 100 to 900 ms, and the
	// SELECT inside it had already been sent as the server span's child. The
	// inferred span says so with a link; the SELECT moves under it.
	inferred := span(3, 1, "OrderService#load", "internal", 100, 900)
	inferred.Attributes = map[string]string{"is_inferred": "true"}
	inferred.Links = []model.Link{{SpanID: sid(2)}}

	g := Build([]model.TraceSpan{
		span(1, 0, "GET /orders", "server", 0, 1000),
		span(2, 1, "SELECT orders", "client", 200, 300),
		inferred,
	}, Options{})

	load := find(g.Roots, "OrderService#load")
	if load == nil || !load.Inferred {
		t.Fatalf("inferred node missing or unmarked: %+v", load)
	}
	if len(load.Children) != 1 || load.Children[0].Name != "SELECT orders" {
		t.Fatalf("the SELECT was not moved under the inferred span: %+v", load.Children)
	}
	if root := g.Roots[0]; root.SelfNS != ms(200) || len(root.Children) != 1 {
		t.Errorf("root self = %d ms with %d children, want 200 ms and one", root.SelfNS/ms(1), len(root.Children))
	}
	if load.SelfNS != ms(700) {
		t.Errorf("inferred self = %d ms, want 700", load.SelfNS/ms(1))
	}
	if !g.Inferred {
		t.Error("the graph does not say it holds inferred spans")
	}
}

func TestALinkThatWouldMakeACycleIsIgnored(t *testing.T) {
	inferred := span(2, 1, "Loop#run", "internal", 10, 90)
	inferred.Attributes = map[string]string{"is_inferred": "true"}
	inferred.Links = []model.Link{{SpanID: sid(1)}} // its own parent
	g := Build([]model.TraceSpan{span(1, 0, "GET /", "server", 0, 100), inferred}, Options{})
	if len(g.Roots) != 1 || g.Roots[0].Name != "GET /" {
		t.Fatalf("roots = %+v", g.Roots)
	}
}

func TestASpanWhoseParentIsMissingIsADetachedRoot(t *testing.T) {
	g := Build([]model.TraceSpan{
		span(1, 0, "GET /checkout", "server", 0, 100),
		span(5, 4, "charge", "server", 20, 60), // its parent was sampled away
	}, Options{})
	if len(g.Roots) != 2 {
		t.Fatalf("got %d roots, want 2", len(g.Roots))
	}
	if charge := find(g.Roots, "charge"); !charge.Detached {
		t.Error("the orphan is not marked detached")
	}
	if g.Roots[0].Detached {
		t.Error("the real root is marked detached")
	}
}

func TestRepeatedSiblingsAreOneRow(t *testing.T) {
	// The N+1: forty-eight SELECTs, interleaved with another call per row.
	spans := []model.TraceSpan{span(1, 0, "GET /orders", "server", 0, 1000)}
	id := uint64(2)
	for i := 0; i < 48; i++ {
		spans = append(spans,
			span(id, 1, "SELECT orders", "client", 10+i*20, 15+i*20),
			span(id+1, 1, "cache get", "client", 15+i*20, 16+i*20))
		id += 2
	}
	spans[11].DurationNS = ms(9) // one slower SELECT

	g := Build(spans, Options{})
	root := g.Roots[0]
	if len(root.Children) != 2 {
		t.Fatalf("got %d child rows, want 2", len(root.Children))
	}
	sel := root.Children[0]
	if sel.Name != "SELECT orders" || sel.Count != 48 {
		t.Fatalf("first row = %s ×%d", sel.Name, sel.Count)
	}
	if sel.TotalNS != ms(47*5+9) {
		t.Errorf("collapsed total = %d ms, want %d", sel.TotalNS/ms(1), 47*5+9)
	}
	if sel.SpanID != spans[11].SpanID.String() {
		t.Errorf("collapsed row points at %s, want the slowest member %s", sel.SpanID, spans[11].SpanID)
	}
}

func TestTheHotPathFollowsTheHeaviestBranch(t *testing.T) {
	g := Build([]model.TraceSpan{
		span(1, 0, "GET /checkout", "server", 0, 1000),
		span(2, 1, "price", "internal", 0, 100),
		span(3, 1, "pay", "client", 100, 900),
		span(4, 3, "POST /charge", "server", 110, 890),
		span(5, 4, "fraud check", "internal", 120, 800),
	}, Options{})

	for _, name := range []string{"GET /checkout", "pay", "POST /charge", "fraud check"} {
		if n := find(g.Roots, name); !n.HotPath {
			t.Errorf("%s is not on the hot path", name)
		}
	}
	if find(g.Roots, "price").HotPath {
		t.Error("the light branch is on the hot path")
	}
}

func TestPastTheNodeLimitTheSmallestBranchesFold(t *testing.T) {
	spans := []model.TraceSpan{span(1, 0, "batch", "server", 0, 10_000)}
	for i := 0; i < 30; i++ {
		start := i * 300
		spans = append(spans, span(uint64(i+2), 1, fmt.Sprintf("step %02d", i), "internal", start, start+1+i))
	}

	g := Build(spans, Options{MaxNodes: 10})

	root := g.Roots[0]
	if len(root.Children) != 10 {
		t.Fatalf("got %d children, want 9 kept and one fold", len(root.Children))
	}
	fold := root.Children[len(root.Children)-1]
	if fold.Other != 21 || g.Folded != 21 {
		t.Errorf("fold stands for %d nodes (graph says %d), want 21", fold.Other, g.Folded)
	}
	if find(g.Roots, "step 29") == nil || find(g.Roots, "step 00") != nil {
		t.Error("the fold kept a small step or dropped the largest")
	}
}

func TestWhereTheTimeWent(t *testing.T) {
	g := Build([]model.TraceSpan{
		span(1, 0, "GET /checkout", "server", 0, 1000),
		span(2, 1, "SELECT", "client", 0, 300),
	}, Options{})

	if len(g.Heaviest) == 0 || g.Heaviest[0].Name != "GET /checkout" || g.Heaviest[0].SelfNS != ms(700) {
		t.Fatalf("heaviest = %+v", g.Heaviest)
	}
	if len(g.Unexplained) != 1 || g.Unexplained[0].Service != "checkout" || g.Unexplained[0].SelfNS != ms(700) {
		t.Fatalf("unexplained = %+v", g.Unexplained)
	}
}

func TestCodeLocation(t *testing.T) {
	for _, c := range []struct {
		attrs map[string]string
		want  string
	}{
		{map[string]string{"code.namespace": "com.example.Orders", "code.function": "load",
			"code.filepath": "Orders.java", "code.lineno": "42"}, "com.example.Orders.load (Orders.java:42)"},
		{map[string]string{"code.function.name": "com.example.Orders.load"}, "com.example.Orders.load"},
		{map[string]string{"code.stacktrace": "\tat com.example.Orders.load(Orders.java:42)\n\tat x.y(z)"},
			"at com.example.Orders.load(Orders.java:42)"},
		{nil, ""},
	} {
		if got := codeOf(c.attrs); got != c.want {
			t.Errorf("codeOf(%v) = %q, want %q", c.attrs, got, c.want)
		}
	}
}

func BenchmarkBuildFiveThousandSpans(b *testing.B) {
	spans := randomTrace(5000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Build(spans, Options{})
	}
}

func TestFiveThousandSpansBuildQuickly(t *testing.T) {
	spans := randomTrace(5000)
	// The best of three runs: one slow run is the machine being busy (CI
	// runs packages in parallel under -race), three are the code.
	var g Graph
	best := time.Duration(1<<63 - 1)
	for range 3 {
		start := time.Now()
		g = Build(spans, Options{})
		best = min(best, time.Since(start))
	}
	if best > 200*time.Millisecond {
		t.Errorf("5000 spans took %s at best of 3", best)
	}
	if g.Spans != 5000 {
		t.Errorf("spans = %d", g.Spans)
	}
}

func randomTrace(n int) []model.TraceSpan {
	r := rand.New(rand.NewPCG(1, 2))
	spans := make([]model.TraceSpan, 0, n)
	spans = append(spans, span(1, 0, "GET /batch", "server", 0, 60_000))
	for i := 2; i <= n; i++ {
		parent := uint64(r.IntN(i-1) + 1)
		p := spans[parent-1]
		pStart := int(p.Start.Sub(t0) / time.Millisecond)
		pDur := int(p.DurationNS / uint64(time.Millisecond))
		start := pStart + r.IntN(pDur+1)
		end := start + r.IntN(pDur/2+2)
		spans = append(spans, span(uint64(i), parent, fmt.Sprintf("op %d", r.IntN(200)), "internal", start, end))
	}
	return spans
}

func TestParallelSiblingsShareTheirWallTimeNotTheirSum(t *testing.T) {
	// Seven connection checks at once, 10 ms each, under a 40 ms request: 70 ms
	// of their own between them, but they held the request for 10 ms of its 40.
	spans := []model.TraceSpan{span(1, 0, "GET /health", "server", 0, 40)}
	for i := uint64(0); i < 7; i++ {
		spans = append(spans, span(2+i, 1, "prisma:engine:connection", "internal", 5, 15))
	}

	g := Build(spans, Options{})
	row := find(g.Roots[0].Children, "prisma:engine:connection")
	if row == nil {
		t.Fatal("no connection row")
	}
	if row.SelfNS != ms(70) {
		t.Errorf("self = %d ms, want the 70 ms the calls spent between them", row.SelfNS/ms(1))
	}
	if row.WallNS != ms(10) {
		t.Errorf("wall = %d ms, want the 10 ms they covered", row.WallNS/ms(1))
	}
	if row.Share != 0.25 {
		t.Errorf("share = %v, want 0.25 of the trace, not 70/40", row.Share)
	}
	if h := g.Heaviest[0]; h.Name != "prisma:engine:connection" || h.Share != 0.25 || h.WallNS != ms(10) {
		t.Errorf("heaviest = %+v, want the connection row at a quarter of the trace", h)
	}
}

func TestSequentialSiblingsWallTimeIsTheirSum(t *testing.T) {
	spans := []model.TraceSpan{span(1, 0, "GET /orders", "server", 0, 100)}
	for i := 0; i < 4; i++ {
		spans = append(spans, span(uint64(2+i), 1, "SELECT", "client", 10+i*20, 20+i*20))
	}
	row := find(Build(spans, Options{}).Roots[0].Children, "SELECT")
	if row.WallNS != row.SelfNS || row.Share != 0.4 {
		t.Errorf("wall = %d, self = %d, share = %v; want 40 ms both and 0.4", row.WallNS/ms(1), row.SelfNS/ms(1), row.Share)
	}
}
