package api

import (
	"context"
	"net/http"

	"github.com/helios-io/helios/internal/model"
)

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"version": s.version,
		// Which pillars this instance stores. The console reads it to hide a
		// nav item rather than offer a page that can only 404, and it is on the
		// public health route because "does this instance keep logs" is not a
		// secret — it is the first thing anyone pointing an exporter at it
		// needs to know.
		"pillars": map[string]bool{
			"traces":  true,
			"logs":    s.logs != nil,
			"metrics": s.metrics != nil,
			// Profiling is the fourth: its routes are registered only when a
			// profile store is configured, so the console must be able to hide
			// the nav item for the same reason it hides logs and metrics.
			"profiles": s.profiles != nil,
		},
	})
	return nil
}

// handleServices lists every service seen in the window.
func (s *Server) handleServices(w http.ResponseWriter, r *http.Request) error {
	filter, err := serviceFilter(r, s.now())
	if err != nil {
		return err
	}

	services, err := s.store.Services(r.Context(), filter)
	if err != nil {
		return err
	}
	services, err = s.withoutRetired(r.Context(), services, filter.Environment)
	if err != nil {
		return err
	}
	if services == nil {
		services = []model.ServiceSummary{}
	}

	writeJSON(w, http.StatusOK, struct {
		Range    model.TimeRange        `json:"range"`
		Services []model.ServiceSummary `json:"services"`
	}{filter.Range, services})
	return nil
}

// withoutRetired drops the services somebody has taken out of the console.
//
// The list comes from the span store, which holds telemetry and knows nothing
// about a decision recorded in the registry; without this, retiring a service
// would leave it on the one screen everybody opens. It is a filter here rather
// than a predicate in the query because the two live in different databases.
//
// With no registry there is nothing to retire, and the list is what the span
// store said.
func (s *Server) withoutRetired(ctx context.Context, services []model.ServiceSummary, environment string) ([]model.ServiceSummary, error) {
	if s.registry == nil || len(services) == 0 {
		return services, nil
	}

	retired, err := s.registry.RetiredServices(ctx, environment)
	if err != nil {
		return nil, err
	}
	if len(retired) == 0 {
		return services, nil
	}

	hidden := make(map[string]struct{}, len(retired))
	for _, name := range retired {
		hidden[name] = struct{}{}
	}

	live := make([]model.ServiceSummary, 0, len(services))
	for _, service := range services {
		if _, ok := hidden[service.Name]; !ok {
			live = append(live, service)
		}
	}
	return live, nil
}

// handleService returns one service with its operations and neighbours.
func (s *Server) handleService(w http.ResponseWriter, r *http.Request) error {
	name := r.PathValue("name")
	if name == "" {
		return badRequest("a service name is required")
	}
	if err := requireServiceInScope(r, name); err != nil {
		return err
	}

	filter, err := serviceFilter(r, s.now())
	if err != nil {
		return err
	}

	detail, err := s.store.Service(r.Context(), name, filter)
	if err != nil {
		return err
	}

	writeJSON(w, http.StatusOK, detail)
	return nil
}

// handleTopology returns the service map.
func (s *Server) handleTopology(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}

	topo, err := s.store.Topology(r.Context(), model.TopologyFilter{
		Range:       window,
		Environment: q.Get("env"),
		// The map names every service at once, so it is the one answer where a
		// dropped scope hands a scoped viewer the whole estate's inventory.
		AllowedServices: principal(r).AllowedServices(),
	})
	if err != nil {
		return err
	}
	if topo.Nodes == nil {
		topo.Nodes = []model.TopologyNode{}
	}
	if topo.Edges == nil {
		topo.Edges = []model.TopologyEdge{}
	}
	topo.Range = window

	writeJSON(w, http.StatusOK, topo)
	return nil
}

// handleTransactions lists what the system was asked to do over a window.
//
// It is the entry-point view of the same telemetry the topology draws: one row
// per root operation, measured end to end, with the services each one crosses.
// The map joins the two — selecting a transaction lights the path it takes.
func (s *Server) handleTransactions(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	limit, err := parseLimit(q)
	if err != nil {
		return err
	}

	service := q.Get("service")
	if service != "" {
		if err := requireServiceInScope(r, service); err != nil {
			return err
		}
	}

	transactions, err := s.store.Transactions(r.Context(), model.TransactionFilter{
		Range:       window,
		Environment: q.Get("env"),
		Service:     service,
		Limit:       limit,
		// A transaction names its entry point and lists the services it
		// crossed, so an unscoped answer is an inventory of the whole estate.
		AllowedServices: principal(r).AllowedServices(),
	})
	if err != nil {
		return err
	}
	if transactions == nil {
		transactions = []model.BusinessTransaction{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"range":        window,
		"transactions": transactions,
	})
	return nil
}

// handleTraces lists traces matching the filter, newest first.
func (s *Server) handleTraces(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()

	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	status, err := parseStatus(q)
	if err != nil {
		return err
	}
	minDuration, err := parseUint(q, "min_duration_ns")
	if err != nil {
		return err
	}
	limit, err := parseLimit(q)
	if err != nil {
		return err
	}

	if service := q.Get("service"); service != "" {
		if err := requireServiceInScope(r, service); err != nil {
			return err
		}
	}

	traces, err := s.store.Traces(r.Context(), model.TraceFilter{
		Range:           window,
		Service:         q.Get("service"),
		Operation:       q.Get("operation"),
		Environment:     q.Get("env"),
		MinDurationNS:   minDuration,
		Status:          status,
		Limit:           limit,
		AllowedServices: principal(r).AllowedServices(),
	})
	if err != nil {
		return err
	}
	if traces == nil {
		traces = []model.TraceSummary{}
	}

	writeJSON(w, http.StatusOK, struct {
		Range  model.TimeRange      `json:"range"`
		Traces []model.TraceSummary `json:"traces"`
	}{window, traces})
	return nil
}

// handleTrace returns one trace and every span stored for it.
func (s *Server) handleTrace(w http.ResponseWriter, r *http.Request) error {
	id, err := model.ParseTraceID(r.PathValue("id"))
	if err != nil {
		return badRequest("%s", err)
	}

	trace, err := s.store.Trace(r.Context(), id)
	if err != nil {
		return err
	}
	if trace.Spans == nil {
		trace.Spans = []model.TraceSpan{}
	}
	// A trace spans services by nature. A scoped caller may open one that
	// touches a service they are allowed to see, and the spans belonging to
	// the others are removed rather than the whole trace being refused —
	// refusing it would hide the half of the incident that is theirs.
	if allowed := principal(r).AllowedServices(); allowed != nil {
		visible, ok := scopeTrace(trace, allowed)
		if !ok {
			return notFound("no such trace")
		}
		trace = visible
	}

	writeJSON(w, http.StatusOK, trace)
	return nil
}

// handleRED returns the time series behind a rate/error/duration chart.
func (s *Server) handleRED(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()

	// A named service is one node's series; no service is every service the
	// caller may see, summed. The service map's own chart asks the second
	// question — "is the whole system busier than it was" is not a question
	// about any one node, and picking an arbitrary service to stand for it
	// would answer a different one.
	service := q.Get("service")
	if service != "" {
		if err := requireServiceInScope(r, service); err != nil {
			return err
		}
	}

	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	step, err := parseStep(q)
	if err != nil {
		return err
	}
	kind, err := parseSpanKind(q)
	if err != nil {
		return err
	}
	if err := checkBuckets(window, step); err != nil {
		return err
	}

	filter := model.REDFilter{
		Range:       window,
		Service:     service,
		Operation:   q.Get("operation"),
		Environment: q.Get("env"),
		Kind:        kind,
		Step:        step,
	}
	// Only when no service was named: with one named the scope was already
	// checked above, and adding the list again would turn a 403 into a silently
	// empty chart.
	if service == "" {
		filter.AllowedServices = principal(r).AllowedServices()
	}

	series, err := s.store.RED(r.Context(), filter)
	if err != nil {
		return err
	}
	if series.Points == nil {
		series.Points = []model.REDPoint{}
	}

	writeJSON(w, http.StatusOK, series)
	return nil
}
