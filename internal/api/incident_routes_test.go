package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/auth"
	"github.com/sirius-io/sirius/internal/incident"
)

// The incident endpoints, through what they are for: a list somebody triages
// from, a page that records what was done, and an export that outlives the
// telemetry it was written from.

func openIncident() incident.Incident {
	return incident.Incident{
		Title: "checkout p99 above 800ms", Status: incident.StatusOpen,
		Severity: incident.SeverityCritical, Service: "checkout", Environment: "production",
		Summary: "p99 is 1.4s", Fingerprint: "abc123", AlertRuleID: 3,
		RCASnapshot: json.RawMessage(`{"narrative":"payments slowed first"}`),
		StartedAt:   time.Now().UTC().Add(-30 * time.Minute),
	}
}

func TestIncidents_ListDefaultsToEverythingAndCarriesTheDuration(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	h.incidents.seed(openIncident())

	rec := request(t, h.handler, http.MethodGet, "/api/v1/incidents", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}

	var body struct {
		Incidents []struct {
			ID              int64  `json:"id"`
			Status          string `json:"status"`
			DurationSeconds int    `json:"duration_seconds"`
			HasSnapshot     bool   `json:"has_snapshot"`
			Snapshot        any    `json:"rca_snapshot"`
		} `json:"incidents"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Incidents) != 1 || body.Incidents[0].Status != "open" {
		t.Fatalf("incidents = %+v", body.Incidents)
	}
	if body.Incidents[0].DurationSeconds < 1700 {
		t.Errorf("duration = %d, want about half an hour", body.Incidents[0].DurationSeconds)
	}
	if !body.Incidents[0].HasSnapshot {
		t.Error("the list does not say the evidence exists")
	}
	// The snapshot itself is a page's worth of series; a list of fifty would
	// be megabytes nobody reads.
	if body.Incidents[0].Snapshot != nil {
		t.Error("the list carries the whole snapshot")
	}
}

func TestIncidents_UnresolvedFilterIsOneWord(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	h.incidents.seed(openIncident())
	resolved := openIncident()
	resolved.Status, resolved.Fingerprint = incident.StatusResolved, "old"
	h.incidents.seed(resolved)

	rec := request(t, h.handler, http.MethodGet, "/api/v1/incidents?status=unresolved", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var body struct {
		Incidents []struct {
			Status string `json:"status"`
		} `json:"incidents"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Incidents) != 1 || body.Incidents[0].Status != "open" {
		t.Fatalf("incidents = %+v, want only the unresolved one", body.Incidents)
	}

	bad := request(t, h.handler, http.MethodGet, "/api/v1/incidents?status=closed", "", withSession(token, csrf))
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for a status the schema has no room for", bad.Code)
	}
}

func TestIncidents_DeclareRecordsWhoOpenedIt(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/incidents",
		`{"title":"payments is refusing cards","severity":"critical","service":"payments"}`,
		withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var created struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.Status != "open" {
		t.Fatalf("status = %q, want open", created.Status)
	}

	timeline := requestTimeline(t, h, created.ID, token, csrf)
	if len(timeline) != 1 || timeline[0].Kind != "detected" {
		t.Fatalf("timeline = %+v, want the declaration as its first row", timeline)
	}
	// A hand-declared incident says a person opened it, not that SIRIUS
	// detected it: the difference matters when the postmortem is read.
	if timeline[0].Actor == string(incident.ActorSystem) {
		t.Errorf("actor = %q, want the person who declared it", timeline[0].Actor)
	}
}

func TestIncidents_DeclareIsRefusedWithoutATitle(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/incidents",
		`{"severity":"critical","service":"payments"}`, withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: a list of untitled incidents cannot be triaged", rec.Code)
	}
}

func TestIncidents_ViewerMayNotWrite(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	one := h.incidents.seed(openIncident())

	rec := request(t, h.handler, http.MethodPost, path(one.ID, "/comments"),
		`{"text":"looking at it"}`, withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

func TestIncidents_StatusMoveIsRecordedAndStamped(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	one := h.incidents.seed(openIncident())

	rec := request(t, h.handler, http.MethodPatch, path(one.ID, ""),
		`{"status":"acknowledged","assignee":"ikhtiyor"}`, withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var updated struct {
		Status         string     `json:"status"`
		Assignee       string     `json:"assignee"`
		AcknowledgedAt *time.Time `json:"acknowledged_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if updated.Status != "acknowledged" || updated.AcknowledgedAt == nil {
		t.Fatalf("incident = %+v, want the stamp the move implies", updated)
	}
	if updated.Assignee != "ikhtiyor" {
		t.Fatalf("assignee = %q", updated.Assignee)
	}

	timeline := requestTimeline(t, h, one.ID, token, csrf)
	if len(timeline) != 2 {
		t.Fatalf("timeline = %+v, want the assignment and the status move", timeline)
	}
}

func TestIncidents_BackwardsMoveIsRefusedAndLeavesNoTimelineRow(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	mitigated := openIncident()
	mitigated.Status = incident.StatusMitigated
	one := h.incidents.seed(mitigated)

	rec := request(t, h.handler, http.MethodPatch, path(one.ID, ""),
		`{"status":"acknowledged"}`, withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if timeline := requestTimeline(t, h, one.ID, token, csrf); len(timeline) != 0 {
		t.Fatalf("timeline = %+v, want nothing: the write was rejected", timeline)
	}
}

func TestIncidents_CommentJoinsTheTimeline(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	one := h.incidents.seed(openIncident())

	rec := request(t, h.handler, http.MethodPost, path(one.ID, "/comments"),
		`{"text":"  rolled back to v41  "}`, withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}

	timeline := requestTimeline(t, h, one.ID, token, csrf)
	if len(timeline) != 1 || timeline[0].Kind != "comment" {
		t.Fatalf("timeline = %+v", timeline)
	}
	if timeline[0].Text != "rolled back to v41" {
		t.Errorf("text = %q, want it trimmed", timeline[0].Text)
	}

	empty := request(t, h.handler, http.MethodPost, path(one.ID, "/comments"),
		`{"text":"   "}`, withSession(token, csrf))
	if empty.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for an empty comment", empty.Code)
	}
}

func TestIncidents_PostmortemIsMarkdownWithTheFrozenEvidence(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	one := h.incidents.seed(openIncident())

	rec := request(t, h.handler, http.MethodGet, path(one.ID, "/postmortem"), "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Content-Type"); !contains(got, "text/markdown") {
		t.Fatalf("content type = %q, want markdown: the export is pasted elsewhere", got)
	}
	body := rec.Body.String()
	if !contains(body, "# checkout p99 above 800ms") || !contains(body, "payments slowed first") {
		t.Fatalf("postmortem = %s", body)
	}

	// JSON is for the console, which renders it in place rather than
	// downloading it.
	asJSON := request(t, h.handler, http.MethodGet, path(one.ID, "/postmortem?format=json"), "", withSession(token, csrf))
	var payload struct {
		Markdown string `json:"markdown"`
	}
	if err := json.Unmarshal(asJSON.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload.Markdown == "" {
		t.Error("the JSON form carries no document")
	}
}

func TestIncidents_OutOfScopeIsMissingRatherThanForbidden(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.scopedSession(t, "scoped@example.com", "cart")
	one := h.incidents.seed(openIncident())

	rec := request(t, h.handler, http.MethodGet, path(one.ID, ""), "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: telling somebody an incident is not theirs says the service exists", rec.Code)
	}

	list := request(t, h.handler, http.MethodGet, "/api/v1/incidents", "", withSession(token, csrf))
	var body struct {
		Incidents []struct{} `json:"incidents"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Incidents) != 0 {
		t.Fatalf("incidents = %d, want none in scope", len(body.Incidents))
	}
}

func TestAnnotations_CreateAndList(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/annotations",
		`{"service":"checkout","kind":"deploy","text":"rolled back to v41"}`, withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var created struct {
		ID     int64  `json:"id"`
		Author string `json:"author"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.Author == "" {
		t.Error("the annotation does not say who wrote it")
	}

	list := request(t, h.handler, http.MethodGet, "/api/v1/annotations", "", withSession(token, csrf))
	var body struct {
		Annotations []struct {
			Text string `json:"text"`
		} `json:"annotations"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Annotations) != 1 || body.Annotations[0].Text != "rolled back to v41" {
		t.Fatalf("annotations = %+v", body.Annotations)
	}

	deleted := request(t, h.handler, http.MethodDelete, "/api/v1/annotations/"+itoa(created.ID), "", withSession(token, csrf))
	if deleted.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d", deleted.Code)
	}
}

func TestAnnotations_AViewerMayReadButNotWrite(t *testing.T) {
	// Every chart draws them, so a viewer who may see the chart may see why
	// the line moved.
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	if rec := request(t, h.handler, http.MethodGet, "/api/v1/annotations", "", withSession(token, csrf)); rec.Code != http.StatusOK {
		t.Fatalf("read status = %d, want 200", rec.Code)
	}
	rec := request(t, h.handler, http.MethodPost, "/api/v1/annotations",
		`{"text":"rolled back"}`, withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("write status = %d, want 403", rec.Code)
	}
}

// --- helpers -----------------------------------------------------------------

type timelineRow struct {
	Kind  string `json:"kind"`
	Actor string `json:"actor"`
	Text  string `json:"text"`
}

func requestTimeline(t *testing.T, h *authHarness, id int64, token, csrf string) []timelineRow {
	t.Helper()
	rec := request(t, h.handler, http.MethodGet, path(id, "/timeline"), "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("timeline status = %d, body = %s", rec.Code, rec.Body)
	}
	var body struct {
		Events []timelineRow `json:"events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode timeline: %v", err)
	}
	return body.Events
}

func path(id int64, suffix string) string { return "/api/v1/incidents/" + itoa(id) + suffix }

func TestIncidents_RecoverySaysWhetherTheFixWorked(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	ask := func(id int64) string {
		t.Helper()
		rec := request(t, h.handler, http.MethodGet, fmt.Sprintf("/api/v1/incidents/%d/recovery", id), "", withSession(token, csrf))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
		}
		var body struct {
			State string `json:"state"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return body.State
	}

	if got := ask(h.incidents.seed(openIncident()).ID); got != "open" {
		t.Errorf("an open incident reads %q", got)
	}
	// Long fixed, and the store holds no request on either side: silence is
	// not a recovery.
	fixed := time.Now().UTC().Add(-48 * time.Hour)
	resolved := openIncident()
	resolved.Status, resolved.StartedAt, resolved.ResolvedAt = incident.StatusResolved, fixed.Add(-time.Hour), &fixed
	if got := ask(h.incidents.seed(resolved).ID); got != "insufficient" {
		t.Errorf("no traffic after the fix reads %q", got)
	}
}
