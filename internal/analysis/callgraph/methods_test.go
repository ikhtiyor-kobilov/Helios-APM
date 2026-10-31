package callgraph

import (
	"testing"

	"github.com/helios-io/helios/internal/model"
)

func TestMethodsGathersCodeAcrossTraces(t *testing.T) {
	inferred := func(id, parent uint64, name string, start, end int) model.TraceSpan {
		s := span(id, parent, name, "internal", start, end)
		s.Attributes = map[string]string{"is_inferred": "true"}
		return s
	}
	slow := Build([]model.TraceSpan{
		span(1, 0, "GET /orders", "server", 0, 1000),
		inferred(2, 1, "OrderService#load", 0, 800),
		span(3, 2, "SELECT orders", "client", 0, 100),
	}, Options{})
	slower := Build([]model.TraceSpan{
		span(1, 0, "GET /orders", "server", 0, 2000),
		inferred(2, 1, "OrderService#load", 0, 1900),
	}, Options{})
	quick := Build([]model.TraceSpan{
		span(1, 0, "GET /orders", "server", 0, 1000),
		span(2, 1, "render", "internal", 0, 100),
	}, Options{})

	methods := Methods([]Sample{{"a", slow}, {"b", slower}, {"c", quick}})

	if len(methods) != 2 {
		t.Fatalf("got %d methods, want the inferred one and the internal one: %+v", len(methods), methods)
	}
	load := methods[0]
	if load.Name != "OrderService#load" || !load.Inferred {
		t.Fatalf("first = %+v", load)
	}
	if load.Traces != 2 || load.TraceShare < 0.66 || load.TraceShare > 0.67 {
		t.Errorf("in %d traces (%v), want 2 of 3", load.Traces, load.TraceShare)
	}
	// 700 ms and 1900 ms of its own.
	if load.AvgSelfNS != ms(1300) {
		t.Errorf("avg self = %d ms, want 1300", load.AvgSelfNS/ms(1))
	}
	if load.WorstTrace != "b" {
		t.Errorf("worst trace = %s, want b", load.WorstTrace)
	}
	if want := 2600.0 / 4000.0; load.SelfShare != want {
		t.Errorf("self share = %v, want %v", load.SelfShare, want)
	}
	for _, m := range methods {
		if m.Name == "SELECT orders" || m.Name == "GET /orders" {
			t.Errorf("%s is a call or an entry, not a method", m.Name)
		}
	}
}
