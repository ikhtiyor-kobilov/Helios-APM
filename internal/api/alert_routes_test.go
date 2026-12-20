package api_test

import (
	"context"
	"time"

	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/helios-io/helios/internal/alerting"
	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/notify"
)

func latencyRule() alerting.Rule {
	return alerting.Rule{
		Name: "checkout p99", Kind: alerting.KindThreshold, Service: "checkout",
		Environment: "production", Severity: alerting.SeverityCritical, Enabled: true,
		ChannelIDs: []int64{1},
		Definition: alerting.Definition{
			Metric: alerting.MetricLatencyP99, Comparator: alerting.Above, Threshold: 500,
		},
	}
}

func TestAlerts_ListCarriesTheRuleAndTheSummary(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	h.alerts.seedAlert("checkout", latencyRule())

	rec := request(t, h.handler, http.MethodGet, "/api/v1/alerts", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}

	var body struct {
		Alerts []struct {
			Fingerprint string `json:"fingerprint"`
			Rule        string `json:"rule"`
			Severity    string `json:"severity"`
			Summary     string `json:"summary"`
			Phase       string `json:"phase"`
		} `json:"alerts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Alerts) != 1 {
		t.Fatalf("alerts = %+v, want the one firing", body.Alerts)
	}
	if body.Alerts[0].Rule != "checkout p99" || body.Alerts[0].Severity != "critical" {
		t.Errorf("alert = %+v, want the rule joined in", body.Alerts[0])
	}
	if body.Alerts[0].Summary == "" {
		t.Error("an alert with no summary is a row that says nothing")
	}
}

func TestAlerts_SaysWhySomethingFiringIsQuiet(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	h.alerts.seedAlert("checkout", latencyRule())

	rec := request(t, h.handler, http.MethodPost, "/api/v1/silences",
		`{"reason":"migrating the database","service":"checkout","minutes":60}`, withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("silence = %d, body = %s", rec.Code, rec.Body)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/alerts", "", withSession(token, csrf))
	if !strings.Contains(rec.Body.String(), "migrating the database") {
		t.Errorf("the list does not say why nobody was told: %s", rec.Body)
	}
}

// The console reads a silence as id, reason, ends_at. With no json tags the
// list came back as ID, Reason, EndsAt: every row was blank and its delete
// button called /silences/undefined.
func TestAlerts_SilencesAreListedInTheConsolesNames(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	rec := request(t, h.handler, http.MethodPost, "/api/v1/silences",
		`{"reason":"migrating","service":"checkout","minutes":60}`, withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("silence = %d, body = %s", rec.Code, rec.Body)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/silences", "", withSession(token, csrf))
	var body struct {
		Silences []map[string]any `json:"silences"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Silences) != 1 {
		t.Fatalf("list = %s (%v)", rec.Body, err)
	}
	for _, key := range []string{"id", "reason", "author", "service", "starts_at", "ends_at", "recurrence"} {
		if _, ok := body.Silences[0][key]; !ok {
			t.Errorf("silence has no %q: %v", key, body.Silences[0])
		}
	}
}

// The page counts the list as "silences in force"; one that ended a month ago
// silences nothing and was still counted, with a Lift button that did nothing.
func TestAlerts_AnEndedSilenceIsNotListed(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	h.alerts.silences[99] = alerting.Silence{ID: 99, Reason: "last month", StartsAt: time.Now().Add(-48 * time.Hour), EndsAt: time.Now().Add(-24 * time.Hour)}
	rec := request(t, h.handler, http.MethodPost, "/api/v1/silences",
		`{"reason":"now","minutes":60}`, withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("silence = %d", rec.Code)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/silences", "", withSession(token, csrf))
	if strings.Contains(rec.Body.String(), "last month") || !strings.Contains(rec.Body.String(), `"now"`) {
		t.Errorf("list = %s, want only the silence still in force", rec.Body)
	}
}

func TestAlerts_MaintenanceWindowKeepsItsFlagAndZone(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	rec := request(t, h.handler, http.MethodPost, "/api/v1/silences",
		`{"reason":"lab stopped","service":"orders","minutes":600,"maintenance":true,"recurrence":"weekly","daily_start":"02:00","daily_end":"03:00","time_zone":"Asia/Tashkent"}`,
		withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("maintenance = %d, body = %s", rec.Code, rec.Body)
	}
	if body := rec.Body.String(); !strings.Contains(body, `"maintenance":true`) || !strings.Contains(body, `"time_zone":"Asia/Tashkent"`) {
		t.Errorf("created = %s, want the flag and the zone back", body)
	}

	rec = request(t, h.handler, http.MethodPost, "/api/v1/silences",
		`{"reason":"x","minutes":60,"recurrence":"weekly","daily_start":"02:00","daily_end":"03:00","time_zone":"Mars/Olympus"}`,
		withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown zone = %d, want 400", rec.Code)
	}
}

func TestAlerts_SilenceNeedsAReasonAndAnEnd(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	for _, body := range []string{
		`{"reason":"","minutes":60}`,
		`{"reason":"because"}`,
	} {
		rec := request(t, h.handler, http.MethodPost, "/api/v1/silences", body, withSession(token, csrf))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d for %s, want 400", rec.Code, body)
		}
	}
}

func TestAlerts_AcknowledgeRecordsTheAccount(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	fingerprint := h.alerts.seedAlert("checkout", latencyRule())

	rec := request(t, h.handler, http.MethodPost, "/api/v1/alerts/"+fingerprint+"/ack", `{}`, withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "editor@example.com") {
		t.Errorf("the acknowledgement does not name who took it: %s", rec.Body)
	}
}

func TestAlerts_ViewerCannotAcknowledge(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)
	fingerprint := h.alerts.seedAlert("checkout", latencyRule())

	rec := request(t, h.handler, http.MethodPost, "/api/v1/alerts/"+fingerprint+"/ack", `{}`, withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

func TestAlerts_CauseIsTheSnapshotFrozenWhenItFired(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	fingerprint := h.alerts.seedAlert("checkout", latencyRule())

	rec := request(t, h.handler, http.MethodGet, "/api/v1/alerts/"+fingerprint+"/cause", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "payment-api slowed first") {
		t.Errorf("body = %s, want the frozen narrative", rec.Body)
	}
}

func TestAlerts_AreScopedToWhatTheCallerMaySee(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "scoped@example.com", auth.RoleEditor)
	fingerprint := h.alerts.seedAlert("checkout", latencyRule())

	user, err := h.dir.UserByEmail(t.Context(), "scoped@example.com")
	if err != nil {
		t.Fatalf("UserByEmail: %v", err)
	}
	mode := auth.ScopeModeTeams
	if _, err := h.dir.UpdateUser(t.Context(), user.ID, auth.UserPatch{ScopeMode: &mode}); err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}
	team, err := h.dir.CreateTeam(t.Context(), "Cart", "")
	if err != nil {
		t.Fatalf("CreateTeam: %v", err)
	}
	if _, err := h.dir.SetTeamServices(t.Context(), team.ID, []auth.ServiceRef{{Name: "cart"}}); err != nil {
		t.Fatalf("SetTeamServices: %v", err)
	}
	if _, err := h.dir.SetTeamMembers(t.Context(), team.ID, []int64{user.ID}); err != nil {
		t.Fatalf("SetTeamMembers: %v", err)
	}

	rec := request(t, h.handler, http.MethodGet, "/api/v1/alerts", "", withSession(token, csrf))
	if strings.Contains(rec.Body.String(), "checkout") {
		t.Errorf("an alert outside the caller's scope was listed: %s", rec.Body)
	}
	// And naming it directly is a 404: a 403 would confirm it exists.
	rec = request(t, h.handler, http.MethodPost, "/api/v1/alerts/"+fingerprint+"/ack", `{}`, withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestAlertRules_RefuseARuleThatCannotFire(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	cases := map[string]string{
		"no name":    `{"name":"","kind":"threshold","service":"checkout","definition":{"metric":"latency_p99"},"channel_ids":[1]}`,
		"no channel": `{"name":"p99","kind":"threshold","service":"checkout","definition":{"metric":"latency_p99"},"channel_ids":[]}`,
		"no metric":  `{"name":"p99","kind":"threshold","service":"checkout","definition":{},"channel_ids":[1]}`,
		"bad kind":   `{"name":"p99","kind":"vibes","service":"checkout","definition":{"metric":"latency_p99"},"channel_ids":[1]}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			rec := request(t, h.handler, http.MethodPost, "/api/v1/alert-rules", body, withSession(token, csrf))
			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400: %s", rec.Code, rec.Body)
			}
		})
	}
}

// A disabled rule fires nothing, so it needs nowhere to fire. Discovery
// provisions rules with no channel, and Disable on one was refused with
// "fires into nothing": the rule nobody wanted could not be switched off.
func TestAlertRules_ADisabledRuleNeedsNoChannel(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	body := `{"name":"p99","kind":"threshold","service":"checkout","enabled":false,"definition":{"metric":"latency_p99"},"channel_ids":[]}`
	rec := request(t, h.handler, http.MethodPost, "/api/v1/alert-rules", body, withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Errorf("status = %d, want 201: %s", rec.Code, rec.Body)
	}
}

// Discovery provisions rules on with no channel. Switched off, such a rule
// must come back on as it was made; a rule a person wrote still needs a channel.
func TestAlertRules_AnAutomaticRuleCanBeSwitchedBackOnWithoutAChannel(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	ctx := context.Background()
	auto, err := h.alerts.SaveRule(ctx, alerting.Rule{Name: "p99", Kind: alerting.KindThreshold, Service: "checkout",
		Definition: alerting.Definition{Metric: alerting.MetricLatencyP99}, Origin: alerting.OriginAutomatic})
	if err != nil {
		t.Fatal(err)
	}
	manual, err := h.alerts.SaveRule(ctx, alerting.Rule{Name: "p50", Kind: alerting.KindThreshold, Service: "checkout",
		Definition: alerting.Definition{Metric: alerting.MetricLatencyP50}, Origin: alerting.OriginManual})
	if err != nil {
		t.Fatal(err)
	}

	on := `{"name":"p99","kind":"threshold","service":"checkout","enabled":true,"definition":{"metric":"latency_p99"},"channel_ids":[]}`
	rec := request(t, h.handler, http.MethodPut, fmt.Sprintf("/api/v1/alert-rules/%d", auto.ID), on, withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Errorf("automatic rule: status = %d, want 200: %s", rec.Code, rec.Body)
	}
	rec = request(t, h.handler, http.MethodPut, fmt.Sprintf("/api/v1/alert-rules/%d", manual.ID), on, withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("manual rule: status = %d, want 400: %s", rec.Code, rec.Body)
	}
}

func TestAlertPolicies_CreateListAndLetARuleGoWithoutAChannel(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	session := withSession(token, csrf)

	rule := `{"name":"p99","kind":"threshold","service":"checkout","definition":{"metric":"latency_p99"},"channel_ids":[]}`
	if rec := request(t, h.handler, http.MethodPost, "/api/v1/alert-rules", rule, session); rec.Code != http.StatusBadRequest {
		t.Fatalf("a channel-less rule with no policy = %d, want 400", rec.Code)
	}

	rec := request(t, h.handler, http.MethodPost, "/api/v1/alert-policies",
		`{"name":"critical pages","severities":["critical"],"services":["check*"],"channel_ids":[1]}`, session)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create policy = %d: %s", rec.Code, rec.Body)
	}
	rec = request(t, h.handler, http.MethodGet, "/api/v1/alert-policies", "", session)
	if !strings.Contains(rec.Body.String(), `"check*"`) {
		t.Errorf("list = %s", rec.Body)
	}

	if rec := request(t, h.handler, http.MethodPost, "/api/v1/alert-rules", rule, session); rec.Code != http.StatusCreated {
		t.Errorf("with a policy in place, a channel-less rule = %d, want 201: %s", rec.Code, rec.Body)
	}

	for name, body := range map[string]string{
		"no channel":   `{"name":"x","channel_ids":[]}`,
		"bad severity": `{"name":"x","severities":["loud"],"channel_ids":[1]}`,
		"bad kind":     `{"name":"x","kinds":["vibes"],"channel_ids":[1]}`,
		"bad glob":     `{"name":"x","services":["["],"channel_ids":[1]}`,
	} {
		if rec := request(t, h.handler, http.MethodPost, "/api/v1/alert-policies", body, session); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", name, rec.Code)
		}
	}
}

func TestAlertRules_CreateAndDelete(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/alert-rules", `{
		"name":"checkout p99","kind":"threshold","service":"checkout","environment":"production",
		"severity":"critical","for_seconds":300,"resolve_after_seconds":300,"repeat_every_seconds":14400,
		"definition":{"metric":"latency_p99","comparator":">","threshold":500000000},
		"channel_ids":[1]
	}`, withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}

	var created struct {
		ID           int64   `json:"id"`
		ForSeconds   int     `json:"for_seconds"`
		ResolveAfter int     `json:"resolve_after_seconds"`
		RepeatEvery  int     `json:"repeat_every_seconds"`
		ChannelIDs   []int64 `json:"channel_ids"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.ForSeconds != 300 || created.ResolveAfter != 300 || created.RepeatEvery != 14400 || len(created.ChannelIDs) != 1 {
		t.Fatalf("created = %+v", created)
	}

	rec = request(t, h.handler, http.MethodDelete, fmt.Sprintf("/api/v1/alert-rules/%d", created.ID), "", withSession(token, csrf))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d, body = %s", rec.Code, rec.Body)
	}
}

func TestChannels_SecretsNeverComeBack(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/channels",
		`{"name":"ops","kind":"telegram","config":{"bot_token":"12345:secret","chat_id":"-1001"}}`,
		withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "12345:secret") {
		t.Fatalf("the token came back in the response: %s", rec.Body)
	}

	rec = request(t, h.handler, http.MethodGet, "/api/v1/channels", "", withSession(token, csrf))
	if strings.Contains(rec.Body.String(), "12345:secret") {
		t.Fatalf("the token came back in the list: %s", rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "chat_id") {
		t.Errorf("non-secret settings were dropped: %s", rec.Body)
	}
}

// The console renders redacted values; saving the form unchanged must not store
// the redaction as the token.
func TestChannels_EditingKeepsASecretTheFormNeverSaw(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/channels",
		`{"name":"ops","kind":"telegram","config":{"bot_token":"12345:secret","chat_id":"-1001"}}`,
		withSession(token, csrf))
	var created struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}

	rec = request(t, h.handler, http.MethodPut, fmt.Sprintf("/api/v1/channels/%d", created.ID),
		`{"name":"ops on call","kind":"telegram","config":{"bot_token":"•••••","chat_id":"-1002"}}`,
		withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}

	stored, err := h.alerts.Channel(t.Context(), created.ID)
	if err != nil {
		t.Fatalf("Channel: %v", err)
	}
	if stored.Setting("bot_token") != "12345:secret" {
		t.Errorf("bot_token = %q; an edit screen destroyed the credential it was showing", stored.Setting("bot_token"))
	}
	if stored.Setting("chat_id") != "-1002" {
		t.Errorf("chat_id = %q, want the edit applied", stored.Setting("chat_id"))
	}
}

func TestChannels_TestSendsThroughTheSamePathAnAlertTakes(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	channel, err := h.alerts.SaveChannel(t.Context(), notify.Channel{
		Name: "ops", Kind: "telegram", Enabled: false,
		Config: map[string]any{"bot_token": "t", "chat_id": "1"},
	})
	if err != nil {
		t.Fatalf("SaveChannel: %v", err)
	}

	rec := request(t, h.handler, http.MethodPost, fmt.Sprintf("/api/v1/channels/%d/test", channel.ID), `{}`, withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	messages := h.notifier.all()
	if len(messages) != 1 {
		t.Fatalf("%d messages, want one — including for a channel not yet switched on", len(messages))
	}
	if !strings.Contains(messages[0].Body, "admin@example.com") {
		t.Errorf("body = %q, want it to say who sent the test", messages[0].Body)
	}
}

func TestChannels_ARefusedTestIsReportedAsSuch(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)
	h.notifier.err = errors.New("telegram refused: chat not found")

	channel, err := h.alerts.SaveChannel(t.Context(), notify.Channel{Name: "ops", Kind: "telegram", Enabled: true})
	if err != nil {
		t.Fatalf("SaveChannel: %v", err)
	}

	rec := request(t, h.handler, http.MethodPost, fmt.Sprintf("/api/v1/channels/%d/test", channel.ID), `{}`, withSession(token, csrf))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "chat not found") {
		t.Errorf("body = %s, want the channel's own reason", rec.Body)
	}
}

func TestChannels_EditorCannotConfigureThem(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/channels",
		`{"name":"ops","kind":"telegram","config":{}}`, withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: a channel holds a credential", rec.Code)
	}
}

func TestAlertRules_AHealthRuleIsValidatedAndSaved(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/alert-rules", `{
		"name":"every tier","kind":"health",
		"definition":{"scope":"service","min_calls":10,
			"critical":{"match":"any","conditions":[{"metric":"error_rate","comparator":">","threshold":0.1}]},
			"warning":{"match":"all","conditions":[{"metric":"latency_p95","comparator":">","threshold":2,"relative":true}]}},
		"channel_ids":[1]
	}`, withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"relative":true`) {
		t.Errorf("the criteria did not round-trip: %s", rec.Body)
	}

	rec = request(t, h.handler, http.MethodPost, "/api/v1/alert-rules", `{
		"name":"broken","kind":"health","definition":{"scope":"service"},"channel_ids":[1]
	}`, withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("a health rule with no criteria = %d, want 400", rec.Code)
	}
}

func TestAlertRules_ALogRuleIsValidatedAndSaved(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/alert-rules", `{
		"name":"oom","kind":"log_match","service":"checkout",
		"definition":{"search":"OutOfMemory","level":"error","attributes":{"pod":"checkout-7"},"threshold":3},
		"channel_ids":[1]
	}`, withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"search":"OutOfMemory"`) || !strings.Contains(rec.Body.String(), `"pod":"checkout-7"`) {
		t.Errorf("the definition did not round-trip: %s", rec.Body)
	}

	for name, definition := range map[string]string{
		"matches every line": `{"threshold":3}`,
		"unknown level":      `{"level":"loud"}`,
		"negative count":     `{"search":"x","threshold":-1}`,
	} {
		rec := request(t, h.handler, http.MethodPost, "/api/v1/alert-rules",
			`{"name":"bad","kind":"log_match","service":"checkout","definition":`+definition+`,"channel_ids":[1]}`,
			withSession(token, csrf))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", name, rec.Code)
		}
	}
}

func TestAlertRules_AHealthRuleCanWatchADatabase(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/alert-rules", `{
		"name":"orders db","kind":"health","service":"postgresql",
		"definition":{"scope":"database",
			"critical":{"match":"any","conditions":[{"metric":"latency_p95","comparator":">","threshold":3,"relative":true}]}},
		"channel_ids":[1]
	}`, withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}

	// A database has no baseline of its own to be slower than.
	rec = request(t, h.handler, http.MethodPost, "/api/v1/alert-rules", `{
		"name":"orders db slow","kind":"health",
		"definition":{"scope":"database",
			"critical":{"match":"any","conditions":[{"metric":"slow_share","comparator":">","threshold":0.1}]}},
		"channel_ids":[1]
	}`, withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("a database rule over slow_share = %d, want 400", rec.Code)
	}
}

// A rule over every service would alert, by name, on services a scoped
// caller was never given.
func TestAlertRules_AScopedCallerCannotWatchEveryService(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.scopedEditor(t, "lead@example.com", "checkout")

	rec := request(t, h.handler, http.MethodPost, "/api/v1/alert-rules", `{
		"name":"every tier","kind":"health",
		"definition":{"scope":"service","critical":{"match":"any","conditions":[{"metric":"error_rate","comparator":">","threshold":0.1}]}},
		"channel_ids":[1]
	}`, withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400: %s", rec.Code, rec.Body)
	}
}

func TestChannels_TestPreviewIsWrittenInTheAskedLanguage(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)

	en := request(t, h.handler, http.MethodGet, "/api/v1/channel-preview?lang=en", "", withSession(token, csrf))
	uz := request(t, h.handler, http.MethodGet, "/api/v1/channel-preview?lang=uz", "", withSession(token, csrf))
	if en.Code != http.StatusOK || uz.Code != http.StatusOK {
		t.Fatalf("status = %d / %d", en.Code, uz.Code)
	}
	if en.Body.String() == uz.Body.String() || !strings.Contains(uz.Body.String(), `"lang":"uz"`) || !strings.Contains(en.Body.String(), "admin@example.com") {
		t.Fatalf("en = %s, uz = %s", en.Body, uz.Body)
	}
	if rec := request(t, h.handler, http.MethodGet, "/api/v1/channel-preview?lang=de", "", withSession(token, csrf)); rec.Code != http.StatusBadRequest {
		t.Fatalf("lang=de = %d, want 400", rec.Code)
	}
}
