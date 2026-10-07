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
