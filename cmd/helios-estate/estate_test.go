package main

import (
	"bytes"
	"math/rand/v2"
	"testing"
	"time"

	tracev1 "go.opentelemetry.io/proto/otlp/trace/v1"
)

func TestBuildEstate_TheShapeAskedFor(t *testing.T) {
	e := buildEstate(1, 1000, 100, 100)
	if len(e.services) != 1000 || len(e.backends) != 100 || len(e.doors) != 100 {
		t.Fatalf("got %d services, %d backends, %d doors", len(e.services), len(e.backends), len(e.doors))
	}
	names := map[string]bool{}
	for _, s := range e.services {
		if names[s.name] {
			t.Fatalf("duplicate service name %q", s.name)
		}
		names[s.name] = true
	}
}

func TestBuildEstate_SameSeedSameEstate(t *testing.T) {
	a, b := buildEstate(7, 200, 20, 10), buildEstate(7, 200, 20, 10)
	for i := range a.services {
		if a.services[i].name != b.services[i].name || len(a.services[i].calls) != len(b.services[i].calls) {
			t.Fatalf("service %d differs between two builds of one seed", i)
		}
	}
}

func TestBuildEstate_NoCycles(t *testing.T) {
	// Every call goes to a later index, so a trace cannot loop.
	e := buildEstate(3, 500, 40, 20)
	for i, s := range e.services {
		for _, c := range s.calls {
			if c <= i {
				t.Fatalf("%s calls %s, which is not later in the estate", s.name, e.services[c].name)
			}
		}
	}
}

func TestTrace_EveryServerSpanHangsOffAClientSpan(t *testing.T) {
	e := buildEstate(1, 300, 30, 30)
	tr := &tracer{e: &e, rng: rand.New(rand.NewPCG(1, 2))}
	spans := tr.trace(e.doors[0], time.Now())

	clients := map[string]bool{}
	roots := 0
	for _, s := range spans {
		if s.span.Kind == tracev1.Span_SPAN_KIND_CLIENT {
			clients[string(s.span.SpanId)] = true
		}
		if s.span.EndTimeUnixNano < s.span.StartTimeUnixNano {
			t.Fatalf("span %q ends before it starts", s.span.Name)
		}
	}
	for _, s := range spans {
		if s.span.Kind != tracev1.Span_SPAN_KIND_SERVER {
			continue
		}
		if len(s.span.ParentSpanId) == 0 {
			roots++
			continue
		}
		if !clients[string(s.span.ParentSpanId)] {
			t.Fatalf("server span %q has a parent that is not a client span in the trace", s.span.Name)
		}
		if !bytes.Equal(s.span.TraceId, spans[0].span.TraceId) {
			t.Fatal("a span left the trace")
		}
	}
	if roots != 1 {
		t.Fatalf("a request has one root, got %d", roots)
	}
}
