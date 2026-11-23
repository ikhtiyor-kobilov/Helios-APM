package ingest_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/ingest"
	"github.com/helios-io/helios/internal/otlp"
)

// resolverFunc lets each test state exactly what the control plane says.
type resolverFunc func(ctx context.Context, credential string, viaCookie bool) (*auth.Principal, error)

func (f resolverFunc) Resolve(ctx context.Context, credential string, viaCookie bool) (*auth.Principal, error) {
	return f(ctx, credential, viaCookie)
}

// recordingObserver captures what the guard reported.
type recordingObserver struct{ events []ingest.Event }

func (o *recordingObserver) Record(ev ingest.Event) { o.events = append(o.events, ev) }

// a syntactically valid key: prefix, eight hex characters, and a long secret.
const testKey = "hlsk_0011aabb_" + "0123456789012345678901234567890123456789012"

func guarded(t *testing.T, opts ingest.GuardOptions) (http.Handler, *bool, *string) {
	t.Helper()
	var (
		reached bool
		prefix  string
	)
	next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		reached = true
		prefix = otlp.KeyPrefixFromContext(r.Context())
	})
	opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	return ingest.Guard(next, opts), &reached, &prefix
}

func post(t *testing.T, h http.Handler, header, value string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/traces", nil)
	if header != "" {
		req.Header.Set(header, value)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestGuardPassesAnonymousRequestsWhenNoKeyIsRequired(t *testing.T) {
	h, reached, _ := guarded(t, ingest.GuardOptions{Required: false})

	if rec := post(t, h, "", ""); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: an upgrade must not break a running collector", rec.Code)
	}
	if !*reached {
		t.Error("the receiver was not reached")
	}
}

func TestGuardRefusesAnonymousRequestsWhenAKeyIsRequired(t *testing.T) {
	obs := &recordingObserver{}
	h, reached, _ := guarded(t, ingest.GuardOptions{Required: true, Recorder: obs})

	rec := post(t, h, "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if *reached {
		t.Error("the receiver was reached by an unauthenticated request")
	}
	if len(obs.events) != 1 || obs.events[0].Outcome != ingest.OutcomeAuthRejected {
		t.Fatalf("events = %+v, want one auth_rejected so quick setup can explain the silence", obs.events)
	}
}

func TestGuardAcceptsAValidKeyAndPassesItsPrefixOn(t *testing.T) {
	obs := &recordingObserver{}
	h, reached, prefix := guarded(t, ingest.GuardOptions{
		Required: true,
		Recorder: obs,
		Resolver: resolverFunc(func(context.Context, string, bool) (*auth.Principal, error) {
			return &auth.Principal{Kind: auth.KindAPIKey, Role: auth.RoleEditor, Scopes: []auth.Scope{auth.ScopeIngest}}, nil
		}),
	})

	if rec := post(t, h, "Authorization", "Bearer "+testKey); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !*reached {
		t.Fatal("the receiver was not reached")
	}
	if *prefix != "0011aabb" {
		t.Errorf("key prefix = %q, want the key's public half so the counters can be attributed", *prefix)
	}
	if len(obs.events) != 0 {
		t.Errorf("events = %+v, want none: acceptance is counted by the receiver, not the guard", obs.events)
	}
}

func TestGuardAcceptsTheApiKeyHeader(t *testing.T) {
	h, reached, _ := guarded(t, ingest.GuardOptions{
		Required: true,
		Resolver: resolverFunc(func(context.Context, string, bool) (*auth.Principal, error) {
			return &auth.Principal{Kind: auth.KindAPIKey, Role: auth.RoleEditor, Scopes: []auth.Scope{auth.ScopeIngest}}, nil
		}),
	})

	if rec := post(t, h, ingest.APIKeyHeader, testKey); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: some agents can only set a plain header", rec.Code)
	}
	if !*reached {
		t.Error("the receiver was not reached")
	}
}

func TestGuardRefusesAKeyWithoutTheIngestScope(t *testing.T) {
	obs := &recordingObserver{}
	h, reached, _ := guarded(t, ingest.GuardOptions{
		Required: true,
		Recorder: obs,
		Resolver: resolverFunc(func(context.Context, string, bool) (*auth.Principal, error) {
			return &auth.Principal{Kind: auth.KindAPIKey, Role: auth.RoleViewer, Scopes: []auth.Scope{auth.ScopeRead}}, nil
		}),
	})

	rec := post(t, h, "Authorization", "Bearer "+testKey)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: retrying with a read key will never work", rec.Code)
	}
	if *reached {
		t.Error("the receiver was reached by a key without the ingest scope")
	}
	if len(obs.events) != 1 || obs.events[0].KeyPrefix != "0011aabb" {
		t.Fatalf("events = %+v, want the refusal recorded against the key", obs.events)
	}
}

// A wrong key is refused even when keys are optional: accepting it silently is
// what makes "no data" unexplainable.
func TestGuardRefusesAnInvalidKeyEvenWhenKeysAreOptional(t *testing.T) {
	h, reached, _ := guarded(t, ingest.GuardOptions{
		Required: false,
		Resolver: resolverFunc(func(context.Context, string, bool) (*auth.Principal, error) {
			return nil, auth.ErrInvalidCredentials
		}),
	})

	rec := post(t, h, "Authorization", "Bearer "+testKey)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if *reached {
		t.Error("the receiver was reached with a rejected key")
	}
}

// A control plane that cannot answer is not a verdict on the key. 401 tells an
// OTLP exporter the data is unwanted and it drops it; 503 tells it to retry,
// which is right for an outage that ends on its own.
func TestGuardAsksForARetryWhenTheControlPlaneCannotAnswer(t *testing.T) {
	h, reached, _ := guarded(t, ingest.GuardOptions{
		Required: false,
		Resolver: resolverFunc(func(context.Context, string, bool) (*auth.Principal, error) {
			return nil, errors.New("auth: look up api key: dial tcp 10.0.0.5:5432: connect: connection refused")
		}),
	})

	rec := post(t, h, "Authorization", "Bearer "+testKey)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: an unreachable control plane says nothing about the key", rec.Code)
	}
	if *reached {
		t.Error("the receiver was reached with a key nobody checked")
	}
}

func TestGuardRefusesAKeyTheControlPlaneRefuses(t *testing.T) {
	for _, refusal := range []error{auth.ErrInvalidCredentials, auth.ErrSessionExpired, auth.ErrAccountDisabled} {
		h, _, _ := guarded(t, ingest.GuardOptions{
			Resolver: resolverFunc(func(context.Context, string, bool) (*auth.Principal, error) {
				return nil, refusal
			}),
		})
		if rec := post(t, h, "Authorization", "Bearer "+testKey); rec.Code != http.StatusUnauthorized {
			t.Errorf("%v: status = %d, want 401", refusal, rec.Code)
		}
	}
}

func TestGuardFailsClosedWithoutAResolver(t *testing.T) {
	h, reached, _ := guarded(t, ingest.GuardOptions{Required: true})

	rec := post(t, h, "Authorization", "Bearer "+testKey)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: a key cannot be verified with no control plane", rec.Code)
	}
	if *reached {
		t.Error("the receiver was reached with nothing able to check the key")
	}
}

// The quota is enforced after the credential and before the payload: the point
// is to stop the work, not to measure it.
func TestGuardThrottlesAKeyOverItsQuota(t *testing.T) {
	principal := &auth.Principal{
		Kind: auth.KindAPIKey, Role: auth.RoleEditor, Scopes: []auth.Scope{auth.ScopeIngest},
		Quota: auth.Quota{RPS: 1},
	}
	observer := &recordingObserver{}
	h, reached, _ := guarded(t, ingest.GuardOptions{
		Resolver: resolverFunc(func(context.Context, string, bool) (*auth.Principal, error) {
			return principal, nil
		}),
		Recorder: observer,
		Quotas:   ingest.NewLimiter(),
		Required: true,
	})

	if rec := post(t, h, "Authorization", "Bearer "+testKey); rec.Code != http.StatusOK {
		t.Fatalf("the first request inside the quota returned %d", rec.Code)
	}
	*reached = false

	rec := post(t, h, "Authorization", "Bearer "+testKey)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	if *reached {
		t.Error("a throttled request still reached the pipeline")
	}
	// Every OTLP SDK backs off on a 429 with this header and needs no
	// reconfiguration to do it.
	if rec.Header().Get("Retry-After") == "" {
		t.Error("no Retry-After: the exporter has nothing to back off by")
	}

	var throttled *ingest.Event
	for i := range observer.events {
		if observer.events[i].Outcome == ingest.OutcomeQuotaRejected {
			throttled = &observer.events[i]
		}
	}
	if throttled == nil {
		t.Fatal("no quota_rejected event: a throttled exporter would look like one that stopped sending")
	}
	if throttled.KeyPrefix != "0011aabb" {
		t.Errorf("the event names key %q, so the admin panel cannot say which key was cut off", throttled.KeyPrefix)
	}
}

// A key with no quota is every key issued before phase 18.
func TestGuardDoesNotThrottleAKeyWithNoQuota(t *testing.T) {
	principal := &auth.Principal{
		Kind: auth.KindAPIKey, Role: auth.RoleEditor, Scopes: []auth.Scope{auth.ScopeIngest},
	}
	h, _, _ := guarded(t, ingest.GuardOptions{
		Resolver: resolverFunc(func(context.Context, string, bool) (*auth.Principal, error) {
			return principal, nil
		}),
		Quotas:   ingest.NewLimiter(),
		Required: true,
	})

	for i := 0; i < 50; i++ {
		if rec := post(t, h, "Authorization", "Bearer "+testKey); rec.Code != http.StatusOK {
			t.Fatalf("request %d returned %d; an upgrade must not start refusing traffic", i, rec.Code)
		}
	}
}
