package api_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

// The incident-engineering endpoints, tested for what an API can get wrong:
// routing, permissions, scoping, and the difference between "not analysed yet"
// and "the analysis found nothing".

func seedInvestigatedIncident(t *testing.T, h *authHarness) int64 {
	t.Helper()
	one := h.incidents.seed(openIncident())
	h.investigations.seed(one.ID, sampleInvestigation())
	return one.ID
}

func TestIssues_ListAndDetail(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	rec := request(t, h.handler, http.MethodGet, "/api/v1/issues", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var list struct {
		Issues []struct {
			Fingerprint     string `json:"fingerprint"`
			OccurrenceCount int    `json:"occurrence_count"`
		} `json:"issues"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list.Issues) != 1 || list.Issues[0].OccurrenceCount != 412 {
		t.Fatalf("issues = %+v", list.Issues)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/issues/abc123", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	// An issue that is not in the window is a 404, not an empty object.
	rec = request(t, h.handler, http.MethodGet, "/api/v1/issues/nothere", "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d for an unknown fingerprint, want 404", rec.Code)
	}
}

// The visibility scope has to reach the engine. A handler that drops it turns
// a scoped console into an unscoped one.
func TestInvestigation_CarriesTheVisibilityScope(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.scopedSession(t, "scoped@example.com", "checkout")

	rec := request(t, h.handler, http.MethodGet, "/api/v1/issues", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	scope := h.investigator.scope()
	if len(scope) != 1 || scope[0] != "checkout" {
		t.Fatalf("the engine was given scope %#v", scope)
	}
}

// Naming a service the caller cannot see is a 404, for the same reason a
// foreign session id is: telling somebody a service exists is telling them it
// exists.
func TestInvestigation_RefusesAServiceOutOfScope(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.scopedSession(t, "scoped@example.com", "checkout")

	for _, endpoint := range []string{
		"/api/v1/services/payments/dna",
		"/api/v1/services/payments/health",
		"/api/v1/services/payments/explain",
		"/api/v1/services/payments/playbook",
		"/api/v1/issues?service=payments",
		"/api/v1/anomalies?service=payments",
	} {
		rec := request(t, h.handler, http.MethodGet, endpoint, "", withSession(token, csrf))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404 for a service out of scope", endpoint, rec.Code)
		}
	}
}

func TestPerServiceEndpoints(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	for _, endpoint := range []string{
		"/api/v1/services/checkout/dna",
		"/api/v1/services/checkout/health",
		"/api/v1/services/checkout/explain",
		"/api/v1/services/checkout/playbook",
		"/api/v1/anomalies",
		"/api/v1/predictions",
	} {
		rec := request(t, h.handler, http.MethodGet, endpoint, "", withSession(token, csrf))
		if rec.Code != http.StatusOK {
			t.Errorf("%s = %d, body = %s", endpoint, rec.Code, rec.Body)
		}
	}
}

// A simulation is a POST because it carries a scenario, and it must stay a dry
// run all the way out to the wire.
func TestSimulate_IsADryRun(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/simulations",
		`{"target":"redis","mode":"fail"}`, withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var body struct {
		DryRun bool   `json:"dry_run"`
		Target string `json:"target"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.DryRun || body.Target != "redis" {
		t.Fatalf("simulation = %+v", body)
	}

	rec = request(t, h.handler, http.MethodPost, "/api/v1/simulations", `{}`, withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a simulation with no target = %d, want 400", rec.Code)
	}
}

func TestIncidentInvestigation_ServesWhatTheWorkerComputed(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	id := seedInvestigatedIncident(t, h)

	rec := request(t, h.handler, http.MethodGet, path(id, "/investigation"), "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var body struct {
		RootCause *struct {
			Component  string  `json:"component"`
			Score      float64 `json:"score"`
			ScoreLabel string  `json:"score_label"`
		} `json:"root_cause"`
		Engine string `json:"engine"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.RootCause == nil || body.RootCause.Component != "postgres" {
		t.Fatalf("root cause = %+v", body.RootCause)
	}
	// The score has to arrive labelled, or a renderer will put a percent sign
	// on it.
	if body.RootCause.ScoreLabel == "" {
		t.Error("the score is unlabelled")
	}
	if body.Engine == "" {
		t.Error("the engine version is not served: a conclusion that cannot say what computed it is not auditable")
	}
}

// "Nothing has analysed this yet" and "the analysis found nothing" are
// different facts, and only the first is fixed by pressing Investigate.
func TestIncidentInvestigation_NotAnalysedIsNotFound(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	one := h.incidents.seed(openIncident())

	for _, suffix := range []string{
		"investigation", "root-cause", "evidence", "causal-graph",
		"blast-radius", "playbook", "similar", "autopsy",
	} {
		rec := request(t, h.handler, http.MethodGet,
			path(one.ID, "/"+suffix), "", withSession(token, csrf))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404 before anything analysed it", suffix, rec.Code)
		}
	}
}

func TestIncidentSubResources(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	id := seedInvestigatedIncident(t, h)

	for _, suffix := range []string{
		"root-cause", "evidence", "causal-graph", "blast-radius", "playbook", "similar", "autopsy",
	} {
		rec := request(t, h.handler, http.MethodGet,
			path(id, "/"+suffix), "", withSession(token, csrf))
		if rec.Code != http.StatusOK {
			t.Errorf("%s = %d, body = %s", suffix, rec.Code, rec.Body)
		}
	}
}

// The autopsy is a document somebody pastes into a wiki.
func TestIncidentAutopsy_RendersMarkdownAndCoverage(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	id := seedInvestigatedIncident(t, h)

	rec := request(t, h.handler, http.MethodGet, path(id, "/autopsy"), "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var body struct {
		Markdown          string   `json:"markdown"`
		MissingAlerts     []string `json:"missing_alerts"`
		MissingResilience []string `json:"missing_resilience"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Markdown == "" {
		t.Fatal("no rendered document")
	}
	if len(body.MissingAlerts) == 0 || len(body.MissingResilience) == 0 {
		t.Fatal("the two sections that change anything are empty")
	}
}

// Investigate enqueues and answers 202 with the previous analysis: a caller
// that read 200 would render a stale investigation as a fresh one.
func TestInvestigate_EnqueuesAndAnswers202(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	id := seedInvestigatedIncident(t, h)

	rec := request(t, h.handler, http.MethodPost, path(id, "/investigate"), "",
		withSession(token, csrf))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if queued := h.queue.queued(); len(queued) != 1 || queued[0] != id {
		t.Fatalf("queued = %v", queued)
	}
	var body struct {
		Queued  bool `json:"queued"`
		Current any  `json:"current"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Queued || body.Current == nil {
		t.Fatalf("body = %+v", body)
	}
}

// A viewer may read an investigation and may not ask for a new one: it is work
// on a shared queue.
func TestInvestigate_NeedsWritePermission(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	id := seedInvestigatedIncident(t, h)

	rec := request(t, h.handler, http.MethodPost, path(id, "/investigate"), "",
		withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 for a viewer", rec.Code)
	}
}

// A full queue is reported rather than waited on: a request thread blocked on a
// wedged worker is exactly what this design exists to prevent.
func TestInvestigate_FullQueueIsServiceUnavailable(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	id := seedInvestigatedIncident(t, h)
	h.queue.full = true

	rec := request(t, h.handler, http.MethodPost, path(id, "/investigate"), "",
		withSession(token, csrf))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

// An incident on a service the caller cannot see is invisible, and so is
// everything computed about it.
func TestIncidentInvestigation_RespectsIncidentScope(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.scopedSession(t, "scoped@example.com", "payments")

	one := h.incidents.seed(openIncident()) // service: checkout
	h.investigations.seed(one.ID, sampleInvestigation())

	rec := request(t, h.handler, http.MethodGet, path(one.ID, "/investigation"), "",
		withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for an incident out of scope", rec.Code)
	}
}

// An instance with no analysis engine must 404 the routes rather than register
// them and fail on first click.
func TestInvestigationRoutesAreAbsentWithoutTheEngine(t *testing.T) {
	handler := newServerWithoutInvestigation(t)
	for _, endpoint := range []string{
		"/api/v1/issues", "/api/v1/anomalies", "/api/v1/predictions",
		"/api/v1/services/checkout/dna", "/api/v1/incidents/1/investigation",
	} {
		rec := request(t, handler, http.MethodGet, endpoint, "")
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404 with no engine configured", endpoint, rec.Code)
		}
	}
}

// newServerWithoutInvestigation is an instance with no analysis engine and no
// control plane: the shape a deployment has before phase 19 is configured.
func newServerWithoutInvestigation(t *testing.T) http.Handler {
	t.Helper()
	srv, err := api.NewServer(api.Options{
		Store:   &fakeStore{},
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version: "test",
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv
}

// The evidence list is where the spec's categories are answered, and one of
// them is the source location the failing traffic executed. It is served
// beside the runtime evidence rather than only on the code tab: an operator
// reading "why this component" should not have to go and find the line.
func TestIncidentEvidence_IncludesTheCodeHotspot(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	id := seedInvestigatedIncident(t, h)

	rec := request(t, h.handler, http.MethodGet, path(id, "/evidence"), "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("evidence = %d, body = %s", rec.Code, rec.Body)
	}

	var body struct {
		Evidence []model.Evidence `json:"evidence"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}

	var hotspot *model.Evidence
	for i := range body.Evidence {
		if body.Evidence[i].Kind == model.EvidenceCodeHotspot {
			hotspot = &body.Evidence[i]
		}
	}
	if hotspot == nil {
		t.Fatalf("no code_hotspot evidence: %s", rec.Body)
	}
	// It has to name the line, or it is a category with nothing in it.
	if !strings.Contains(hotspot.Source, "internal/pay/client.go:184") {
		t.Errorf("code evidence names %q, want the file and line", hotspot.Source)
	}
	if hotspot.Summary == "" {
		t.Error("code evidence carries no explanation")
	}
	if hotspot.Relation != model.RelationSupports {
		t.Errorf("relation = %q", hotspot.Relation)
	}
}
