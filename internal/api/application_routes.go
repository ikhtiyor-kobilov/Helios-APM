package api

import (
	"net/http"
	"sort"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

// Applications: services grouped the way a team ships them.
//
// Both reads are compositions of what already exists — the registry says which
// service belongs where, the rollups say how each is doing, the transactions
// say what customers are doing in it — so an application never disagrees with
// the pages its numbers came from. They need the registry; without one there
// is nothing to group by, and the routes are not registered.

// applicationTransactionLimit is how many transactions an application's
// verdict is read from. The rollup's own ceiling: past two hundred entry
// points, the quietest are not what decides whether the shop is up.
const applicationTransactionLimit = 200

func (s *Server) applicationRoutes(mux *http.ServeMux) {
	if s.registry == nil {
		return
	}
	s.route(mux, http.MethodGet, "/api/v1/applications", auth.PermTelemetryRead, s.handleApplications)
	s.route(mux, http.MethodGet, "/api/v1/applications/{name}", auth.PermTelemetryRead, s.handleApplication)
}

// applicationParts reads the three things every application view is built
// from, each scoped to the caller.
func (s *Server) applicationParts(r *http.Request) (model.TimeRange, []model.ServiceRegistryEntry, []model.ServiceSummary, []model.BusinessTransaction, error) {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return model.TimeRange{}, nil, nil, nil, err
	}
	env := q.Get("env")
	allowed := principal(r).AllowedServices()

	entries, err := s.registry.Registry(r.Context(), env)
	if err != nil {
		return model.TimeRange{}, nil, nil, nil, err
	}
	// A service the caller may not see is not counted in, or named by, any
	// application: an application's member list is a list of service names.
	if allowed != nil {
		entries = scopedEntries(entries, allowed)
	}

	services, err := s.store.Services(r.Context(), model.ServiceFilter{
		Range: window, Environment: env, AllowedServices: allowed,
	})
	if err != nil {
		return model.TimeRange{}, nil, nil, nil, err
	}
	excluded, err := s.excludedTransactions(r.Context())
	if err != nil {
		return model.TimeRange{}, nil, nil, nil, err
	}
	thresholds, err := s.staticThresholds(r.Context())
	if err != nil {
		return model.TimeRange{}, nil, nil, nil, err
	}
	transactions, err := s.store.Transactions(r.Context(), model.TransactionFilter{
		Range: window, Environment: env, Limit: applicationTransactionLimit, AllowedServices: allowed,
		Exclude: excluded, Thresholds: thresholds,
	})
	if err != nil {
		return model.TimeRange{}, nil, nil, nil, err
	}
	return window, entries, services, transactions, nil
}

func scopedEntries(entries []model.ServiceRegistryEntry, allowed []string) []model.ServiceRegistryEntry {
	permitted := make(map[string]struct{}, len(allowed))
	for _, name := range allowed {
		permitted[name] = struct{}{}
	}
	kept := make([]model.ServiceRegistryEntry, 0, len(entries))
	for _, entry := range entries {
		if _, ok := permitted[entry.Service]; ok {
			kept = append(kept, entry)
		}
	}
	return kept
}

// handleApplications lists the applications, worst first, and the services
// that are not in any.
func (s *Server) handleApplications(w http.ResponseWriter, r *http.Request) error {
	window, entries, services, transactions, err := s.applicationParts(r)
	if err != nil {
		return err
	}
	apps, unassigned := model.BuildApplications(entries, services, transactions)
	model.MarkRetiredSending(apps, entries, window.From)
	if unassigned == nil {
		unassigned = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"range":        window,
		"applications": apps,
		"unassigned":   unassigned,
	})
	return nil
}

// handleApplication is one application: its tiers, its transactions and its
// part of the map.
func (s *Server) handleApplication(w http.ResponseWriter, r *http.Request) error {
	window, entries, services, transactions, err := s.applicationParts(r)
	if err != nil {
		return err
	}
	name := r.PathValue("name")
	apps, _ := model.BuildApplications(entries, services, transactions)
	model.MarkRetiredSending(apps, entries, window.From)

	var app *model.Application
	for i := range apps {
		if apps[i].Name == name {
			app = &apps[i]
			break
		}
	}
	if app == nil {
		return notFound("no application %s", name)
	}

	member := make(map[string]struct{}, len(app.Services))
	for _, service := range app.Services {
		member[service] = struct{}{}
	}
	detail := model.ApplicationDetail{
		Application:          *app,
		Range:                window,
		Tiers:                []model.ServiceSummary{},
		BusinessTransactions: []model.BusinessTransaction{},
	}
	for _, summary := range services {
		if _, ok := member[summary.Name]; ok {
			detail.Tiers = append(detail.Tiers, summary)
		}
	}
	for _, tx := range transactions {
		if _, ok := member[tx.Service]; ok {
			detail.BusinessTransactions = append(detail.BusinessTransactions, tx)
		}
	}
	sort.SliceStable(detail.BusinessTransactions, func(i, j int) bool {
		a, b := detail.BusinessTransactions[i], detail.BusinessTransactions[j]
		return statusRank(a) > statusRank(b) || (statusRank(a) == statusRank(b) && a.Calls > b.Calls)
	})

	topology, err := s.store.Topology(r.Context(), model.TopologyFilter{
		Range: window, Environment: r.URL.Query().Get("env"), AllowedServices: principal(r).AllowedServices(),
	})
	if err != nil {
		return err
	}
	part := applicationMap(topology, appView{name: app.Name, members: app.Services, entries: entries})
	detail.Nodes, detail.Edges = part.Nodes, part.Edges

	writeJSON(w, http.StatusOK, detail)
	return nil
}

func statusRank(tx model.BusinessTransaction) int {
	if tx.Status == nil {
		return 0
	}
	switch tx.Status.Level {
	case model.TransactionCritical:
		return 3
	case model.TransactionWarning:
		return 2
	case model.TransactionNormal:
		return 1
	default:
		return 0
	}
}
