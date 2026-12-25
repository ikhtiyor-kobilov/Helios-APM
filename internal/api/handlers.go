package api

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sirius-io/sirius/internal/model"
	"github.com/sirius-io/sirius/internal/source"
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
		},
		"sampling": s.sampling,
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

// Trend buckets: enough points for a sparkline to have a shape, few enough
// that a hundred rows of them are one small response.
const (
	defaultTrendBuckets = 30
	maxTrendBuckets     = 120
)

// handleServiceTrends answers every service's window, bucketed: the shape
// behind each row of the service list.
//
// One request for the whole list rather than one per row. The console draws a
// sparkline in every row, and a hundred services were a hundred series
// requests on every refresh for a column of thumbnails.
func (s *Server) handleServiceTrends(w http.ResponseWriter, r *http.Request) error {
	filter, err := serviceFilter(r, s.now())
	if err != nil {
		return err
	}
	buckets := defaultTrendBuckets
	if raw := r.URL.Query().Get("buckets"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 2 || n > maxTrendBuckets {
			return badRequest("buckets must be a whole number from 2 to %d", maxTrendBuckets)
		}
		buckets = n
	}
	step := trendStep(filter.Range.Duration(), buckets)

	trends, err := s.store.ServiceTrends(r.Context(), model.ServiceTrendFilter{ServiceFilter: filter, Step: step})
	if err != nil {
		return err
	}
	trends, err = s.trendsWithoutRetired(r.Context(), trends, filter.Environment)
	if err != nil {
		return err
	}
	if trends == nil {
		trends = []model.ServiceTrend{}
	}

	writeJSON(w, http.StatusOK, struct {
		Range       model.TimeRange      `json:"range"`
		StepSeconds int                  `json:"step_seconds"`
		Trends      []model.ServiceTrend `json:"trends"`
	}{filter.Range, int(step.Seconds()), trends})
	return nil
}

// trendStep cuts a window into at most `buckets` whole minutes — the rollup's
// grain, so every bucket is made of complete rows and none is a sliver.
func trendStep(window time.Duration, buckets int) time.Duration {
	step := (window + time.Duration(buckets) - 1) / time.Duration(buckets)
	if rest := step % time.Minute; rest != 0 {
		step += time.Minute - rest
	}
	if step < time.Minute {
		step = time.Minute
	}
	return step
}

// trendsWithoutRetired keeps the trends in step with the list they draw in.
func (s *Server) trendsWithoutRetired(ctx context.Context, trends []model.ServiceTrend, environment string) ([]model.ServiceTrend, error) {
	return dropRetired(ctx, s, trends, environment, func(trend model.ServiceTrend) string { return trend.Service })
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
	return dropRetired(ctx, s, services, environment, func(service model.ServiceSummary) string { return service.Name })
}

// dropRetired is withoutRetired for any list keyed by a service name.
func dropRetired[T any](ctx context.Context, s *Server, rows []T, environment string, service func(T) string) ([]T, error) {
	if s.registry == nil || len(rows) == 0 {
		return rows, nil
	}
	retired, err := s.registry.RetiredServices(ctx, environment)
	if err != nil || len(retired) == 0 {
		return rows, err
	}
	hidden := make(map[string]struct{}, len(retired))
	for _, name := range retired {
		hidden[name] = struct{}{}
	}
	live := make([]T, 0, len(rows))
	for _, row := range rows {
		if _, ok := hidden[service(row)]; !ok {
			live = append(live, row)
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

	view, err := s.readAppView(r)
	if err != nil {
		return err
	}

	topo, err := s.store.Topology(r.Context(), model.TopologyFilter{
		Range:       window,
		Environment: q.Get("env"),
		// The map names every service at once, so it is the one answer where a
		// dropped scope hands a scoped viewer the whole estate's inventory.
		// The application is not part of this filter: the store drops an edge
		// whose far end is outside the list, and the application's boundary
		// is exactly those edges.
		AllowedServices: principal(r).AllowedServices(),
	})
	if err != nil {
		return err
	}
	if view.name != "" {
		topo = applicationMap(topo, view)
		s.labelDatabases(r.Context(), &topo, window, q.Get("env"), view.members)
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

	excluded, err := s.excludedTransactions(r.Context())
	if err != nil {
		return err
	}
	thresholds, err := s.staticThresholds(r.Context())
	if err != nil {
		return err
	}
	members, err := s.appServices(r)
	if err != nil {
		return err
	}
	transactions, err := s.store.Transactions(r.Context(), model.TransactionFilter{
		Range:       window,
		Environment: q.Get("env"),
		Service:     service,
		Name:        q.Get("name"),
		Limit:       limit,
		// A transaction names its entry point and lists the services it
		// crossed, so an unscoped answer is an inventory of the whole estate.
		AllowedServices: principal(r).AllowedServices(),
		// The application picks rows only; redaction stays the team's.
		Services:   members,
		Exclude:    excluded,
		Thresholds: thresholds,
	})
	if err != nil {
		return err
	}
	// A retired entry point is out of the estate's list as it is out of its
	// application's (where the members already leave it out); the
	// application view names it in a banner instead. One named outright is
	// still answered: that request asks about it.
	if service == "" {
		if transactions, err = dropRetired(r.Context(), s, transactions, q.Get("env"), func(tx model.BusinessTransaction) string { return tx.Service }); err != nil {
			return err
		}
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

// handleServiceInstances lists the processes behind one service.
//
// The pool is what every other rollup measures, and a pool average is exactly
// what hides one broken pod: nineteen instances answer, the twentieth times
// out, the service is at 95% and no endpoint is to blame.
func (s *Server) handleServiceInstances(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	limit, err := parseLimit(q)
	if err != nil {
		return err
	}

	name := r.PathValue("name")
	// The scope check is the service's: an instance list is reached through a
	// service, and the instances of a service the caller may not see are not a
	// separate thing to be allowed.
	if err := requireServiceInScope(r, name); err != nil {
		return err
	}

	instances, err := s.store.Instances(r.Context(), model.InstanceFilter{
		Range:       window,
		Service:     name,
		Environment: q.Get("env"),
		Limit:       limit,
	})
	if err != nil {
		return err
	}
	if instances == nil {
		instances = []model.ServiceInstance{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"range":     window,
		"service":   name,
		"instances": instances,
	})
	return nil
}

// handleServiceReleases lists a service's builds and measures one against
// another.
//
// With no base and target named, the newest build is compared with the one
// before it — the question after every deploy. Naming them compares any two,
// which is how a rollback is checked against the build it replaced.
func (s *Server) handleServiceReleases(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	name := r.PathValue("name")
	if err := requireServiceInScope(r, name); err != nil {
		return err
	}

	releases, err := s.store.Releases(r.Context(), model.ReleaseFilter{
		Range: window, Service: name, Environment: q.Get("env"),
	})
	if err != nil {
		return err
	}
	if releases == nil {
		releases = []model.Release{}
	}

	find := func(version string) (model.Release, bool) {
		for _, release := range releases {
			if release.Version == version {
				return release, true
			}
		}
		return model.Release{}, false
	}

	var comparison *model.ReleaseComparison
	baseName, targetName := q.Get("base"), q.Get("target")
	switch {
	case baseName != "" || targetName != "":
		if baseName == "" || targetName == "" {
			return badRequest("base and target are named together, or neither is")
		}
		base, ok := find(baseName)
		if !ok {
			return notFound("version %q served nothing in this window", baseName)
		}
		target, ok := find(targetName)
		if !ok {
			return notFound("version %q served nothing in this window", targetName)
		}
		c := model.CompareReleases(base, target)
		comparison = &c
	case len(releases) >= 2:
		c := model.CompareReleases(releases[1], releases[0])
		comparison = &c
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"range":      window,
		"service":    name,
		"releases":   releases,
		"comparison": comparison,
	})
	return nil
}

// handleErrorSource returns the lines around one line of one service's code.
//
// The scope check is the same one the failure itself had: whoever may see this
// service's errors may see the line they point at, and nobody else.
func (s *Server) handleErrorSource(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	service, file := q.Get("service"), q.Get("file")
	if service == "" || file == "" {
		return badRequest("service and file are required")
	}
	if err := requireServiceInScope(r, service); err != nil {
		return err
	}
	line, err := strconv.Atoi(q.Get("line"))
	if err != nil || line < 1 {
		return badRequest("line must be a positive number")
	}
	if s.source == nil {
		writeJSON(w, http.StatusOK, source.Excerpt{Reason: source.ReasonNotConfigured})
		return nil
	}
	writeJSON(w, http.StatusOK, s.source.Read(r.Context(), service, q.Get("version"), file, line))
	return nil
}

// cacheWriters is the part of the store that lists a service's cache writes.
type cacheWriters interface {
	CacheWriters(ctx context.Context, f model.CacheWriterFilter) ([]model.CacheWriter, error)
}

// handleCacheWriters lists where a service writes to its cache, for a failure
// whose cause is a write somewhere else.
func (s *Server) handleCacheWriters(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	service := q.Get("service")
	if service == "" {
		return badRequest("service is required")
	}
	if err := requireServiceInScope(r, service); err != nil {
		return err
	}
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	writers := []model.CacheWriter{}
	if store, ok := s.store.(cacheWriters); ok {
		found, err := store.CacheWriters(r.Context(), model.CacheWriterFilter{
			Range: window, Service: service, Environment: q.Get("env"),
		})
		if err != nil {
			return err
		}
		writers = found
	}
	// With the failing read named, only writes that store another type are
	// left: a write of the type the read needs cannot be why it got WRONGTYPE.
	// That is a fact about Redis, not a guess, and it is as far as the
	// telemetry goes, since instrumentation replaces key names with `?`.
	readType := model.CacheReadType(q.Get("read"))
	if readType != "" {
		conflicting := make([]model.CacheWriter, 0, len(writers))
		for _, writer := range writers {
			if writer.Type != "" && writer.Type != readType {
				conflicting = append(conflicting, writer)
			}
		}
		writers = conflicting
	}
	body := map[string]any{"writers": writers, "read_type": readType}
	// With the failing line named too, its key is read from the code and the
	// code is searched for the lines that write that key as another type: the
	// file and line the telemetry cannot name.
	if file, line := q.Get("file"), q.Get("line"); readType != "" && file != "" && line != "" {
		number, err := strconv.Atoi(line)
		if err != nil || number < 1 {
			return badRequest("line must be a positive number")
		}
		code := source.KeyWrites{Reason: source.ReasonNotConfigured, Writes: []source.CodeWrite{}}
		if s.source != nil {
			code = s.source.KeyWrites(r.Context(), service, q.Get("version"), file, number, q.Get("read"), model.CacheWritesNotStoring(readType))
		}
		body["code"] = code
	}
	writeJSON(w, http.StatusOK, body)
	return nil
}

// handleErrors groups a window's failures into the kinds of failure they are.
//
// An error rate says a service is failing. It does not say what the failure
// is, and that is the distance between a chart and a fix: four hundred
// timeouts against one database and four hundred null dereferences in one
// handler are the same 2% and two entirely different afternoons.
func (s *Server) handleErrors(w http.ResponseWriter, r *http.Request) error {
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

	view, err := s.viewServices(r)
	if err != nil {
		return err
	}
	classes, err := s.store.Errors(r.Context(), model.ErrorFilter{
		Range:           window,
		Service:         service,
		Environment:     q.Get("env"),
		Limit:           limit,
		AllowedServices: view,
	})
	if err != nil {
		return err
	}
	if classes == nil {
		classes = []model.ErrorClass{}
	}
	// The request a failure happened in is often another team's.
	if allowed := principal(r).AllowedServices(); allowed != nil {
		for i := range classes {
			if tx := classes[i].Transaction; tx != nil && !slices.Contains(allowed, tx.Service) {
				classes[i].Transaction = nil
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"range":  window,
		"errors": classes,
	})
	return nil
}

// handleExceptions is the errors page's Exceptions view: the window's
// failures by exception type and service, summed over every endpoint, with
// their rate, as a classic APM's Exceptions tab lists them.
func (s *Server) handleExceptions(w http.ResponseWriter, r *http.Request) error {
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
	view, err := s.viewServices(r)
	if err != nil {
		return err
	}
	groups, err := s.store.Exceptions(r.Context(), model.ErrorFilter{
		Range:           window,
		Service:         service,
		Environment:     q.Get("env"),
		Limit:           limit,
		AllowedServices: view,
	})
	if err != nil {
		return err
	}
	if groups == nil {
		groups = []model.ExceptionGroup{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"range":      window,
		"exceptions": groups,
	})
	return nil
}

// handleBackends lists what the estate calls but does not run.
//
// A database is usually the busiest thing in a system and the only one with no
// dashboard of its own, which is why "the database is slow" is the most
// expensive sentence in operations: nobody can put a number on it. These rows
// are that number, measured from the calls made to it, because there is
// nothing else to measure a thing that reports no telemetry from.
func (s *Server) handleBackends(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	limit, err := parseLimit(q)
	if err != nil {
		return err
	}

	view, err := s.viewServices(r)
	if err != nil {
		return err
	}
	backends, err := s.store.Backends(r.Context(), model.BackendFilter{
		Range:       window,
		Environment: q.Get("env"),
		Limit:       limit,
		// The scope is on the caller: a backend has no team, and what a scoped
		// caller may see of it is the traffic their own services send it.
		AllowedServices: view,
	})
	if err != nil {
		return err
	}
	if backends == nil {
		backends = []model.Backend{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"range":    window,
		"backends": backends,
	})
	return nil
}

// handleBackend is one backend: who calls it, and what they ask it to do.
func (s *Server) handleBackend(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}

	name := r.PathValue("name")
	if name == "" {
		return badRequest("name is required")
	}

	detail, err := s.store.BackendDetail(r.Context(), model.BackendFilter{
		Range:           window,
		Environment:     q.Get("env"),
		Name:            name,
		AllowedServices: principal(r).AllowedServices(),
	})
	if err != nil {
		return err
	}
	// Nothing called it in this window, or the name belongs to a service and
	// has a page of its own. Either way there is nothing here, and saying so is
	// better than an empty panel that looks like a broken one.
	if detail.Calls == 0 && len(detail.Statements) == 0 {
		return notFound("no backend named %q was called in this window", name)
	}

	writeJSON(w, http.StatusOK, detail)
	return nil
}

// handleTransactionDetail takes one transaction apart.
//
// Two answers, both from a sample of its traces: where the time goes, measured
// exclusively so the entry point does not top its own breakdown, and which
// traces are worth opening — the ones that failed and the ones that crawled.
//
// The sample size is in the answer. A breakdown over two hundred traces is a
// different claim from one over two, and a panel that does not say which is a
// panel people over-read.
func (s *Server) handleTransactionDetail(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}

	service := q.Get("service")
	name := q.Get("name")
	if service == "" || name == "" {
		return badRequest("service and name are required")
	}
	// The entry point is a service, so this is the ordinary service check. A
	// transaction crosses others, and what it says about them is what the
	// breakdown carries — see below.
	if err := requireServiceInScope(r, service); err != nil {
		return err
	}

	sample, err := parseInt(q, "sample")
	if err != nil {
		return err
	}

	detail, err := s.store.TransactionDetail(r.Context(), model.TransactionDetailFilter{
		Range:       window,
		Service:     service,
		Name:        name,
		Environment: q.Get("env"),
		Sample:      sample,
	})
	if err != nil {
		return err
	}

	// A breakdown names every service the transaction crossed, and a snapshot
	// lists them. A caller scoped to the entry point alone may know that their
	// checkout spends 400ms somewhere, and may not learn the name of the team
	// whose service it is spent in.
	redactTransactionDetail(&detail, principal(r).AllowedServices())
	if detail.Flow == nil {
		detail.Flow = []model.TransactionEdge{}
	}
	if detail.Errors == nil {
		detail.Errors = []model.ErrorClass{}
	}

	writeJSON(w, http.StatusOK, detail)
	return nil
}

// handleTransactionSeries is one transaction over time, graded bucket by
// bucket against its own baseline.
func (s *Server) handleTransactionSeries(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	step, err := stepFor(q, window)
	if err != nil {
		return err
	}
	if err := checkBuckets(window, step); err != nil {
		return err
	}

	service, name := q.Get("service"), q.Get("name")
	if service == "" || name == "" {
		return badRequest("service and name are required")
	}
	// The series is the entry point's own rollup — it names no other service,
	// so the entry point's scope is the whole check.
	if err := requireServiceInScope(r, service); err != nil {
		return err
	}

	thresholds, err := s.staticThresholds(r.Context())
	if err != nil {
		return err
	}
	series, err := s.store.TransactionSeries(r.Context(), model.TransactionSeriesFilter{
		Range: window, Service: service, Name: name, Environment: q.Get("env"), Step: step,
		Thresholds: model.ThresholdsFor(thresholds, service, name),
	})
	if err != nil {
		return err
	}
	if series.Points == nil {
		series.Points = []model.TransactionPoint{}
	}
	writeJSON(w, http.StatusOK, series)
	return nil
}

// redactTransactionDetail removes what a scoped caller may not see.
//
// A hotspot in a service out of scope is dropped rather than anonymised: a row
// saying "something you cannot see took 60% of this" is a better sentence than
// a named row, but it is still a claim about a service the caller was not
// given, and the shares of what is left still add up. Snapshots keep their
// trace ids — the trace endpoint applies its own scope check — and lose the
// service names they list.
func redactTransactionDetail(detail *model.TransactionDetail, allowed []string) {
	if allowed == nil {
		return
	}
	permitted := make(map[string]struct{}, len(allowed))
	for _, name := range allowed {
		permitted[name] = struct{}{}
	}

	hotspots := detail.Hotspots[:0]
	for _, hotspot := range detail.Hotspots {
		if _, ok := permitted[hotspot.Service]; ok {
			hotspots = append(hotspots, hotspot)
		}
	}
	detail.Hotspots = hotspots

	for i := range detail.Snapshots {
		kept := detail.Snapshots[i].Services[:0]
		for _, name := range detail.Snapshots[i].Services {
			if _, ok := permitted[name]; ok {
				kept = append(kept, name)
			}
		}
		detail.Snapshots[i].Services = kept
	}

	// A hop is kept only when both ends are the caller's: an edge into a
	// service they were not given names it. A backend is not a service and
	// carries no scope of its own — it is seen through its caller.
	flow := detail.Flow[:0]
	for _, edge := range detail.Flow {
		if _, ok := permitted[edge.From]; !ok {
			continue
		}
		if _, ok := permitted[edge.To]; !ok && !edge.Backend {
			continue
		}
		flow = append(flow, edge)
	}
	detail.Flow = flow

	errs := detail.Errors[:0]
	for _, class := range detail.Errors {
		if _, ok := permitted[class.Service]; ok {
			errs = append(errs, class)
		}
	}
	detail.Errors = errs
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
	order, err := model.ParseTraceOrder(q.Get("order"))
	if err != nil {
		return badRequest("order: %s", err)
	}

	if service := q.Get("service"); service != "" {
		if err := requireServiceInScope(r, service); err != nil {
			return err
		}
	}

	view, err := s.viewServices(r)
	if err != nil {
		return err
	}
	traces, err := s.store.Traces(r.Context(), model.TraceFilter{
		Range:           window,
		Service:         q.Get("service"),
		Operation:       q.Get("operation"),
		Environment:     q.Get("env"),
		MinDurationNS:   minDuration,
		Status:          status,
		Attributes:      attributePairs(q, "attr"),
		Keywords:        traceKeywords(q.Get("q")),
		Limit:           limit,
		Order:           order,
		AllowedServices: view,
	})
	if err != nil {
		return err
	}
	if traces == nil {
		traces = []model.TraceSummary{}
	}
	if allowed := principal(r).AllowedServices(); allowed != nil {
		for i := range traces {
			traces[i] = scopeTraceSummary(traces[i], allowed)
		}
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

	// The consumers of what this trace published are in traces of their own.
	// Finding them is a scan, and one that fails must not cost the reader the
	// trace they asked for: it is reported as unavailable instead, so the page
	// can say "could not look" rather than "nothing links here".
	window := model.TimeRange{From: trace.Start, To: trace.End.Add(model.LinkedFromWindow)}
	linked, err := s.store.LinkedFrom(r.Context(), id, window)
	if err != nil {
		s.logger.Warn("linked spans unavailable", "trace_id", id.String(), "err", err)
		trace.LinkedFromUnavailable = true
		linked = nil
	}
	if linked == nil {
		linked = []model.LinkedSpan{}
	}
	trace.LinkedFrom = linked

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
	// A list is one application's tiers, summed — the same sum as the
	// application's own numbers. Each must be the caller's: one outside the
	// scope is a 404, as a named service is, rather than a quietly smaller
	// line that would claim to be the whole application.
	var members []string
	if service == "" {
		for _, name := range strings.Split(q.Get("services"), ",") {
			if name = strings.TrimSpace(name); name == "" {
				continue
			}
			if err := requireServiceInScope(r, name); err != nil {
				return err
			}
			members = append(members, name)
		}
	}

	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	step, err := stepFor(q, window)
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
	// Every member was checked against the scope above, so the list replaces
	// it rather than being intersected with it.
	if members != nil {
		filter.AllowedServices = members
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

// traceKeywords splits the trace search box into words. Capped: each word is
// a scan of the window's spans.
func traceKeywords(raw string) []string {
	words := strings.Fields(raw)
	if len(words) > 5 {
		words = words[:5]
	}
	return words
}
