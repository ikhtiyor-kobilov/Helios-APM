// Package api serves the HELIOS read API over HTTP.
//
// Transport is REST and JSON. The console is the only consumer, and a
// developer being able to curl an endpoint during an incident is worth more
// than the bytes a binary protocol would save.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/helios-io/helios/internal/model"
)

// Store is the read side the API depends on.
//
// It is declared here rather than in the storage package so the handlers can be
// exercised against a fake; the ClickHouse implementation satisfies it without
// knowing this interface exists.
type Store interface {
	Services(ctx context.Context, f model.ServiceFilter) ([]model.ServiceSummary, error)
	Service(ctx context.Context, name string, f model.ServiceFilter) (model.ServiceDetail, error)
	Topology(ctx context.Context, f model.TopologyFilter) (model.Topology, error)
	Traces(ctx context.Context, f model.TraceFilter) ([]model.TraceSummary, error)
	Trace(ctx context.Context, id model.TraceID) (model.Trace, error)
	RED(ctx context.Context, f model.REDFilter) (model.REDSeries, error)
}

// Analyzer answers "why" for one symptom. It is an interface here for the same
// reason Store is: the handler is HTTP logic and is tested without one.
//
// It is optional. Root cause analysis reads the change log, which lives in the
// control plane, and the API is expected to serve the span store even when the
// control plane is unreachable.
type Analyzer interface {
	Analyze(ctx context.Context, req model.RCARequest) (model.RCAResult, error)
}

// Options configures a Server.
type Options struct {
	Store       Store
	RCA         Analyzer
	Logger      *slog.Logger
	CORSOrigins []string
	Version     string
	// Now is injectable so a test can assert the default time window instead
	// of guessing at it.
	Now func() time.Time
}

// Server routes and serves the API.
type Server struct {
	store   Store
	rca     Analyzer
	logger  *slog.Logger
	version string
	now     func() time.Time
	origins map[string]struct{}
	// anyOrigin is set by the "*" entry in the allow-list: every Origin is
	// echoed back. It is how the API is published on an address nobody knew at
	// configuration time — a DHCP lease, a container host, a machine reached by
	// a different IP from every network — without an allow-list entry per
	// address.
	anyOrigin bool
	handler   http.Handler
}

func NewServer(opts Options) (*Server, error) {
	if opts.Store == nil {
		return nil, errors.New("api: Server requires a Store")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}

	s := &Server{
		store:   opts.Store,
		rca:     opts.RCA,
		logger:  opts.Logger,
		version: opts.Version,
		now:     func() time.Time { return opts.Now().UTC() },
		origins: make(map[string]struct{}, len(opts.CORSOrigins)),
	}
	for _, origin := range opts.CORSOrigins {
		if origin == originWildcard {
			s.anyOrigin = true
			continue
		}
		s.origins[origin] = struct{}{}
	}

	s.handler = s.recover(s.logRequests(s.cors(s.routes())))
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	s.route(mux, http.MethodGet, "/api/v1/health", s.handleHealth)
	s.route(mux, http.MethodGet, "/api/v1/services", s.handleServices)
	s.route(mux, http.MethodGet, "/api/v1/services/{name}", s.handleService)
	s.route(mux, http.MethodGet, "/api/v1/topology", s.handleTopology)
	s.route(mux, http.MethodGet, "/api/v1/traces", s.handleTraces)
	s.route(mux, http.MethodGet, "/api/v1/traces/{id}", s.handleTrace)
	s.route(mux, http.MethodGet, "/api/v1/metrics/red", s.handleRED)
	s.route(mux, http.MethodPost, "/api/v1/rca", s.handleRCA)

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, codeNotFound, "no such endpoint: "+r.URL.Path)
	})

	return mux
}

// route registers a handler for one method and, on the same path, a handler
// for every other method.
//
// The second registration is what keeps a wrong method a 405: without it the
// catch-all below would claim the request and report the path as missing, when
// the path is right and only the verb is wrong.
func (s *Server) route(mux *http.ServeMux, method, pattern string, h handlerFunc) {
	mux.Handle(method+" "+pattern, s.handle(h))
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", method)
		writeError(w, http.StatusMethodNotAllowed, codeMethodNotAllowed,
			r.Method+" is not allowed on "+pattern)
	})
}

// handlerFunc lets a handler return an error instead of writing one, so the
// mapping from failure to status code lives in exactly one place.
type handlerFunc func(http.ResponseWriter, *http.Request) error

func (s *Server) handle(h handlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := h(w, r); err != nil {
			s.respondError(w, r, err)
		}
	}
}

// --- middleware -------------------------------------------------------------

// originWildcard is the allow-list entry that accepts whatever Origin the
// browser sends.
const originWildcard = "*"

// cors answers preflight requests and echoes the origins that were configured,
// or any origin at all when the allow-list holds "*".
//
// The origin is echoed rather than answered with a literal "*", in the wildcard
// case too, so a browser will send credentials once the console needs them: a
// literal "*" is rejected on a credentialed request.
func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if _, ok := s.origins[origin]; (ok || s.anyOrigin) && origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Add("Vary", "Origin")
		}

		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.Header().Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// statusRecorder remembers what was sent so the access log can report it.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *statusRecorder) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}

		next.ServeHTTP(rec, r)

		// Query strings carry service and operation names, which are the whole
		// point of an access log here.
		s.logger.Debug("request",
			"method", r.Method,
			"path", r.URL.Path,
			"query", r.URL.RawQuery,
			"status", rec.status,
			"duration", time.Since(started))
	})
}

// recover keeps one bad request from taking the API process with it. An
// observability platform that dies on a malformed query is not one anyone can
// use during an incident.
func (s *Server) recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if p := recover(); p != nil {
				s.logger.Error("handler panicked",
					"method", r.Method, "path", r.URL.Path, "panic", p)
				writeError(w, http.StatusInternalServerError, codeInternal,
					"the request could not be completed")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
