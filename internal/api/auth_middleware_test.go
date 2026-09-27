package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/config"
)

// --- harness -----------------------------------------------------------------

func authTestConfig() config.AuthConfig {
	return config.AuthConfig{
		Enabled:            true,
		SessionTTL:         720 * time.Hour,
		SessionIdleTimeout: 24 * time.Hour,
		// Cheap on purpose: these tests measure routing, not Argon2.
		Argon2MemoryKiB:   1024,
		Argon2Time:        1,
		Argon2Parallelism: 1,
		LoginMaxAttempts:  5,
		LoginLockout:      15 * time.Minute,
	}
}

type authHarness struct {
	handler   http.Handler
	dir       *memoryDirectory
	auth      *auth.Authenticator
	sink      *auth.BufferedAudit
	testStore *fakeStore

	registry    *memoryRegistry
	purger      *fakePurger
	provisioned *fakeProvisioned
	settings    *memorySettings
	ingest      *memoryIngestEvents
	retention   *fakeRetention
	alerts      *memoryAlerts
	notifier    *recordingNotifier
	slos        *memorySLOs
	sli         *memorySLI
	incidents   *memoryIncidents

	investigator   *memoryInvestigator
	investigations *memoryInvestigations
	queue          *memoryQueue
	codeIntel      *memoryCodeIntel
	views          *memoryViews
	dashboards     *memoryDashboards
}

// newAuthServer builds a server with identity switched on.
func newAuthServer(t *testing.T, cfg config.AuthConfig) *authHarness {
	t.Helper()
	return newAuthServerWith(t, cfg, nil)
}

// newAuthServerWith is newAuthServer with a chance to change the options
// before the server is built, for the features that are off by default.
func newAuthServerWith(t *testing.T, cfg config.AuthConfig, adjust func(*api.Options)) *authHarness {
	t.Helper()

	dir := newMemoryDirectory()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	authenticator, err := auth.NewAuthenticator(auth.Options{Store: dir, Config: cfg, Logger: logger})
	if err != nil {
		t.Fatalf("NewAuthenticator: %v", err)
	}
	sink := auth.NewBufferedAudit(dir, logger, 64)
	t.Cleanup(func() { _ = sink.Close(context.Background()) })

	store := &fakeStore{}
	registry, settings := newMemoryRegistry(), newMemorySettings()
	purger := &fakePurger{}
	provisioned := &fakeProvisioned{}
	events, retention := &memoryIngestEvents{}, &fakeRetention{}
	alerts, notifier := newMemoryAlerts(), &recordingNotifier{}
	slos, sli := newMemorySLOs(), newMemorySLI()
	incidents := newMemoryIncidents()
	investigator, investigations, queue := newMemoryInvestigator(), newMemoryInvestigations(), &memoryQueue{}
	codeIntel := newMemoryCodeIntel()
	views := newMemoryViews()
	dashboards := newMemoryDashboards()

	opts := api.Options{
		Store:        store,
		RCA:          stubAnalyzer{},
		Changes:      &fakeChangeLog{},
		Logger:       logger,
		CORSOrigins:  []string{"http://localhost:5173"},
		Version:      "test",
		Auth:         authenticator,
		Audit:        sink,
		Directory:    dir,
		Registry:     registry,
		Settings:     settings,
		IngestEvents: events,
		Retention:    retention,
		Purge:        purger,
		Provisioned:  provisioned,
		Alerts:       alerts,
		Notifier:     notifier,
		SLOs:         slos,
		SLI:          sli,
		Incidents:    incidents,

		Investigator:       investigator,
		Investigations:     investigations,
		InvestigationQueue: queue,
		CodeIntel:          codeIntel,
		Views:              views,
		Dashboards:         dashboards,
	}
	if adjust != nil {
		adjust(&opts)
	}
	srv, err := api.NewServer(opts)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return &authHarness{
		handler: srv, dir: dir, auth: authenticator, sink: sink, testStore: store,
		registry: registry, purger: purger, provisioned: provisioned,
		settings: settings, ingest: events, retention: retention,
		alerts: alerts, notifier: notifier, slos: slos, sli: sli, incidents: incidents,
		investigator: investigator, investigations: investigations, queue: queue,
		codeIntel:  codeIntel,
		views:      views,
		dashboards: dashboards,
	}
}

// seed creates an account and logs it in, returning the cookies a browser would
// hold.
func (h *authHarness) seed(t *testing.T, email string, role auth.Role) (session, csrf string) {
	t.Helper()
	ctx := context.Background()

	owner := &auth.Principal{Kind: auth.KindUser, Role: auth.RoleOwner}
	if _, err := h.auth.CreateUser(ctx, owner, email, email, role, "a fine passphrase"); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	res, err := h.auth.Login(ctx, email, "a fine passphrase", "10.0.0.1", "go test")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	return res.Token, res.CSRFToken
}

func request(t *testing.T, h http.Handler, method, target string, body string, mutate ...func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, target, reader)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for _, m := range mutate {
		m(r)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func withSession(token, csrf string) func(*http.Request) {
	return func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
		if csrf != "" {
			r.AddCookie(&http.Cookie{Name: auth.CSRFCookie, Value: csrf})
			r.Header.Set(auth.CSRFHeader, csrf)
		}
	}
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error body %q: %v", rec.Body.String(), err)
	}
	return body.Error.Code
}

// --- tests -------------------------------------------------------------------

func TestAuth_AnonymousIsRefused(t *testing.T) {
	h := newAuthServer(t, authTestConfig())

	rec := request(t, h.handler, http.MethodGet, "/api/v1/services", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if got := errorCode(t, rec); got != "unauthenticated" {
		t.Errorf("code = %q", got)
	}
	if rec.Header().Get("WWW-Authenticate") == "" {
		t.Error("a 401 must say how to authenticate, or a client cannot know to try")
	}
}

func TestAuth_HealthStaysPublic(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	if rec := request(t, h.handler, http.MethodGet, "/api/v1/health", ""); rec.Code != http.StatusOK {
		t.Fatalf("status = %d; a health check that needs a credential pages when the credential expires", rec.Code)
	}
}

func TestAuth_ValidSessionIsServed(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	rec := request(t, h.handler, http.MethodGet, "/api/v1/services", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
}

func TestAuth_InsufficientRoleIsForbidden(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/ingest/changes",
		`{"kind":"deploy","service_name":"checkout","occurred_at":"2026-09-02T12:00:00Z"}`,
		withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if got := errorCode(t, rec); got != "forbidden" {
		t.Errorf("code = %q", got)
	}
	// The caller already knows who they are; naming the permission is what
	// makes the error fixable.
	if !strings.Contains(rec.Body.String(), string(auth.PermIngestWrite)) {
		t.Errorf("the message must name the missing permission: %s", rec.Body)
	}
}

func TestAuth_ExpiredSessionIsRefusedAndTheCookieIsCleared(t *testing.T) {
	cfg := authTestConfig()
	cfg.SessionIdleTimeout = time.Nanosecond
	h := newAuthServer(t, cfg)
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	time.Sleep(time.Millisecond)
	rec := request(t, h.handler, http.MethodGet, "/api/v1/services", "", withSession(token, csrf))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	// Leaving a dead cookie in place makes every later request a 401 until the
	// person thinks to clear their own browser storage.
	var cleared bool
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookie && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Error("a dead session cookie must be cleared on the way out")
	}
}

func TestAuth_CSRF(t *testing.T) {
	body := `{"kind":"deploy","service_name":"checkout","occurred_at":"2026-09-02T12:00:00Z"}`

	t.Run("missing header is refused", func(t *testing.T) {
		h := newAuthServer(t, authTestConfig())
		token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

		rec := request(t, h.handler, http.MethodPost, "/api/v1/ingest/changes", body, func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
			r.AddCookie(&http.Cookie{Name: auth.CSRFCookie, Value: csrf})
		})
		if rec.Code != http.StatusForbidden || errorCode(t, rec) != "csrf_token_mismatch" {
			t.Fatalf("status = %d, code = %q", rec.Code, errorCode(t, rec))
		}
	})

	t.Run("mismatched header is refused", func(t *testing.T) {
		h := newAuthServer(t, authTestConfig())
		token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

		rec := request(t, h.handler, http.MethodPost, "/api/v1/ingest/changes", body, func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
			r.AddCookie(&http.Cookie{Name: auth.CSRFCookie, Value: csrf})
			r.Header.Set(auth.CSRFHeader, "not-the-cookie")
		})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
	})

	t.Run("matching header passes", func(t *testing.T) {
		h := newAuthServer(t, authTestConfig())
		token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

		rec := request(t, h.handler, http.MethodPost, "/api/v1/ingest/changes", body, withSession(token, csrf))
		if rec.Code == http.StatusForbidden {
			t.Fatalf("a matching CSRF token must pass: %s", rec.Body)
		}
	})

	t.Run("a GET needs no token", func(t *testing.T) {
		h := newAuthServer(t, authTestConfig())
		token, _ := h.seed(t, "viewer@example.com", auth.RoleViewer)

		rec := request(t, h.handler, http.MethodGet, "/api/v1/services", "", func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
	})
}

func TestAuth_APIKeyIsExemptFromCSRF(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	ctx := context.Background()

	owner, err := h.auth.CreateUser(ctx,
		&auth.Principal{Kind: auth.KindUser, Role: auth.RoleOwner}, "owner@example.com", "Owner", auth.RoleAdmin, "a fine passphrase")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	actor := &auth.Principal{Kind: auth.KindUser, UserID: owner.ID, Role: auth.RoleAdmin}
	_, plain, err := h.auth.IssueAPIKey(ctx, actor, auth.NewAPIKeyRequest{Name: "pipeline", Scopes: []auth.Scope{auth.ScopeIngest}})
	if err != nil {
		t.Fatalf("IssueAPIKey: %v", err)
	}

	// A header credential is never sent ambiently by a browser, so there is
	// nothing for a third-party page to forge.
	rec := request(t, h.handler, http.MethodPost, "/api/v1/ingest/changes",
		`{"kind":"deploy","service_name":"checkout","occurred_at":"2026-09-02T12:00:00Z"}`,
		func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+plain) })
	if rec.Code == http.StatusForbidden {
		t.Fatalf("an API key must not need a CSRF token: %s", rec.Body)
	}
}

func TestAuth_APIKeyScopeNarrowsItsCreator(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	ctx := context.Background()

	owner, _ := h.auth.CreateUser(ctx,
		&auth.Principal{Kind: auth.KindUser, Role: auth.RoleOwner}, "owner@example.com", "Owner", auth.RoleAdmin, "a fine passphrase")
	actor := &auth.Principal{Kind: auth.KindUser, UserID: owner.ID, Role: auth.RoleAdmin}
	_, plain, err := h.auth.IssueAPIKey(ctx, actor, auth.NewAPIKeyRequest{Name: "pipeline", Scopes: []auth.Scope{auth.ScopeIngest}})
	if err != nil {
		t.Fatalf("IssueAPIKey: %v", err)
	}

	rec := request(t, h.handler, http.MethodGet, "/api/v1/services", "",
		func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+plain) })
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d; an ingest key must not read telemetry however senior its creator", rec.Code)
	}
}

func TestAuth_PreflightIsAnsweredWithoutACredential(t *testing.T) {
	h := newAuthServer(t, authTestConfig())

	rec := request(t, h.handler, http.MethodOptions, "/api/v1/services", "", func(r *http.Request) {
		r.Header.Set("Origin", "http://localhost:5173")
		r.Header.Set("Access-Control-Request-Method", "GET")
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204: a browser cannot attach a credential to a preflight", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), auth.CSRFHeader) {
		t.Error("the CSRF header must be allowed, or the console cannot send it")
	}
	if rec.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Error("without this the console cannot send its session cookie cross-origin")
	}
}

func TestAuth_MutatingRequestsAreAudited(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	request(t, h.handler, http.MethodGet, "/api/v1/services", "", withSession(token, csrf))
	request(t, h.handler, http.MethodPost, "/api/v1/ingest/changes",
		`{"kind":"deploy","service_name":"checkout","occurred_at":"2026-09-02T12:00:00Z"}`,
		withSession(token, csrf))

	if err := h.sink.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	var writes []string
	for _, e := range h.dir.auditEntries() {
		if strings.HasPrefix(e.Action, "POST /api/v1/ingest/changes") {
			if e.ActorLabel != "editor@example.com" {
				t.Errorf("actor = %q", e.ActorLabel)
			}
			if e.StatusCode == 0 {
				t.Error("the audit row must carry the status the caller was given")
			}
			writes = append(writes, e.Action)
		}
		if strings.HasPrefix(e.Action, "GET ") {
			t.Errorf("a read was audited: %s", e.Action)
		}
	}
	if len(writes) != 1 {
		t.Fatalf("expected exactly one audit row for the write, got %d", len(writes))
	}
}

func TestAuth_DisabledServesEverythingAsBefore(t *testing.T) {
	cfg := authTestConfig()
	cfg.Enabled = false
	h := newAuthServer(t, cfg)

	if rec := request(t, h.handler, http.MethodGet, "/api/v1/services", ""); rec.Code != http.StatusOK {
		t.Fatalf("status = %d; HELIOS_AUTH_ENABLED=false must behave exactly as before identity existed", rec.Code)
	}
}

// A session that cannot be looked up is not a session that is invalid. The
// cookie used to be cleared on every failure, so one Postgres timeout under a
// good session signed its holder out — seen in a live stack as
// "write tcp …:5432: i/o timeout". The cookie stays, and the answer is a 503
// the console retries rather than a 401 it redirects to the login page on.
func TestAuth_AStoreFailureKeepsTheCookieAndSaysUnavailable(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	h.dir.mu.Lock()
	h.dir.lookupErr = errors.New("write tcp 172.18.0.5:42242->172.18.0.2:5432: i/o timeout")
	h.dir.mu.Unlock()

	rec := request(t, h.handler, http.MethodGet, "/api/v1/services", "", withSession(token, csrf))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookie && c.MaxAge < 0 {
			t.Fatal("a session the store could not read is not a dead one; the cookie must stay")
		}
	}

	h.dir.mu.Lock()
	h.dir.lookupErr = nil
	h.dir.mu.Unlock()
	if rec := request(t, h.handler, http.MethodGet, "/api/v1/services", "", withSession(token, csrf)); rec.Code != http.StatusOK {
		t.Fatalf("after the store recovers: status = %d, want 200", rec.Code)
	}
}
