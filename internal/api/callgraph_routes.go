package api

import (
	"net/http"

	"github.com/helios-io/helios/internal/analysis/callgraph"
	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

// The transaction snapshot: a trace as a call tree, and the code that is
// slow across a transaction's slowest traces. Both are computed from spans
// the store already holds; nothing is stored for them.

func (s *Server) callGraphRoutes(mux *http.ServeMux) {
	s.route(mux, http.MethodGet, "/api/v1/traces/{id}/callgraph", auth.PermTelemetryRead, s.handleCallGraph)
	s.route(mux, http.MethodGet, "/api/v1/transactions/methods", auth.PermTelemetryRead, s.handleTransactionMethods)
}

// handleCallGraph builds one trace's tree. It is asked for when the tab is
// opened, so the waterfall's own load is unchanged.
func (s *Server) handleCallGraph(w http.ResponseWriter, r *http.Request) error {
	id, err := model.ParseTraceID(r.PathValue("id"))
	if err != nil {
		return badRequest("%s", err)
	}
	trace, err := s.store.Trace(r.Context(), id)
	if err != nil {
		return err
	}
	// Scoped like the trace itself: the spans of services the caller may not
	// see are removed before the tree is built, so their time is not
	// attributed by name and the tree is the one the waterfall would show.
	if allowed := principal(r).AllowedServices(); allowed != nil {
		visible, ok := scopeTrace(trace, allowed)
		if !ok {
			return notFound("no such trace")
		}
		trace = visible
	}
	writeJSON(w, http.StatusOK, callgraph.Build(trace.Spans, callgraph.Options{}))
	return nil
}

// transactionMethods is the slow-methods panel.
type transactionMethods struct {
	Service string          `json:"service"`
	Name    string          `json:"name"`
	Range   model.TimeRange `json:"range"`
	// Sampled is how many of the slowest traces were read; Skipped how many
	// were too large to (over MaxSlowTraceSpans spans).
	Sampled int `json:"sampled"`
	Skipped int `json:"skipped"`
	// Inferred says the sample had profiler-made spans: without them a Java
	// service's methods are invisible, and the console says how to turn them on.
	Inferred bool               `json:"inferred"`
	Methods  []callgraph.Method `json:"methods"`
}

func (s *Server) handleTransactionMethods(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	service, name := q.Get("service"), q.Get("name")
	if service == "" || name == "" {
		return badRequest("service and name are required")
	}
	if err := requireServiceInScope(r, service); err != nil {
		return err
	}
	k, err := parseInt(q, "k")
	if err != nil {
		return err
	}

	traces, err := s.store.SlowTraces(r.Context(), model.TransactionDetailFilter{
		Range: window, Service: service, Name: name, Environment: q.Get("env"), Sample: k,
	})
	if err != nil {
		return err
	}

	resp := transactionMethods{Service: service, Name: name, Range: window, Methods: []callgraph.Method{}}
	allowed := principal(r).AllowedServices()
	samples := make([]callgraph.Sample, 0, len(traces))
	for _, trace := range traces {
		if trace.SpanCount > model.MaxSlowTraceSpans || len(trace.Spans) == 0 {
			resp.Skipped++
			continue
		}
		// A method in a service the caller may not see is not named to them,
		// as in the transaction breakdown.
		if allowed != nil {
			visible, ok := scopeTrace(trace, allowed)
			if !ok {
				continue
			}
			trace = visible
		}
		graph := callgraph.Build(trace.Spans, callgraph.Options{})
		resp.Inferred = resp.Inferred || graph.Inferred
		samples = append(samples, callgraph.Sample{TraceID: trace.TraceID.String(), Graph: graph})
	}
	resp.Sampled = len(samples)
	resp.Methods = callgraph.Methods(samples)
	writeJSON(w, http.StatusOK, resp)
	return nil
}
