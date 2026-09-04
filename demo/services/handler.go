package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"net/http"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/helios-io/helios/demo/chaos"
)

// service serves one role.
type service struct {
	cfg      serviceConfig
	store    *store
	tracing  *tracing
	injector *chaos.Injector
	client   *http.Client
}

func newService(cfg serviceConfig, st *store, tr *tracing, inj *chaos.Injector) *service {
	return &service{
		cfg:      cfg,
		store:    st,
		tracing:  tr,
		injector: inj,
		client: &http.Client{
			// otelhttp propagates the trace context and creates the client
			// span; without it the graph would be a set of disconnected roots.
			Transport: otelhttp.NewTransport(
				&http.Transport{
					MaxIdleConns:        64,
					MaxIdleConnsPerHost: 16,
					IdleConnTimeout:     60 * time.Second,
				},
				otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string {
					return r.Method + " " + r.URL.Path
				}),
			),
			Timeout: 10 * time.Second,
		},
	}
}

// Handler builds the service's routes.
func (s *service) Handler() http.Handler {
	mux := http.NewServeMux()

	for _, endpoint := range s.cfg.Role.Endpoints {
		mux.Handle(endpoint.Path, s.endpointHandler(endpoint))
	}

	mux.HandleFunc("/chaos", s.handleChaos)
	mux.HandleFunc("/health", s.handleHealth)

	return otelhttp.NewHandler(mux, "",
		otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string {
			return r.Method + " " + r.URL.Path
		}),
		// The control endpoints are infrastructure, not traffic. Tracing them
		// would put the load generator's own polling into the service graph.
		otelhttp.WithFilter(func(r *http.Request) bool {
			return r.URL.Path != "/health" && r.URL.Path != "/chaos"
		}),
	)
}

func (s *service) endpointHandler(e Endpoint) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != e.Method {
			w.Header().Set("Allow", e.Method)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		ctx := r.Context()
		span := trace.SpanFromContext(ctx)
		// http.route keeps the operation name stable and low-cardinality. The
		// otelhttp helper that used to set it was removed in v0.71.0, so the
		// handler sets it directly.
		span.SetAttributes(
			attribute.String("http.route", e.Path),
			attribute.String("http.request.method", e.Method),
		)

		decision := s.injector.Decide()
		if decision.Unavailable {
			span.SetAttributes(attribute.Bool("helios.chaos.unavailable", true))
			span.SetStatus(codes.Error, "service unavailable")
			// ctx, not context.Background(): the log bridge reads the trace
			// context off it, and that is what puts this line inside the span
			// on the trace page.
			slog.ErrorContext(ctx, "refusing request: dependency unavailable", "route", e.Path)
			http.Error(w, "service unavailable", http.StatusServiceUnavailable)
			return
		}
		if decision.Delay > 0 {
			span.SetAttributes(attribute.Int64("helios.chaos.delay_ms", decision.Delay.Milliseconds()))
			slog.WarnContext(ctx, "request delayed by backpressure",
				"route", e.Path, "delay_ms", decision.Delay.Milliseconds())
			sleep(ctx, decision.Delay)
		}

		// The service's own work, before anything downstream.
		sleep(ctx, jitter(e.BaseLatency, e.Jitter))

		if err := s.runEndpoint(ctx, e); err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
			slog.ErrorContext(ctx, "downstream call failed", "route", e.Path, "error", err)
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}

		if decision.Fail {
			err := fmt.Errorf("%s failed to process the request", s.cfg.Role.Name)
			span.SetAttributes(attribute.Bool("helios.chaos.injected_error", true))
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
			// A digit in the message on purpose: the pattern view is supposed
			// to collapse these into one shape, and a demo that never varies
			// would not prove it.
			slog.ErrorContext(ctx, fmt.Sprintf("request %d failed to process", rand.Int63n(100000)),
				"route", e.Path)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		span.SetStatus(codes.Ok, "")
		slog.InfoContext(ctx, "request served", "route", e.Path, "version", s.tracing.Version())
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"service": s.cfg.Role.Name,
			"version": s.tracing.Version(),
			"status":  "ok",
		})
	}
}

// runEndpoint performs the declared work: queries, cache reads, downstream
// calls and publishes, in that order.
func (s *service) runEndpoint(ctx context.Context, e Endpoint) error {
	for _, q := range e.Queries {
		if err := s.store.Query(ctx, q); err != nil {
			return err
		}
	}
	for _, op := range e.CacheOps {
		if err := s.store.Cache(ctx, op); err != nil {
			return err
		}
	}
	for _, call := range e.Calls {
		if call.Probability < 1 && rand.Float64() > call.Probability {
			continue
		}
		if err := s.call(ctx, call); err != nil {
			return err
		}
	}
	if e.Publish != "" {
		s.store.Publish(ctx, e.Publish)
	}
	return nil
}

func (s *service) call(ctx context.Context, call Downstream) error {
	base, ok := s.cfg.Peers[call.Service]
	if !ok {
		return fmt.Errorf("no address configured for %s", call.Service)
	}

	req, err := http.NewRequestWithContext(ctx, call.Method, base+call.Path, nil)
	if err != nil {
		return fmt.Errorf("build request to %s: %w", call.Service, err)
	}
	// peer.service is what lets the service graph name the callee even when the
	// request fails before a response carries any identity.
	req.Header.Set("X-Helios-Peer-Service", call.Service)

	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("call %s: %w", call.Service, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	if resp.StatusCode >= 500 {
		return fmt.Errorf("%s returned %d", call.Service, resp.StatusCode)
	}
	return nil
}

func (s *service) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":  "ok",
		"service": s.cfg.Role.Name,
		"version": s.tracing.Version(),
		"chaos":   s.injector.Profile(),
	})
}

// handleChaos reads or sets this service's failure profile. The console drives
// scenarios through it.
func (s *service) handleChaos(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.injector.Profile())

	case http.MethodPost, http.MethodPut:
		var profile chaos.Profile
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&profile); err != nil {
			http.Error(w, "invalid profile: "+err.Error(), http.StatusBadRequest)
			return
		}
		if err := s.injector.Set(profile); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// A profile that names a version is a simulated deploy: rebuild the
		// tracer so subsequent spans really carry it.
		if profile.Version != "" {
			if err := s.tracing.SetVersion(r.Context(), profile.Version); err != nil {
				http.Error(w, "apply version: "+err.Error(), http.StatusInternalServerError)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"applied": profile,
			"version": s.tracing.Version(),
		})

	case http.MethodDelete:
		s.injector.Clear()
		if err := s.tracing.SetVersion(r.Context(), s.cfg.Role.Version); err != nil {
			http.Error(w, "restore version: "+err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)

	default:
		w.Header().Set("Allow", "GET, POST, PUT, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// jitter spreads a base duration so latency histograms are not a single spike.
func jitter(base, spread time.Duration) time.Duration {
	if spread <= 0 {
		return base
	}
	d := base + time.Duration(rand.Int63n(int64(spread)))
	if d < 0 {
		return 0
	}
	return d
}

// sleep waits, but gives up if the caller has already gone away.
func sleep(ctx context.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}
