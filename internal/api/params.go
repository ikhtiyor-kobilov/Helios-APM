package api

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/sirius-io/sirius/internal/model"
)

const (
	// defaultWindow is what the console shows when it asks for no range.
	defaultWindow = 15 * time.Minute
	// maxWindow matches the span TTL. A wider range cannot return more data,
	// but it can make ClickHouse read every partition to prove it.
	maxWindow = 7 * 24 * time.Hour

	defaultStep = time.Minute

	// maxLimit bounds a list endpoint. A console shows tens of rows; anything
	// past this is a mistake or a scraper, and either way it is a query that
	// reads far more of ClickHouse than the answer justifies.
	maxLimit = 1000

	// maxSeriesBuckets bounds a time series. A week at one-second resolution is
	// 604 800 points: nothing can draw it, nobody can read it, and ClickHouse
	// would group every span in retention to produce it. The caller is told to
	// widen the step rather than being handed a truncated series, because a
	// silently coarsened chart is a wrong chart.
	maxSeriesBuckets = 5000
)

// parseTimeRange reads from/to, filling in whatever was not given.
//
// Both accept RFC 3339 or a Unix timestamp in seconds, because a console sends
// the first and a shell script sends the second.
func parseTimeRange(q url.Values, now time.Time) (model.TimeRange, error) {
	to := now
	if raw := q.Get("to"); raw != "" {
		parsed, err := parseTime(raw)
		if err != nil {
			return model.TimeRange{}, badRequest("to: %s", err)
		}
		to = parsed
	}

	from := to.Add(-defaultWindow)
	if raw := q.Get("from"); raw != "" {
		parsed, err := parseTime(raw)
		if err != nil {
			return model.TimeRange{}, badRequest("from: %s", err)
		}
		from = parsed
	}

	r := model.TimeRange{From: from, To: to}
	switch d := r.Duration(); {
	case d == 0:
		return model.TimeRange{}, badRequest("from must be before to")
	case d > maxWindow:
		return model.TimeRange{}, badRequest("range of %s exceeds the %s retention window", d, maxWindow)
	}
	return r, nil
}

func parseTime(raw string) (time.Time, error) {
	if secs, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return time.Unix(secs, 0).UTC(), nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, badRequest("%q is neither RFC 3339 nor a Unix timestamp", raw)
	}
	return t.UTC(), nil
}

func parseUint(q url.Values, key string) (uint64, error) {
	raw := q.Get(key)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, badRequest("%s: %q is not a non-negative integer", key, raw)
	}
	return n, nil
}

func parseInt(q url.Values, key string) (int, error) {
	raw := q.Get(key)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, badRequest("%s: %q is not an integer", key, raw)
	}
	if n < 0 {
		return 0, badRequest("%s must not be negative", key)
	}
	return n, nil
}

// parseLimit reads a row limit and refuses one past the cap. Zero means the
// store's own default, which is why an absent limit is not an error.
func parseLimit(q url.Values) (int, error) {
	limit, err := parseInt(q, "limit")
	if err != nil {
		return 0, err
	}
	if limit > maxLimit {
		return 0, badRequest("limit: %d exceeds the maximum of %d", limit, maxLimit)
	}
	return limit, nil
}

// checkBuckets rejects a window and step that would produce a series nothing
// can use, naming the knob that fixes it.
func checkBuckets(window model.TimeRange, step time.Duration) error {
	if step <= 0 {
		return badRequest("step must be positive")
	}
	if buckets := int64(window.Duration() / step); buckets > maxSeriesBuckets {
		return badRequest("step of %s over %s is %d points, more than the %d maximum: widen the step",
			step, window.Duration(), buckets, maxSeriesBuckets)
	}
	return nil
}

// niceSteps are the widths a step left to the server is chosen from.
var niceSteps = []time.Duration{
	time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute,
	time.Hour, 2 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour,
}

// autoStepBuckets is how many points a step the caller left out may make:
// a minute a point for a day, and wider beyond.
const autoStepBuckets = 1440

// stepFor is the request's step, or with none given, the default minute
// widened to the first nice width that keeps the window within
// autoStepBuckets. Production: the logs page sent no step over seven days,
// the minute made 10080 points and the chart failed with "widen the step".
func stepFor(q url.Values, window model.TimeRange) (time.Duration, error) {
	if q.Get("step") != "" {
		return parseStep(q)
	}
	for _, step := range niceSteps {
		if int64(window.Duration()/step) <= autoStepBuckets {
			return step, nil
		}
	}
	return niceSteps[len(niceSteps)-1], nil
}

func parseStep(q url.Values) (time.Duration, error) {
	raw := q.Get("step")
	if raw == "" {
		return defaultStep, nil
	}
	// A bare number is seconds; anything else is a Go duration.
	if secs, err := strconv.Atoi(raw); err == nil {
		if secs <= 0 {
			return 0, badRequest("step must be positive")
		}
		return time.Duration(secs) * time.Second, nil
	}
	step, err := time.ParseDuration(raw)
	if err != nil {
		return 0, badRequest("step: %q is not a duration", raw)
	}
	if step <= 0 {
		return 0, badRequest("step must be positive")
	}
	return step, nil
}

func parseStatus(q url.Values) (string, error) {
	switch s := q.Get("status"); s {
	case model.StatusFilterAny, model.StatusFilterError, model.StatusFilterOK:
		return s, nil
	default:
		return "", badRequest("status: %q is not one of error, ok", s)
	}
}

// parseSpanKind validates the kind before it reaches the query, so a typo is a
// 400 rather than a silently empty chart.
func parseSpanKind(q url.Values) (string, error) {
	raw := q.Get("kind")
	if raw == "" {
		return "", nil
	}
	for k := model.KindUnspecified; k <= model.KindConsumer; k++ {
		if k.String() == raw {
			return raw, nil
		}
	}
	return "", badRequest("kind: %q is not a span kind", raw)
}

func serviceFilter(r *http.Request, now time.Time) (model.ServiceFilter, error) {
	q := r.URL.Query()
	window, err := parseTimeRange(q, now)
	if err != nil {
		return model.ServiceFilter{}, err
	}
	return model.ServiceFilter{
		Range:           window,
		Environment:     q.Get("env"),
		AllowedServices: principal(r).AllowedServices(),
	}, nil
}

// requireServiceInScope refuses a request that names a service the caller may
// not see.
//
// It answers 404 rather than 403 for the same reason a foreign session id
// does: telling somebody that a service exists but is not theirs is telling
// them it exists.
func requireServiceInScope(r *http.Request, name string) error {
	allowed := principal(r).AllowedServices()
	if allowed == nil {
		return nil
	}
	for _, s := range allowed {
		if s == name {
			return nil
		}
	}
	return notFound("no such service: %s", name)
}

// scopeTraceSummary leaves out of a trace's one-line account the services the
// caller may not see. A trace often starts in one of those: its root is then
// empty, which the console says in words, rather than a name that is not theirs.
func scopeTraceSummary(summary model.TraceSummary, allowed []string) model.TraceSummary {
	services := make([]string, 0, len(summary.Services))
	for _, name := range summary.Services {
		if slices.Contains(allowed, name) {
			services = append(services, name)
		}
	}
	summary.Services = services
	if !slices.Contains(allowed, summary.RootService) {
		summary.RootService, summary.RootOperation = "", ""
	}
	return summary
}

// scopeTrace removes the spans of services the caller may not see.
//
// The second return is false when nothing is left to show, which the handler
// reports as a missing trace: a caller who may see none of a trace's services
// has no business knowing the trace id was real.
func scopeTrace(trace model.Trace, allowed []string) (model.Trace, bool) {
	permitted := make(map[string]struct{}, len(allowed))
	for _, name := range allowed {
		permitted[name] = struct{}{}
	}

	spans := make([]model.TraceSpan, 0, len(trace.Spans))
	for _, span := range trace.Spans {
		if _, ok := permitted[span.Service]; ok {
			spans = append(spans, span)
		}
	}
	if len(spans) == 0 {
		return model.Trace{}, false
	}

	// The summary is recomputed from what is left rather than kept, so the
	// span count and the service list describe the response instead of the
	// trace the caller was not shown.
	// A linking span names its service, and a service the caller may not see
	// is not shown by way of the trace that caused it either.
	linked := make([]model.LinkedSpan, 0, len(trace.LinkedFrom))
	for _, span := range trace.LinkedFrom {
		if _, ok := permitted[span.Service]; ok {
			linked = append(linked, span)
		}
	}

	trace.Spans = spans
	trace.LinkedFrom = linked
	trace.TraceSummary = scopeTraceSummary(trace.TraceSummary, allowed)
	trace.SpanCount = uint64(len(spans))

	var errorCount uint64
	for _, span := range spans {
		if span.Status == model.StatusError.String() {
			errorCount++
		}
	}
	trace.ErrorCount = errorCount

	return trace, true
}
