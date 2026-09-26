package api_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/helios-io/helios/internal/action"
	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/playbook"
)

// runbook is a stand-in for the operator's automation: it records what it was
// sent and answers with a fixed status.
type runbook struct {
	mu       sync.Mutex
	received []action.Request
	status   int
}

func (rb *runbook) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !action.Verify("k", r.Header.Get(action.TimestampHeader), body, r.Header.Get(action.SignatureHeader)) {
			http.Error(w, "unsigned", http.StatusUnauthorized)
			return
		}
		var req action.Request
		_ = json.Unmarshal(body, &req)
		rb.mu.Lock()
		rb.received = append(rb.received, req)
		rb.mu.Unlock()
		w.WriteHeader(rb.status)
		_, _ = w.Write([]byte("job queued"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func actionHarness(t *testing.T, rb *runbook) (*authHarness, int64) {
	t.Helper()
	srv := rb.server(t)
	h := newAuthServerWith(t, authTestConfig(), func(o *api.Options) {
		o.Actions = &action.Dispatcher{URL: srv.URL, Secret: "k"}
	})
	one := h.incidents.seed(openIncident())
	inv := sampleInvestigation()
	inv.Playbooks[0].Remediation = []playbook.Step{{Order: 1, Action: "Raise the pool size", Why: "the pool is the bottleneck"}}
	inv.Playbooks[0].Commands = append(inv.Playbooks[0].Commands, playbook.Command{
		Label: "Drop the database", Command: "DROP DATABASE app;", Safety: playbook.SafetyDestructive,
	})
	h.investigations.seed(one.ID, inv)
	return h, one.ID
}

func actionsPath(id int64) string {
	return "/api/v1/incidents/" + itoa(id) + "/actions"
}

func TestIncidentAction_SendsTheRecommendedStepAndRecordsIt(t *testing.T) {
	rb := &runbook{status: http.StatusAccepted}
	h, id := actionHarness(t, rb)
	token, csrf := h.seed(t, "oncall@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, actionsPath(id),
		`{"playbook_id":"`+playbook.DBPoolExhaustion+`","step":1,"note":"approved by lead"}`, withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"accepted":true`) {
		t.Errorf("body = %s", rec.Body)
	}

	if len(rb.received) != 1 {
		t.Fatalf("the runbook endpoint received %d requests", len(rb.received))
	}
	got := rb.received[0]
	if got.IncidentID != id || got.Step == nil || got.Step.Action != "Raise the pool size" || got.RequestedBy == "" {
		t.Fatalf("the endpoint received %+v", got)
	}

	timeline, _ := h.incidents.Timeline(t.Context(), id)
	found := false
	for _, ev := range timeline {
		if strings.Contains(ev.Text, "Raise the pool size") && strings.Contains(ev.Text, "accepted") {
			found = true
		}
	}
	if !found {
		t.Errorf("the action is not on the timeline: %+v", timeline)
	}
}

// The client names a step; it never supplies the text. A command the playbook
// did not recommend cannot be sent.
func TestIncidentAction_RefusesWhatWasNotRecommended(t *testing.T) {
	rb := &runbook{status: http.StatusAccepted}
	h, id := actionHarness(t, rb)
	token, csrf := h.seed(t, "oncall@example.com", auth.RoleEditor)
	pb := playbook.DBPoolExhaustion

	cases := map[string]struct {
		body string
		want int
	}{
		"unknown playbook":    {`{"playbook_id":"nope","step":1}`, http.StatusNotFound},
		"unknown step":        {`{"playbook_id":"` + pb + `","step":9}`, http.StatusNotFound},
		"invented command":    {`{"playbook_id":"` + pb + `","command":"rm -rf /"}`, http.StatusNotFound},
		"destructive command": {`{"playbook_id":"` + pb + `","command":"Drop the database"}`, http.StatusBadRequest},
		"both":                {`{"playbook_id":"` + pb + `","step":1,"command":"Connections by state"}`, http.StatusBadRequest},
		"neither":             {`{"playbook_id":"` + pb + `"}`, http.StatusBadRequest},
	}
	for name, tc := range cases {
		rec := request(t, h.handler, http.MethodPost, actionsPath(id), tc.body, withSession(token, csrf))
		if rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d (%s)", name, rec.Code, tc.want, rec.Body)
		}
	}
	if len(rb.received) != 0 {
		t.Fatalf("the runbook endpoint received %d requests it should never have seen", len(rb.received))
	}
}

func TestIncidentAction_NeedsTheRightToActOnIncidents(t *testing.T) {
	rb := &runbook{status: http.StatusAccepted}
	h, id := actionHarness(t, rb)
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	rec := request(t, h.handler, http.MethodPost, actionsPath(id),
		`{"playbook_id":"`+playbook.DBPoolExhaustion+`","step":1}`, withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d for a viewer, want 403", rec.Code)
	}
	if len(rb.received) != 0 {
		t.Fatal("a viewer's request reached the runbook endpoint")
	}
}

func TestIncidentAction_IsOffWithoutAnEndpoint(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	id := seedInvestigatedIncident(t, h)
	token, csrf := h.seed(t, "oncall@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, actionsPath(id), `{"playbook_id":"x","step":1}`, withSession(token, csrf))
	if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d with no endpoint configured, want the route absent", rec.Code)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/incidents/"+itoa(id)+"/playbook", "", withSession(token, csrf))
	if !strings.Contains(rec.Body.String(), `"actions_enabled":false`) {
		t.Errorf("playbook body = %s, want actions_enabled false", rec.Body)
	}
}
