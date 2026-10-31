package api_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func callGraphTrace(id string, rootMs, childMs int) model.Trace {
	traceID, _ := model.ParseTraceID(id)
	start := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	root := model.TraceSpan{Service: "orders", Operation: "GET /orders", Kind: "server",
		Start: start, DurationNS: uint64(rootMs) * uint64(time.Millisecond)}
	root.SpanID[7] = 1
	load := model.TraceSpan{Service: "orders", Operation: "OrderService#load", Kind: "internal",
		Start: start, DurationNS: uint64(childMs) * uint64(time.Millisecond),
		Attributes: map[string]string{"is_inferred": "true"}}
	load.SpanID[7], load.ParentSpanID[7] = 2, 1
	return model.Trace{
		TraceSummary: model.TraceSummary{TraceID: traceID, SpanCount: 2},
		Spans:        []model.TraceSpan{root, load},
	}
}

func TestCallGraph_BuildsTheTreeOfTheTrace(t *testing.T) {
	const id = "4bf92f3577b34da6a3ce929d0e0e4736"
	store := &fakeStore{trace: callGraphTrace(id, 1000, 800)}

	rec := get(t, newServer(t, store), "/api/v1/traces/"+id+"/callgraph")
	assertStatus(t, rec, http.StatusOK)

	var body struct {
		Inferred bool `json:"inferred"`
		Roots    []struct {
			Name     string `json:"name"`
			SelfNS   uint64 `json:"self_ns"`
			HotPath  bool   `json:"hot_path"`
			Children []struct {
				Name     string `json:"name"`
				Inferred bool   `json:"inferred"`
			} `json:"children"`
		} `json:"roots"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Roots) != 1 || body.Roots[0].SelfNS != uint64(200*time.Millisecond) || !body.Roots[0].HotPath {
		t.Fatalf("roots = %+v", body.Roots)
	}
	if c := body.Roots[0].Children; len(c) != 1 || !c[0].Inferred || !body.Inferred {
		t.Errorf("the inferred child is not marked: %s", rec.Body.String())
	}
}

func TestCallGraph_MalformedIDIs400(t *testing.T) {
	assertStatus(t, get(t, newServer(t, &fakeStore{}), "/api/v1/traces/nope/callgraph"), http.StatusBadRequest)
}

func TestTransactionMethods_GathersTheSlowestTraces(t *testing.T) {
	big := callGraphTrace("00000000000000000000000000000003", 5000, 10)
	big.SpanCount, big.Spans = model.MaxSlowTraceSpans+1, nil
	store := &fakeStore{slowTraces: []model.Trace{
		callGraphTrace("00000000000000000000000000000001", 2000, 1900),
		callGraphTrace("00000000000000000000000000000002", 1000, 700),
		big,
	}}

	rec := get(t, newServer(t, store), "/api/v1/transactions/methods?service=orders&name=GET+/orders&env=production&k=30")
	assertStatus(t, rec, http.StatusOK)

	if f := store.slowTracesFilter; f.Service != "orders" || f.Name != "GET /orders" || f.Environment != "production" || f.Sample != 30 {
		t.Errorf("filter = %+v", f)
	}
	var body struct {
		Sampled  int  `json:"sampled"`
		Skipped  int  `json:"skipped"`
		Inferred bool `json:"inferred"`
		Methods  []struct {
			Name       string `json:"name"`
			Traces     int    `json:"traces"`
			WorstTrace string `json:"worst_trace_id"`
		} `json:"methods"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Sampled != 2 || body.Skipped != 1 || !body.Inferred {
		t.Errorf("sampled %d, skipped %d, inferred %v", body.Sampled, body.Skipped, body.Inferred)
	}
	if len(body.Methods) != 1 || body.Methods[0].Name != "OrderService#load" || body.Methods[0].Traces != 2 {
		t.Fatalf("methods = %+v", body.Methods)
	}
	if body.Methods[0].WorstTrace != "00000000000000000000000000000001" {
		t.Errorf("worst trace = %s", body.Methods[0].WorstTrace)
	}
}

func TestTransactionMethods_NeedsBothHalvesOfTheName(t *testing.T) {
	server := newServer(t, &fakeStore{})
	assertStatus(t, get(t, server, "/api/v1/transactions/methods?service=orders"), http.StatusBadRequest)
	assertStatus(t, get(t, server, "/api/v1/transactions/methods?name=GET+/orders"), http.StatusBadRequest)
}

func TestTransactionMethods_AnEmptySampleIsAnEmptyList(t *testing.T) {
	rec := get(t, newServer(t, &fakeStore{}), "/api/v1/transactions/methods?service=orders&name=GET+/orders")
	assertStatus(t, rec, http.StatusOK)
	if !contains(rec.Body.String(), `"methods":[]`) {
		t.Errorf("body = %s", rec.Body.String())
	}
}
