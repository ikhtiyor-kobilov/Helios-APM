package ingest

import (
	"context"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/otlp"
)

// Resolver turns a credential into a principal. auth.Authenticator implements
// it; it is an interface here so the guard is tested without a database.
type Resolver interface {
	Resolve(ctx context.Context, credential string, viaCookie bool) (*auth.Principal, error)
}

// observer is the half of Recorder the guard needs.
type observer interface {
	Record(ev Event)
}

// GuardOptions configures the ingest guard.
type GuardOptions struct {
	Resolver Resolver
	Recorder observer
	// Quotas enforces the per-key limits. Nil turns quotas off entirely, which
	// is what an instance with no control plane gets: a limit that cannot be
	// read is not a limit that can be applied.
	Quotas *Limiter
	// Required makes a valid ingest key mandatory. With it off, anonymous
	// requests are still accepted — which is what an existing installation
	// upgrading into this phase relies on.
	Required bool
	Logger   *slog.Logger
}

// APIKeyHeader is the alternative to Authorization.
//
// Both exist because OTLP exporters differ: the OpenTelemetry SDKs pass
// arbitrary headers through OTEL_EXPORTER_OTLP_HEADERS, while some agents and
// sidecars only know how to set a bearer token.
const APIKeyHeader = "X-Helios-Api-Key"

// Guard enforces the ingest credential and records the outcome.
//
// A credential that is present is always checked, even when Required is off:
// accepting a wrong key silently is what makes "no data" unexplainable, which
// is the failure this whole package exists to remove.
func Guard(next http.Handler, opts GuardOptions) http.Handler {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		credential := ingestCredential(r)
		prefix, looksLikeKey := auth.ParseAPIKey(credential)

		if credential == "" {
			if !opts.Required {
				next.ServeHTTP(w, r)
				return
			}
			reject(w, r, opts, logger, http.StatusUnauthorized, "",
				"no API key: set OTEL_EXPORTER_OTLP_HEADERS=Authorization=Bearer <key>")
			return
		}
		if opts.Resolver == nil {
			// Configured to demand a key with nothing able to check one. Failing
			// closed is the only safe reading of that.
			reject(w, r, opts, logger, http.StatusServiceUnavailable, prefix,
				"the control plane is unavailable, so keys cannot be verified")
			return
		}
		if !looksLikeKey {
			reject(w, r, opts, logger, http.StatusUnauthorized, "",
				"the credential is not a HELIOS API key")
			return
		}

		principal, err := opts.Resolver.Resolve(r.Context(), credential, false)
		if err != nil || principal == nil {
			reject(w, r, opts, logger, http.StatusUnauthorized, prefix,
				"the key is unknown, revoked or expired")
			return
		}
		if !principal.Can(auth.PermIngestWrite) {
			// A real key without the scope. 403 rather than 401: retrying with
			// the same credential will never work, and the message says why.
			reject(w, r, opts, logger, http.StatusForbidden, prefix,
				"the key does not carry the ingest scope")
			return
		}

		// Charged before the body is read. The point of a quota is to stop the
		// work, not to measure it, and ContentLength is what the sender
		// declared — which is also what it would have cost to decode.
		if decision := opts.Quotas.Allow(prefix, principal.Quota, r.ContentLength); !decision.Allowed {
			throttle(w, r, opts, logger, prefix, decision)
			return
		}

		next.ServeHTTP(w, r.WithContext(otlp.WithKeyPrefix(r.Context(), prefix)))
	})
}

// ingestCredential reads the key from either header it may arrive in.
func ingestCredential(r *http.Request) string {
	if v := strings.TrimSpace(r.Header.Get(APIKeyHeader)); v != "" {
		return v
	}
	const bearer = "Bearer "
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, bearer) {
		return strings.TrimSpace(strings.TrimPrefix(h, bearer))
	}
	return ""
}

// throttle refuses a request that is over its key's quota.
//
// 429 with a Retry-After rather than 503: the exporter is being asked to slow
// down, not told the collector is broken, and every OTLP SDK already backs off
// on a 429 without being reconfigured.
func throttle(w http.ResponseWriter, r *http.Request, opts GuardOptions, logger *slog.Logger, prefix string, decision Decision) {
	if opts.Recorder != nil {
		opts.Recorder.Record(Event{
			KeyPrefix: prefix, Outcome: OutcomeQuotaRejected, Count: 1, Detail: decision.Reason,
		})
	}
	seconds := int(math.Ceil(decision.RetryAfter.Seconds()))
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	logger.Warn("ingest request throttled",
		"key_prefix", prefix, "reason", decision.Reason, "retry_after_s", seconds, "remote", r.RemoteAddr)
	http.Error(w, decision.Reason, http.StatusTooManyRequests)
}

func reject(w http.ResponseWriter, r *http.Request, opts GuardOptions, logger *slog.Logger, status int, prefix, detail string) {
	if opts.Recorder != nil {
		opts.Recorder.Record(Event{
			KeyPrefix: prefix, Outcome: OutcomeAuthRejected, Count: 1, Detail: detail,
		})
	}
	logger.Warn("ingest request refused",
		"status", status, "key_prefix", prefix, "reason", detail, "remote", r.RemoteAddr)
	http.Error(w, detail, status)
}
