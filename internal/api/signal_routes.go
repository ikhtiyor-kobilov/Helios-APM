package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

/*
 * Logs and metrics over HTTP.
 *
 * Both are read through PermTelemetryRead rather than through permissions of
 * their own: a log line and a span from the same process are the same secret,
 * and a role that could read one but not the other would be a role nobody could
 * explain. Service scoping is the same rule as everywhere else — a caller who
 * may not see a service does not see its logs, its patterns or its metrics.
 */

const (
	// tailInterval is how often live tail polls for new lines. Faster than the
	// dashboard stream because a tail that lags by ten seconds is not a tail;
	// each poll is a bounded query over the last few seconds.
	tailInterval = 2 * time.Second
	// tailBacklog is how far back the first frame of a tail reaches, so a
	// reader sees context instead of an empty pane until something is logged.
	tailBacklog = 5 * time.Minute
	// maxTailLines bounds one tail frame. A service that logs a thousand lines
	// a second cannot be tailed line by line, and sending them all would only
	// move the failure into the browser.
	maxTailLines = 200
)

func (s *Server) signalRoutes(mux *http.ServeMux) {
	if s.logs != nil {
		s.route(mux, http.MethodGet, "/api/v1/logs", auth.PermTelemetryRead, s.handleLogs)
		s.route(mux, http.MethodGet, "/api/v1/logs/volume", auth.PermTelemetryRead, s.handleLogVolume)
		s.route(mux, http.MethodGet, "/api/v1/logs/patterns", auth.PermTelemetryRead, s.handleLogPatterns)
		s.route(mux, http.MethodGet, "/api/v1/logs/tail", auth.PermTelemetryRead, s.handleLogTail)
		s.route(mux, http.MethodGet, "/api/v1/logs/coverage", auth.PermTelemetryRead, s.handleLogCoverage)
		// A POST because it carries the line itself, stack trace and all,
		// not because it changes anything.
		s.route(mux, http.MethodPost, "/api/v1/logs/root-cause", auth.PermTelemetryRead, s.handleLogRootCause)
	}
	if s.metrics != nil {
		s.route(mux, http.MethodGet, "/api/v1/metrics/names", auth.PermTelemetryRead, s.handleMetricNames)
		s.route(mux, http.MethodGet, "/api/v1/metrics/series", auth.PermTelemetryRead, s.handleMetricSeries)
		s.route(mux, http.MethodGet, "/api/v1/metrics/query", auth.PermTelemetryRead, s.handleMetricQuery)
	}
}

// --- logs -------------------------------------------------------------------

// logCoverage is the part of the log store that says why a request has no
// log line. Optional: a store without it leaves the answer out.
type logCoverage interface {
	LogCoverage(ctx context.Context, services []string, window model.TimeRange) (map[string]model.FailureLogs, error)
}

// maxCoverageServices bounds one coverage question: a trace spans a handful.
const maxCoverageServices = 20

// handleLogCoverage answers, per service, whether it sent logs in the window
// and whether they carried trace ids. A trace with no log lines says which
// of its services sent none, which sent them without trace context, and
// which logged with it and wrote nothing in this request, rather than
// listing both possibilities.
func (s *Server) handleLogCoverage(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
	if err != nil {
		return err
	}
	services := q["service"]
	if len(services) == 0 || len(services) > maxCoverageServices {
		return badRequest("give 1 to %d service parameters", maxCoverageServices)
	}
	for _, service := range services {
		if err := requireServiceInScope(r, service); err != nil {
			return err
		}
	}
	coverage := map[string]model.FailureLogs{}
	if store, ok := s.logs.(logCoverage); ok {
		if coverage, err = store.LogCoverage(r.Context(), services, window); err != nil {
			return err
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"range": window, "coverage": coverage})
	return nil
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) error {
	view, err := s.viewServices(r)
	if err != nil {
		return err
	}
	filter, err := logFilter(r, s.now(), view)
	if err != nil {
		return err
	}

	lines, err := s.logs.Logs(r.Context(), filter)
	if err != nil {
		return err
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"range": filter.Range,
		"lines": lines,
	})
	return nil
}

func (s *Server) handleLogVolume(w http.ResponseWriter, r *http.Request) error {
	view, err := s.viewServices(r)
	if err != nil {
		return err
	}
	filter, err := logFilter(r, s.now(), view)
	if err != nil {
		return err
	}
	step, err := stepFor(r.URL.Query(), filter.Range)
	if err != nil {
		return err
	}
	if err := checkBuckets(filter.Range, step); err != nil {
		return err
	}

	volume, err := s.logs.LogVolume(r.Context(), filter, step)
	if err != nil {
		return err
	}

	writeJSON(w, http.StatusOK, volume)
	return nil
}

func (s *Server) handleLogPatterns(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	window, err := parseTimeRange(q, s.now())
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

	view, err := s.viewServices(r)
	if err != nil {
		return err
	}
	filter := model.LogPatternFilter{
		Range:           window,
		Service:         q.Get("service"),
		Environment:     q.Get("env"),
		Limit:           limit,
		AllowedServices: view,
	}
	if q.Get("new") == "true" {
		// The same day the investigation engine calls new, so the list and
		// the incident timeline agree about which lines are.
		filter.Lookback = newPatternLookback
	}
	patterns, err := s.logs.LogPatterns(r.Context(), filter)
	if err != nil {
		return err
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"range":    window,
		"patterns": patterns,
	})
	return nil
}

// handleLogTail streams new lines as they land.
//
// It polls with the same filter the stream view was opened with rather than
// subscribing to the pipeline: the API does not sit on the ingest path, and a
// two-second poll of an indexed window costs less than a fan-out from the
// collector to every open console would.
func (s *Server) handleLogTail(w http.ResponseWriter, r *http.Request) error {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return fmt.Errorf("api: live tail needs a response writer that can flush")
	}
	control := http.NewResponseController(w)

	view, err := s.viewServices(r)
	if err != nil {
		return err
	}
	filter, err := logFilter(r, s.now(), view)
	if err != nil {
		return err
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	if err := control.SetWriteDeadline(time.Time{}); err != nil {
		s.logger.Debug("tail: write deadline could not be cleared", "error", err)
	}

	out := &sse{w: w, flusher: flusher}
	out.event("hello", "", map[string]any{
		"now":              s.now(),
		"interval_seconds": int(tailInterval.Seconds()),
	})

	// The cursor starts a few minutes back so the pane opens with context, and
	// then only ever moves forward. Paging by timestamp rather than by offset
	// is what keeps a line from being sent twice when inserts arrive between
	// polls.
	cursor := s.now().Add(-tailBacklog)

	interval := s.streamEvery
	if interval <= 0 {
		interval = tailInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	beat := time.NewTicker(streamHeartbeat)
	defer beat.Stop()

	for {
		next := filter
		next.Since = cursor
		next.Before = time.Time{}
		next.Range = model.TimeRange{From: cursor, To: s.now().Add(time.Minute)}
		next.Limit = maxTailLines

		lines, err := s.logs.Logs(r.Context(), next)
		if err != nil {
			if r.Context().Err() != nil {
				return nil
			}
			s.logger.Warn("tail query failed", "error", err)
		} else if len(lines) > 0 {
			// Logs returns newest first; a tail reads oldest first.
			for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
				lines[i], lines[j] = lines[j], lines[i]
			}
			cursor = lines[len(lines)-1].Timestamp
			out.event("logs", "", map[string]any{
				"lines": lines,
				// A truncated frame is said out loud: a tail that silently
				// drops lines during a burst is a tail that lies about the
				// burst.
				"truncated": len(lines) == maxTailLines,
			})
		}

		select {
		case <-r.Context().Done():
			return nil
		case <-ticker.C:
		case <-beat.C:
			out.comment("heartbeat")
		}
	}
}

// newPatternLookback is how long a pattern must have been absent to be new.
const newPatternLookback = 24 * time.Hour

// logFilter reads the query string every log endpoint shares.
func logFilter(r *http.Request, now time.Time, allowed []string) (model.LogFilter, error) {
	q := r.URL.Query()

	window, err := parseTimeRange(q, now)
	if err != nil {
		return model.LogFilter{}, err
	}
	limit, err := parseLimit(q)
	if err != nil {
		return model.LogFilter{}, err
	}

	filter := model.LogFilter{
		Range:           window,
		Service:         q.Get("service"),
		Environment:     q.Get("env"),
		Search:          q.Get("q"),
		Limit:           limit,
		AllowedServices: allowed,
	}

	if filter.Service != "" {
		if err := requireServiceInScope(r, filter.Service); err != nil {
			return model.LogFilter{}, err
		}
	}

	if raw := q.Get("level"); raw != "" {
		severity, ok := model.SeverityFromLevel(raw)
		if !ok {
			return model.LogFilter{}, badRequest("level: %q is not one of trace, debug, info, warn, error, fatal", raw)
		}
		filter.MinSeverity = severity
	}

	if raw := q.Get("trace_id"); raw != "" {
		id, err := model.ParseTraceID(raw)
		if err != nil {
			return model.LogFilter{}, badRequest("trace_id: %s", err)
		}
		filter.TraceID = id
	}

	if raw := q.Get("span_id"); raw != "" {
		id, err := model.ParseSpanID(raw)
		if err != nil {
			return model.LogFilter{}, badRequest("span_id: %s", err)
		}
		filter.SpanID = id
	}

	if raw := q.Get("pattern"); raw != "" {
		// Decimal, and a string on the wire: a 64-bit hash does not survive a
		// round trip through a JavaScript number.
		hash, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return model.LogFilter{}, badRequest("pattern: %q is not a pattern hash", raw)
		}
		filter.PatternHash = hash
	}

	if raw := q.Get("before"); raw != "" {
		before, err := parseTime(raw)
		if err != nil {
			return model.LogFilter{}, badRequest("before: %s", err)
		}
		filter.Before = before
	}

	filter.Attributes = attributePairs(q, "attr")

	if raw := q.Get("query"); raw != "" {
		if err := mergeLogSearch(r, &filter, raw); err != nil {
			return model.LogFilter{}, err
		}
	}
	return filter, nil
}

// mergeLogSearch folds a typed search (model.LogSearch) into the filter the
// separate parameters built. A field given both ways must agree: a request
// for service a's lines that also says service:b has no answer, and picking
// one of them would answer a question nobody asked.
func mergeLogSearch(r *http.Request, filter *model.LogFilter, raw string) error {
	search, err := model.ParseLogSearch(raw)
	if err != nil {
		return badRequest("query: %s", err)
	}

	merge := func(dst *string, value, name string) error {
		if value == "" {
			return nil
		}
		if *dst != "" && *dst != value {
			return badRequest("query: %s:%s disagrees with %s=%s", name, value, name, *dst)
		}
		*dst = value
		return nil
	}
	if err := merge(&filter.Service, search.Service, "service"); err != nil {
		return err
	}
	if search.Service != "" {
		if err := requireServiceInScope(r, search.Service); err != nil {
			return err
		}
	}
	if err := merge(&filter.Environment, search.Environment, "env"); err != nil {
		return err
	}
	if search.MinSeverity != model.SeverityUnspecified {
		if filter.MinSeverity != model.SeverityUnspecified && filter.MinSeverity != search.MinSeverity {
			return badRequest("query: level disagrees with the level parameter")
		}
		filter.MinSeverity = search.MinSeverity
	}
	if !search.TraceID.IsZero() {
		if !filter.TraceID.IsZero() && filter.TraceID != search.TraceID {
			return badRequest("query: trace disagrees with trace_id")
		}
		filter.TraceID = search.TraceID
	}
	if !search.SpanID.IsZero() {
		if !filter.SpanID.IsZero() && filter.SpanID != search.SpanID {
			return badRequest("query: span disagrees with span_id")
		}
		filter.SpanID = search.SpanID
	}
	for key, value := range search.Attributes {
		if existing, ok := filter.Attributes[key]; ok && existing != value {
			return badRequest("query: @%s:%s disagrees with attr=%s=%s", key, value, key, existing)
		}
		if filter.Attributes == nil {
			filter.Attributes = map[string]string{}
		}
		filter.Attributes[key] = value
	}
	filter.ExcludeAttributes = search.ExcludeAttributes
	filter.Terms = search.Terms
	filter.Excludes = search.Excludes
	return nil
}

// attributePairs reads repeated key=value parameters, which is how a filter on
// an attribute is expressed without inventing a query language.
func attributePairs(q url.Values, key string) map[string]string {
	raw := q[key]
	if len(raw) == 0 {
		return nil
	}
	pairs := make(map[string]string, len(raw))
	for _, entry := range raw {
		name, value, ok := strings.Cut(entry, "=")
		if !ok || name == "" {
			continue
		}
		pairs[name] = value
	}
	if len(pairs) == 0 {
		return nil
	}
	return pairs
}

// --- metrics ----------------------------------------------------------------

func (s *Server) handleMetricNames(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	limit, err := parseLimit(q)
	if err != nil {
		return err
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
	names, err := s.metrics.MetricNames(r.Context(), model.MetricSeriesFilter{
		Search:          q.Get("q"),
		Service:         q.Get("service"),
		Limit:           limit,
		AllowedServices: view,
	})
	if err != nil {
		return err
	}

	writeJSON(w, http.StatusOK, map[string]any{"names": names})
	return nil
}

func (s *Server) handleMetricSeries(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	limit, err := parseLimit(q)
	if err != nil {
		return err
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
	series, err := s.metrics.MetricSeries(r.Context(), model.MetricSeriesFilter{
		Name:            q.Get("name"),
		Search:          q.Get("q"),
		Service:         q.Get("service"),
		Limit:           limit,
		AllowedServices: view,
	})
	if err != nil {
		return err
	}

	writeJSON(w, http.StatusOK, map[string]any{"series": series})
	return nil
}

func (s *Server) handleMetricQuery(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()

	name := q.Get("name")
	if name == "" {
		return badRequest("name is required: a chart has to be of something")
	}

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
	if service := q.Get("service"); service != "" {
		if err := requireServiceInScope(r, service); err != nil {
			return err
		}
	}

	aggregation := q.Get("agg")
	if aggregation == "" {
		aggregation = string(model.AggAvg)
	}
	if !model.ValidMetricAggregation(aggregation) {
		return badRequest("agg: %q is not one of avg, sum, min, max, quantile", aggregation)
	}

	quantile := 0.99
	if raw := q.Get("quantile"); raw != "" {
		parsed, err := strconv.ParseFloat(raw, 64)
		if err != nil || parsed <= 0 || parsed > 1 {
			return badRequest("quantile: %q is not a level between 0 and 1", raw)
		}
		quantile = parsed
	}

	maxSeries, err := parseInt(q, "max_series")
	if err != nil {
		return err
	}

	var groupBy []string
	if raw := q.Get("group_by"); raw != "" {
		for _, key := range strings.Split(raw, ",") {
			if key = strings.TrimSpace(key); key != "" {
				groupBy = append(groupBy, key)
			}
		}
	}

	view, err := s.viewServices(r)
	if err != nil {
		return err
	}
	result, err := s.metrics.Metric(r.Context(), model.MetricQuery{
		Range:           window,
		Name:            name,
		Service:         q.Get("service"),
		Environment:     q.Get("env"),
		Instance:        q.Get("instance"),
		Attributes:      attributePairs(q, "attr"),
		GroupBy:         groupBy,
		Aggregation:     model.MetricAggregation(aggregation),
		Quantile:        quantile,
		Step:            step,
		MaxSeries:       maxSeries,
		AllowedServices: view,
	})
	if err != nil {
		return err
	}

	writeJSON(w, http.StatusOK, result)
	return nil
}
