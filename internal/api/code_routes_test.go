package api_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/code"
)

// The code intelligence endpoints, tested for what an API layer can get wrong:
// routing, permissions, server-owned fields, and the difference between "no
// repository" and "an empty answer".

func TestRepositories_ListAndRead(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	rec := request(t, h.handler, http.MethodGet, "/api/v1/repositories", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var list struct {
		Repositories []code.Repository `json:"repositories"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list.Repositories) != 1 || list.Repositories[0].Name != "orders" {
		t.Fatalf("repositories = %+v", list.Repositories)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/repositories/1", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	rec = request(t, h.handler, http.MethodGet, "/api/v1/repositories/99", "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d for an unknown repository, want 404", rec.Code)
	}
	rec = request(t, h.handler, http.MethodGet, "/api/v1/repositories/nope", "", withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d for a non-numeric id, want 400", rec.Code)
	}
}

func TestRepositories_WritesNeedTheServicePermission(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	viewer, viewerCSRF := h.seed(t, "viewer@example.com", auth.RoleViewer)
	editor, editorCSRF := h.seed(t, "editor@example.com", auth.RoleEditor)

	const body = `{"name":"payments","provider":"github","url":"https://github.com/acme/payments",
		"project_identifier":"acme/payments","default_branch":"main","local_path":"/srv/repos/payments",
		"services":["payments-api"]}`

	rec := request(t, h.handler, http.MethodPost, "/api/v1/repositories", body, withSession(viewer, viewerCSRF))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("a viewer connected a repository: status = %d", rec.Code)
	}

	rec = request(t, h.handler, http.MethodPost, "/api/v1/repositories", body, withSession(editor, editorCSRF))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var created code.Repository
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.ID == 0 || created.Status != code.StatusPending {
		t.Fatalf("created = %+v", created)
	}
	// Connecting must not index: a POST that blocks for the minutes a monorepo
	// takes is a POST that times out halfway through.
	if len(h.codeIntel.indexed) != 0 {
		t.Fatalf("connecting a repository triggered an index: %v", h.codeIntel.indexed)
	}
}

// The indexing fields are server-owned. A caller that could set them could
// declare a repository ready at a commit nothing ever parsed.
func TestRepositories_IgnoreClientOwnedIndexingFields(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	const body = `{"id":42,"name":"billing","provider":"local","local_path":"/srv/repos/billing",
		"default_branch":"main","indexing_status":"ready","indexed_commit":"deadbeef","last_error":"none"}`
	rec := request(t, h.handler, http.MethodPost, "/api/v1/repositories", body, withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var created code.Repository
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.ID == 42 || created.IndexedCommit != "" || created.Status == code.StatusReady {
		t.Fatalf("client-owned fields were accepted: %+v", created)
	}
}

func TestRepositories_RejectInvalidConnections(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	cases := map[string]string{
		"no local path":      `{"name":"a","provider":"github","url":"https://github.com/a/b","project_identifier":"a/b"}`,
		"relative path":      `{"name":"a","provider":"local","local_path":"repos/a"}`,
		"unknown provider":   `{"name":"a","provider":"svn","local_path":"/srv/a"}`,
		"token in the ref":   `{"name":"a","provider":"local","local_path":"/srv/a","auth_secret_ref":"glpat-abc"}`,
		"credentials in url": `{"name":"a","provider":"github","project_identifier":"a/b","local_path":"/srv/a","url":"https://u:p@github.com/a/b"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			rec := request(t, h.handler, http.MethodPost, "/api/v1/repositories", body, withSession(token, csrf))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestRepositories_IndexIsExplicitAndModeIsHonoured(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/repositories/1/index", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var summary struct {
		Mode    string `json:"mode"`
		Commit  string `json:"commit"`
		Symbols int    `json:"symbols"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &summary); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if summary.Mode != string(code.ModeIncremental) || summary.Commit != "abc123" {
		t.Fatalf("summary = %+v", summary)
	}

	rec = request(t, h.handler, http.MethodPost, "/api/v1/repositories/1/index?mode=full", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if len(h.codeIntel.fullRuns) != 2 || !h.codeIntel.fullRuns[1] {
		t.Fatalf("mode=full did not reach the indexer: %v", h.codeIntel.fullRuns)
	}
}

func TestCodeFindingsAndHotspots(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	rec := request(t, h.handler, http.MethodGet,
		"/api/v1/code/findings?repository_id=1&rule=RULE-001&file=internal/pay/client.go", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if h.codeIntel.lastFilter.RuleID != "RULE-001" || h.codeIntel.lastFilter.File != "internal/pay/client.go" {
		t.Fatalf("filter did not reach the store: %+v", h.codeIntel.lastFilter)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/code/hotspots?repository_id=1", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var hot struct {
		Hotspots []code.Hotspot `json:"hotspots"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &hot); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(hot.Hotspots) != 1 || hot.Hotspots[0].Score != 88 {
		t.Fatalf("hotspots = %+v", hot.Hotspots)
	}

	// Every /code endpoint needs a repository; without one there is no honest
	// default to pick.
	rec = request(t, h.handler, http.MethodGet, "/api/v1/code/hotspots", "", withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d without repository_id, want 400", rec.Code)
	}
}

func TestCodeLocate(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	const body = `{"service":"orders-api","code_file":"/app/internal/pay/client.go","code_line":184}`
	rec := request(t, h.handler, http.MethodPost, "/api/v1/code/locate", body, withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var result code.LocateResult
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(result.Locations) != 1 || result.Locations[0].Confidence != 1 {
		t.Fatalf("locations = %+v", result.Locations)
	}
	if h.codeIntel.lastLocate.CodeLine != 184 {
		t.Fatalf("request did not reach the service: %+v", h.codeIntel.lastLocate)
	}

	rec = request(t, h.handler, http.MethodPost, "/api/v1/code/locate", `{}`, withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d with neither service nor repository, want 400", rec.Code)
	}

	// A service with no repository connected is a 404, not a 500: it is a
	// normal state for most installations.
	h.codeIntel.failLocate()
	rec = request(t, h.handler, http.MethodPost, "/api/v1/code/locate",
		`{"service":"orders-api"}`, withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d for an unmapped service, want 404", rec.Code)
	}
}

// The visibility scope has to reach the mapping: a scoped console that could
// locate code for a service it cannot see would leak the service's existence.
func TestCodeLocate_RespectsTheVisibilityScope(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.scopedSession(t, "scoped@example.com", "checkout")

	rec := request(t, h.handler, http.MethodPost, "/api/v1/code/locate",
		`{"service":"orders-api"}`, withSession(token, csrf))
	if rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d for a service outside the scope", rec.Code)
	}
}

func TestCodeGitEndpoints(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	rec := request(t, h.handler, http.MethodGet,
		"/api/v1/code/blame?repository_id=1&file=internal/pay/client.go&from=184&to=184", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("blame status = %d, body = %s", rec.Code, rec.Body)
	}
	rec = request(t, h.handler, http.MethodGet,
		"/api/v1/code/blame?repository_id=1", "", withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("blame without a file = %d, want 400", rec.Code)
	}

	rec = request(t, h.handler, http.MethodGet,
		"/api/v1/code/commits?repository_id=1&file=internal/pay/client.go", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("commits status = %d, body = %s", rec.Code, rec.Body)
	}

	rec = request(t, h.handler, http.MethodGet,
		"/api/v1/code/diff?repository_id=1&from=abc&to=def", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("diff status = %d, body = %s", rec.Code, rec.Body)
	}
	rec = request(t, h.handler, http.MethodGet,
		"/api/v1/code/diff?repository_id=1&from=abc", "", withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("diff without a range = %d, want 400", rec.Code)
	}
}

func TestRepositoryDelete(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodDelete, "/api/v1/repositories/1", "", withSession(token, csrf))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	rec = request(t, h.handler, http.MethodDelete, "/api/v1/repositories/1", "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("second delete = %d, want 404", rec.Code)
	}
}

// The measured half of code intelligence. What an API layer gets wrong here is
// the window and the scope: both are the caller's, and neither may be invented
// by the handler.
func TestCodeAnalysis_FusesTheMeasuredWindowWithTheIndex(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	rec := request(t, h.handler, http.MethodGet,
		"/api/v1/code/analysis?service=orders-api&from=2026-09-06T10:00:00Z&to=2026-09-06T11:00:00Z", "",
		withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var analysis code.Analysis
	if err := json.Unmarshal(rec.Body.Bytes(), &analysis); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(analysis.Hotspots) == 0 || len(analysis.Diagnoses) == 0 {
		t.Fatalf("analysis = %+v", analysis)
	}
	asked := h.codeIntel.lastAnalyze
	if asked.Service != "orders-api" || asked.From.IsZero() || !asked.To.After(asked.From) {
		t.Fatalf("the handler invented a window: %+v", asked)
	}
}

func TestCodeAnalysis_NeedsAService(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	rec := request(t, h.handler, http.MethodGet, "/api/v1/code/analysis", "", withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d without a service, want 400", rec.Code)
	}
}

// With no telemetry store behind it the answer is not an empty analysis: that
// would read as "your code is fine", which is the opposite of what is known.
func TestCodeAnalysis_WithoutATelemetryStoreSaysSo(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	h.codeIntel.analyzeError = code.ErrNoRuntime

	rec := request(t, h.handler, http.MethodGet, "/api/v1/code/analysis?service=orders-api", "", withSession(token, csrf))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503, body = %s", rec.Code, rec.Body)
	}
}

func TestCodeProve_ReturnsMeasurementsAndAConclusion(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	body := `{"service":"orders-api","file":"internal/pay/client.go","line":184,"local_timeout_ms":3000}`
	rec := request(t, h.handler, http.MethodPost, "/api/v1/code/prove", body, withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var proof code.Proof
	if err := json.Unmarshal(rec.Body.Bytes(), &proof); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(proof.Measurements) == 0 || proof.Conclusion == "" {
		t.Fatalf("proof = %+v", proof)
	}
	if h.codeIntel.lastProve.File != "internal/pay/client.go" || h.codeIntel.lastProve.Line != 184 {
		t.Fatalf("the location was not passed down: %+v", h.codeIntel.lastProve)
	}
	// The window is the handler's default when the caller does not give one,
	// and it must still be a real window rather than the zero time.
	if h.codeIntel.lastProve.From.IsZero() {
		t.Fatalf("proof window = %+v", h.codeIntel.lastProve)
	}
}

func TestCodeProve_NeedsAFile(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/code/prove", `{"service":"orders-api"}`, withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d without a file, want 400", rec.Code)
	}
}

// A principal scoped to other services must not measure this one's code. The
// answer is a 404 rather than a 403, for the same reason it is everywhere else
// here: a 403 would confirm the service exists.
func TestCodeMeasurement_HonoursServiceScope(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "scoped@example.com", auth.RoleViewer)
	scopeToService(t, h, "scoped@example.com", "payments-api")

	rec := request(t, h.handler, http.MethodGet, "/api/v1/code/analysis?service=orders-api", "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d for an out-of-scope service, want 404", rec.Code)
	}
	rec = request(t, h.handler, http.MethodPost, "/api/v1/code/prove",
		`{"service":"orders-api","file":"internal/pay/client.go","line":184}`, withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d for an out-of-scope proof, want 404", rec.Code)
	}
}

// scopeToService puts a seeded user in a team that owns exactly one service.
func scopeToService(t *testing.T, h *authHarness, email, service string) {
	t.Helper()
	user, err := h.dir.UserByEmail(t.Context(), email)
	if err != nil {
		t.Fatalf("UserByEmail: %v", err)
	}
	mode := auth.ScopeModeTeams
	if _, err := h.dir.UpdateUser(t.Context(), user.ID, auth.UserPatch{ScopeMode: &mode}); err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}
	team, err := h.dir.CreateTeam(t.Context(), "Scoped", "")
	if err != nil {
		t.Fatalf("CreateTeam: %v", err)
	}
	if _, err := h.dir.SetTeamServices(t.Context(), team.ID, []auth.ServiceRef{{Name: service}}); err != nil {
		t.Fatalf("SetTeamServices: %v", err)
	}
	if _, err := h.dir.SetTeamMembers(t.Context(), team.ID, []int64{user.ID}); err != nil {
		t.Fatalf("SetTeamMembers: %v", err)
	}
}

// The join the whole phase exists for: an incident, whose investigation stops
// at the service boundary, answering "which line" from the same window it was
// analysed over.
func TestIncidentCode_MeasuresTheInvestigatedWindow(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	id := seedInvestigatedIncident(t, h)

	rec := request(t, h.handler, http.MethodGet, path(id, "/code"), "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var body struct {
		code.Analysis
		Proofs []code.Proof `json:"proofs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Diagnoses) == 0 {
		t.Fatalf("no diagnoses: %s", rec.Body)
	}
	// The proofs come with it rather than one click later: the panel's whole
	// claim is that the ranking is measured, and a ranking with no numbers
	// beside it is the thing this platform is supposed to replace.
	if len(body.Proofs) == 0 {
		t.Fatal("the incident's code panel arrived without a single proof")
	}

	asked := h.codeIntel.lastAnalyze
	// The service is the investigation's, not the caller's guess, and the
	// window is the one the investigation was computed over — measuring a
	// different window would rank locations that had nothing to do with it.
	if asked.Service != "checkout" {
		t.Errorf("analysed service = %q, want the investigation's", asked.Service)
	}
	stored := sampleInvestigation()
	if asked.From.After(stored.Range.From.Add(time.Minute)) || asked.To.Before(stored.Range.To.Add(-time.Minute)) {
		t.Errorf("analysed window = %v..%v, want the investigation's %v..%v",
			asked.From, asked.To, stored.Range.From, stored.Range.To)
	}
}

// An incident nothing has analysed has no window and no root cause to measure
// against, which is a 404 exactly as its sibling endpoints are.
func TestIncidentCode_NotAnalysedIsNotFound(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	one := h.incidents.seed(openIncident())

	rec := request(t, h.handler, http.MethodGet, path(one.ID, "/code"), "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// A service with no repository behind it is the common case, and it must not
// look like a broken endpoint.
func TestIncidentCode_UnmappedServiceIsNotFound(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	id := seedInvestigatedIncident(t, h)
	h.codeIntel.analyzeError = code.ErrNotConfigured

	rec := request(t, h.handler, http.MethodGet, path(id, "/code"), "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// A run that takes minutes cannot be held open by an HTTP request. Asked for
// asynchronously it is queued, answered 202, and polled through the
// repository's own indexing status.
func TestRepositories_AsyncIndexIsQueued(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost,
		"/api/v1/repositories/1/index?async=true&mode=full", "", withSession(token, csrf))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if len(h.codeIntel.queued) != 1 || h.codeIntel.queued[0].RepositoryID != 1 || !h.codeIntel.queued[0].Full {
		t.Fatalf("queued = %+v", h.codeIntel.queued)
	}
	// Queued means not indexed here: the whole point is that the request
	// returned before any parsing happened.
	if len(h.codeIntel.indexed) != 0 {
		t.Fatalf("the request indexed anyway: %v", h.codeIntel.indexed)
	}

	// An instance with no queue still indexes, synchronously, rather than
	// refusing an endpoint that has always worked.
	h.codeIntel.noQueue = true
	rec = request(t, h.handler, http.MethodPost,
		"/api/v1/repositories/1/index?async=true", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if len(h.codeIntel.indexed) != 1 {
		t.Fatalf("the fallback did not index: %v", h.codeIntel.indexed)
	}

	// An unknown repository is a 404 whichever path it takes.
	rec = request(t, h.handler, http.MethodPost,
		"/api/v1/repositories/404/index?async=true", "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
}
