package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"sync"
	"time"
)

// Sampling is whether the collector thins traces, and how much of what no
// policy claims it keeps. Rollups count every span either way (migration
// 017); what it changes is how many raw traces there are to open.
type Sampling struct {
	Enabled     bool    `json:"enabled"`
	Probability float64 `json:"probability,omitempty"`
}

// ReadinessCheck is one dependency the API cannot serve without.
type ReadinessCheck struct {
	Name  string
	Check func(context.Context) error
}

// readinessTimeout bounds each check. A dependency that does not answer in
// this long is down as far as a load balancer is concerned, and a probe that
// hangs is worse than one that fails: the orchestrator's own timeout would
// fire first and report nothing about which dependency it was.
const readinessTimeout = 2 * time.Second

type readinessResult struct {
	Name      string  `json:"name"`
	OK        bool    `json:"ok"`
	LatencyMS float64 `json:"latency_ms"`
	Error     string  `json:"error,omitempty"`
}

// handleReady answers whether this process can serve, dependency by
// dependency.
//
// It is a separate route from /health on purpose. /health is liveness — the
// process is up — and is what the container healthcheck restarts on; tying it
// to ClickHouse would turn a thirty-second ClickHouse restart into an API
// restart loop. /ready is what a load balancer routes on and what an outside
// monitor watches. The driver's error is logged, not returned: it names hosts
// and ports, and this route is public.
func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) error {
	results := s.readiness(r.Context())
	status, code := "ok", http.StatusOK
	for _, result := range results {
		if !result.OK {
			status, code = "unavailable", http.StatusServiceUnavailable
		}
	}
	writeJSON(w, code, map[string]any{"status": status, "version": s.version, "checks": results})
	return nil
}

// readiness runs every check at once, each under its own timeout.
func (s *Server) readiness(ctx context.Context) []readinessResult {
	results := make([]readinessResult, len(s.readyChecks))
	var wg sync.WaitGroup
	for i, check := range s.readyChecks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// The clock starts before the deadline, so a check that timed
			// out never reads shorter than readinessTimeout.
			started := time.Now()
			checkCtx, cancel := context.WithTimeout(ctx, readinessTimeout)
			defer cancel()
			err := check.Check(checkCtx)
			results[i] = readinessResult{Name: check.Name, OK: err == nil, LatencyMS: float64(time.Since(started).Microseconds()) / 1000}
			if err != nil {
				results[i].Error = "did not answer"
				s.logger.Warn("readiness check failed", "check", check.Name, "error", err)
			}
		}()
	}
	wg.Wait()
	return results
}

// requestIDHeader names the id on both the request and the response.
const requestIDHeader = "X-Request-ID"

// requestID gives every request an id, on the response header and — through
// writeError — in every error body, so a message somebody pastes into a chat
// is one search away from its line in the server log.
//
// A caller's own id is kept when it is a plain short token, so a request that
// came through a gateway reads as one request in both logs. Anything else is
// replaced rather than echoed: the header is caller input, and it ends up in
// a log line and a response.
func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(requestIDHeader)
		if !plainToken(id) {
			id = newRequestID()
		}
		w.Header().Set(requestIDHeader, id)
		next.ServeHTTP(w, r)
	})
}

func plainToken(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, c := range id {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
		default:
			return false
		}
	}
	return true
}

func newRequestID() string {
	var b [12]byte
	// crypto/rand.Read does not fail on any platform Go supports.
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
