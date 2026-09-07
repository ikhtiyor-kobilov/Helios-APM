package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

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
