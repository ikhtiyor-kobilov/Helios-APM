package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sirius-io/sirius/internal/alerting"
	"github.com/sirius-io/sirius/internal/api"
	"github.com/sirius-io/sirius/internal/auth"
	"github.com/sirius-io/sirius/internal/model"
)

// A caller scoped to some services changes nothing about the others: not
// their silences, not their rules, not the policies that route everybody's.

func scopedAlertServer(t *testing.T) (*authHarness, func(*http.Request)) {
	t.Helper()
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.scopedEditor(t, "cart@example.com", "cart")
	h.alerts.rules[101] = alerting.Rule{ID: 101, Name: "cart p99", Service: "cart", Enabled: true}
	h.alerts.rules[102] = alerting.Rule{ID: 102, Name: "checkout p99", Service: "checkout", Enabled: true}
	h.alerts.rules[103] = alerting.Rule{ID: 103, Name: "everything", Enabled: true}
	return h, withSession(token, csrf)
}

func TestWriteScope_SilenceCoversOnlyTheCallersServices(t *testing.T) {
	h, scoped := scopedAlertServer(t)
	cases := []struct {
		name, matchers string
		want           int
	}{
		{"their service", `"service":"cart"`, http.StatusCreated},
		{"their service, any rule", `"service":"cart","rule_id":103`, http.StatusCreated},
		{"their service's rule", `"rule_id":101`, http.StatusCreated},
		{"another service", `"service":"checkout"`, http.StatusNotFound},
		{"another service in maintenance", `"service":"checkout","maintenance":true`, http.StatusNotFound},
		{"another service by their rule", `"service":"checkout","rule_id":101`, http.StatusNotFound},
		{"another service's rule", `"rule_id":102`, http.StatusNotFound},
		{"a rule that does not exist", `"rule_id":999`, http.StatusNotFound},
		{"a rule over every service", `"rule_id":103`, http.StatusBadRequest},
		{"every service", `"maintenance":true`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := len(h.alerts.silences)
			rec := request(t, h.handler, http.MethodPost, "/api/v1/silences",
				`{"reason":"deploy","minutes":60,`+tc.matchers+`}`, scoped)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.want, rec.Body)
			}
			if made := len(h.alerts.silences) - before; (made == 1) != (tc.want == http.StatusCreated) {
				t.Errorf("%d silences were stored", made)
			}
		})
	}
}

func TestWriteScope_SilencesOfOtherServicesAreNeitherListedNorLifted(t *testing.T) {
	h, scoped := scopedAlertServer(t)
	end := time.Now().Add(time.Hour)
	for _, s := range []alerting.Silence{
		{ID: 201, Reason: "cart deploy", Service: "cart", EndsAt: end},
		{ID: 202, Reason: "checkout deploy", Service: "checkout", EndsAt: end},
		{ID: 203, Reason: "checkout rule", RuleID: 102, EndsAt: end},
		{ID: 204, Reason: "whole instance", EndsAt: end},
	} {
		h.alerts.silences[s.ID] = s
	}

	list := request(t, h.handler, http.MethodGet, "/api/v1/silences", "", scoped).Body.String()
	// One over everything keeps their alerts quiet too, so they are told.
	if !strings.Contains(list, "cart deploy") || !strings.Contains(list, "whole instance") {
		t.Errorf("a silence that covers the caller is missing: %s", list)
	}
	if strings.Contains(list, "checkout") {
		t.Errorf("another service's silence was listed: %s", list)
	}

	for id, want := range map[int64]int{
		201: http.StatusNoContent, 202: http.StatusNotFound, 203: http.StatusNotFound,
		204: http.StatusForbidden, 999: http.StatusNotFound,
	} {
		rec := request(t, h.handler, http.MethodDelete, "/api/v1/silences/"+strconv.FormatInt(id, 10), "", scoped)
		if rec.Code != want {
			t.Errorf("lifting %d = %d, want %d", id, rec.Code, want)
		}
	}
	if len(h.alerts.silences) != 3 {
		t.Errorf("%d silences are left, want the three that are not theirs", len(h.alerts.silences))
	}
}

func TestWriteScope_RulesAndPoliciesOfOthersStay(t *testing.T) {
	h, scoped := scopedAlertServer(t)
	h.alerts.policies[301] = alerting.Policy{ID: 301, Name: "everybody", Enabled: true}

	const rule = `{"name":"taken over","kind":"threshold","service":"cart","severity":"warning",` +
		`"definition":{"metric":"latency_p99","comparator":">","threshold":1},"channel_ids":[1]}`
	for _, id := range []string{"102", "103"} {
		if rec := request(t, h.handler, http.MethodPut, "/api/v1/alert-rules/"+id, rule, scoped); rec.Code != http.StatusNotFound {
			t.Errorf("rewriting rule %s = %d, want 404", id, rec.Code)
		}
		if rec := request(t, h.handler, http.MethodDelete, "/api/v1/alert-rules/"+id, "", scoped); rec.Code != http.StatusNotFound {
			t.Errorf("deleting rule %s = %d, want 404", id, rec.Code)
		}
	}
	if rec := request(t, h.handler, http.MethodPut, "/api/v1/alert-rules/101", rule, scoped); rec.Code != http.StatusOK {
		t.Errorf("changing their own rule = %d: %s", rec.Code, rec.Body)
	}
	if rec := request(t, h.handler, http.MethodDelete, "/api/v1/alert-rules/101", "", scoped); rec.Code != http.StatusNoContent {
		t.Errorf("deleting their own rule = %d", rec.Code)
	}
	everywhere := strings.Replace(rule, `"service":"cart"`, `"service":""`, 1)
	if rec := request(t, h.handler, http.MethodPost, "/api/v1/alert-rules", everywhere, scoped); rec.Code != http.StatusBadRequest {
		t.Errorf("a threshold over every service = %d, want 400", rec.Code)
	}
	if rec := request(t, h.handler, http.MethodDelete, "/api/v1/alert-policies/301", "", scoped); rec.Code != http.StatusForbidden {
		t.Errorf("deleting a policy = %d, want 403", rec.Code)
	}
	if len(h.alerts.rules) != 2 || len(h.alerts.policies) != 1 {
		t.Errorf("rules = %v, policies = %v", h.alerts.rules, h.alerts.policies)
	}
}

// A key carries its creator's id and no session, so "every session but this
// one" was every session its creator had.
func TestSessions_AnAPIKeyCannotTouchItsCreators(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)
	user, err := h.dir.UserByEmail(t.Context(), "admin@example.com")
	if err != nil {
		t.Fatalf("UserByEmail: %v", err)
	}
	sessions, err := h.auth.Sessions(t.Context(), user.ID)
	if err != nil || len(sessions) == 0 {
		t.Fatalf("Sessions = %v (%v)", sessions, err)
	}
	actor := &auth.Principal{Kind: auth.KindUser, UserID: user.ID, Role: auth.RoleAdmin}
	_, plain, err := h.auth.IssueAPIKey(context.Background(), actor,
		auth.NewAPIKeyRequest{Name: "pipeline", Scopes: []auth.Scope{auth.ScopeIngest}})
	if err != nil {
		t.Fatalf("IssueAPIKey: %v", err)
	}
	key := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+plain) }

	one := "/api/v1/auth/sessions/" + strconv.FormatInt(sessions[0].ID, 10)
	for _, call := range [][2]string{
		{http.MethodGet, "/api/v1/auth/sessions"}, {http.MethodDelete, one}, {http.MethodDelete, "/api/v1/auth/sessions"},
	} {
		if rec := request(t, h.handler, call[0], call[1], "", key); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s by a key = %d, want 403", call[0], call[1], rec.Code)
		}
	}
	if rec := request(t, h.handler, http.MethodGet, "/api/v1/auth/me", "", withSession(token, csrf)); rec.Code != http.StatusOK {
		t.Errorf("the creator was signed out by their key: %d", rec.Code)
	}
}

func TestDashboards_ASharedOneNamesOnlyTheReadersServices(t *testing.T) {
	store := &memoryDashboards{rows: map[int64]model.Dashboard{}}
	h := newAuthServerWith(t, authTestConfig(), func(o *api.Options) { o.Dashboards = store })
	owner, ownerCSRF := h.seed(t, "owner@example.com", auth.RoleEditor)
	token, csrf := h.scopedSession(t, "cart@example.com", "cart")

	rec := request(t, h.handler, http.MethodPost, "/api/v1/dashboards", `{"name":"shop","shared":true,"panels":[
		{"kind":"red","service":"cart","signal":"latency"},
		{"kind":"metric","service":"payroll","metric":"payroll.runs","title":"Payroll runs"},
		{"kind":"red","signal":"rate"}]}`, withSession(owner, ownerCSRF))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	var made model.Dashboard
	_ = json.Unmarshal(rec.Body.Bytes(), &made)
	path := "/api/v1/dashboards/" + strconv.FormatInt(made.ID, 10)

	for _, url := range []string{"/api/v1/dashboards", path} {
		body := request(t, h.handler, http.MethodGet, url, "", withSession(token, csrf)).Body.String()
		if strings.Contains(strings.ToLower(body), "payroll") {
			t.Errorf("%s names a service the reader may not see: %s", url, body)
		}
		if !strings.Contains(body, `"cart"`) || !strings.Contains(body, `"rate"`) {
			t.Errorf("%s lost a panel the reader may see: %s", url, body)
		}
		if body := request(t, h.handler, http.MethodGet, url, "", withSession(owner, ownerCSRF)).Body.String(); !strings.Contains(body, "payroll.runs") {
			t.Errorf("%s: the owner lost their own panel: %s", url, body)
		}
	}
}
