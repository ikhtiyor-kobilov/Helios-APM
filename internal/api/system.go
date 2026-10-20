package api

import (
	"context"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/notify"
	"github.com/helios-io/helios/internal/telemetry"
)

// routeStats is what this process has answered, route by route, since it
// started: how often, how often with a 5xx, how long on average and at worst.
//
// Keyed by the registered pattern, never by the URL, so the map is as big as
// the route table and no bigger: a scan of random paths cannot grow it.
// Streams are counted separately as open connections, because a stream's
// "duration" is how long somebody kept a tab open, and averaging that in
// would make every other route look slow.
type routeStats struct {
	mu     sync.Mutex
	routes map[string]*routeStat

	activeStreams atomic.Int64
	openedStreams atomic.Uint64
}

type routeStat struct {
	count, errors, clientErrors uint64
	total, max                  time.Duration
}

// streamingRoutes hold the connection open; they are gauged, not timed.
var streamingRoutes = map[string]bool{
	"GET /api/v1/stream":    true,
	"GET /api/v1/logs/tail": true,
}

func newRouteStats() *routeStats { return &routeStats{routes: map[string]*routeStat{}} }

// measure wraps one route's handler.
func (s *routeStats) measure(route string, next http.Handler) http.Handler {
	if streamingRoutes[route] {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.activeStreams.Add(1)
			s.openedStreams.Add(1)
			defer s.activeStreams.Add(-1)
			next.ServeHTTP(w, r)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		took := time.Since(started)

		s.mu.Lock()
		defer s.mu.Unlock()
		stat, ok := s.routes[route]
		if !ok {
			stat = &routeStat{}
			s.routes[route] = stat
		}
		stat.count++
		stat.total += took
		stat.max = max(stat.max, took)
		switch {
		case rec.status >= 500:
			stat.errors++
		case rec.status >= 400:
			stat.clientErrors++
		}
	})
}

type routeSummary struct {
	Route        string  `json:"route"`
	Count        uint64  `json:"count"`
	Errors       uint64  `json:"errors"`
	ClientErrors uint64  `json:"client_errors"`
	MeanMS       float64 `json:"mean_ms"`
	MaxMS        float64 `json:"max_ms"`
}

// snapshot is every route that has been called, slowest on average first.
func (s *routeStats) snapshot() []routeSummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]routeSummary, 0, len(s.routes))
	for route, stat := range s.routes {
		out = append(out, routeSummary{
			Route: route, Count: stat.count, Errors: stat.errors, ClientErrors: stat.clientErrors,
			MeanMS: ms(stat.total / time.Duration(stat.count)), MaxMS: ms(stat.max),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].MeanMS > out[j].MeanMS })
	return out
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// deliverySummary is the notification queue from its receipts: how many of
// the recent deliveries failed, and when the last one did.
type deliverySummary struct {
	Recent      int        `json:"recent"`
	Failed      int        `json:"failed"`
	LastFailure *time.Time `json:"last_failure,omitempty"`
	LastError   string     `json:"last_error,omitempty"`
}

// handleSystem is HELIOS's account of itself: is it ready, are its loops
// succeeding, how full is its storage, how busy is its control plane, how
// fast is its API.
//
// Each part is read on its own and a failing one costs only its section: a
// health page that goes blank when ClickHouse is down is a health page that
// is blank exactly when it is needed. A part's error is a fixed sentence, the
// driver's goes to the log.
func (s *Server) handleSystem(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	out := map[string]any{
		"version":    s.version,
		"started_at": s.startedAt,
		"now":        s.now(),
		"ready":      s.readiness(ctx),
		"workers":    s.workers.Snapshot(),
		"api": map[string]any{
			"routes":         s.routeStats.snapshot(),
			"active_streams": s.routeStats.activeStreams.Load(),
			"opened_streams": s.routeStats.openedStreams.Load(),
		},
	}
	if s.workers == nil {
		out["workers"] = []telemetry.WorkerStatus{}
	}

	section := func(name string, read func(context.Context) (any, error)) {
		value, err := read(ctx)
		if err != nil {
			s.logger.Warn("system health: section unavailable", "section", name, "error", err)
			out[name+"_error"] = name + " could not be read"
			return
		}
		out[name] = value
	}
	if s.storageStats != nil {
		section("storage", func(ctx context.Context) (any, error) { return s.storageStats(ctx) })
	}
	if s.controlPlaneStats != nil {
		section("control_plane", func(ctx context.Context) (any, error) { return s.controlPlaneStats(ctx) })
	}
	if s.alerts != nil {
		section("notifications", func(ctx context.Context) (any, error) {
			deliveries, err := s.alerts.Deliveries(ctx, 200)
			if err != nil {
				return nil, err
			}
			summary := deliverySummary{Recent: len(deliveries)}
			for _, d := range deliveries {
				if d.Status != notify.StatusFailed {
					continue
				}
				summary.Failed++
				if summary.LastFailure == nil || d.CreatedAt.After(*summary.LastFailure) {
					at := d.CreatedAt
					summary.LastFailure, summary.LastError = &at, d.LastError
				}
			}
			return summary, nil
		})
	}

	writeJSON(w, http.StatusOK, out)
	return nil
}

func (s *Server) systemRoutes(mux *http.ServeMux) {
	s.route(mux, http.MethodGet, "/api/v1/system", auth.PermSettingsRead, s.handleSystem)
}
