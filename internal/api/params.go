package api

import (
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/helios-io/helios/internal/model"
)

const (
	// defaultWindow is what the console shows when it asks for no range.
	defaultWindow = 15 * time.Minute
	// maxWindow matches the span TTL. A wider range cannot return more data,
	// but it can make ClickHouse read every partition to prove it.
	maxWindow = 7 * 24 * time.Hour

	defaultStep = time.Minute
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
	return model.ServiceFilter{Range: window, Environment: q.Get("env")}, nil
}
