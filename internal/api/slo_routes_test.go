package api_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/slo"
)

// The SLO endpoints, through what they are for: a list somebody can rank during
// an incident, a promise that cannot be written in a form the evaluator would
// refuse, and a burndown whose shape says whether an incident was survived.

func availabilityObjective() slo.Objective {
	return slo.Objective{
		Name: "checkout availability", Service: "checkout", Environment: "production",
		Kind: slo.KindAvailability, Target: 0.999, WindowDays: 30, Enabled: true,
	}
}

func TestSLOs_ListCarriesTheBudgetSoItCanBeRanked(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	h.slos.seed(availabilityObjective())
	// A quarter of the allowance spent.
	h.sli.counts = slo.Counts{Total: 1_000_000, Good: 999_750}

	rec := request(t, h.handler, http.MethodGet, "/api/v1/slos", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}

	var body struct {
		SLOs []struct {
			Name   string `json:"name"`
			Budget *struct {
				RemainingFraction float64 `json:"remaining_fraction"`
				SLI               float64 `json:"sli"`
				Summary           string  `json:"summary"`
			} `json:"budget"`
		} `json:"slos"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.SLOs) != 1 || body.SLOs[0].Budget == nil {
		t.Fatalf("slos = %+v, want one with a budget: a list nobody can rank is a list nobody opens", body.SLOs)
	}
	if got := body.SLOs[0].Budget.RemainingFraction; got < 0.74 || got > 0.76 {
		t.Errorf("remaining fraction = %v, want about 0.75", got)
	}
	if body.SLOs[0].Budget.Summary == "" {
		t.Error("the summary is what a row says when nobody reads the numbers")
	}
}

func TestSLOs_RejectAThresholdOffTheLadder(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/slos",
		`{"name":"checkout latency","service":"checkout","kind":"latency","objective":0.99,
		  "window_days":30,"latency_threshold_ms":333}`, withSession(token, csrf))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: 333ms is not a rung and cannot be counted", rec.Code)
	}
	// The message has to name the allowed values, or the caller can only guess.
	if body := rec.Body.String(); !contains(body, "latency_threshold_ms") || !contains(body, "300") {
		t.Errorf("message does not name the ladder: %s", body)
	}
}

func TestSLOs_AcceptARungAndDefaultTheWindow(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/slos",
		`{"name":"checkout latency","service":"checkout","kind":"latency","objective":0.99,
		  "latency_threshold_ms":300}`, withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}

	var body struct {
		ID         int64 `json:"id"`
		WindowDays int   `json:"window_days"`
		Enabled    bool  `json:"enabled"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.WindowDays != 30 {
		t.Errorf("window_days = %d, want the 30-day default", body.WindowDays)
	}
	if !body.Enabled {
		t.Error("a new objective is enabled: one nobody switches on measures nothing")
	}
}

func TestSLOs_APromiseCanBeMadeAboutATransaction(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/slos",
		`{"name":"checkout completes","service":"checkout","subject":"transaction",
		  "operation":"POST /checkout","kind":"availability","objective":0.999}`,
		withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}

	var body struct {
		Subject   string `json:"subject"`
		Operation string `json:"operation"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// The subject is what decides which rollup the budget is counted from, so
	// it has to survive the round trip: a transaction objective stored as a
	// service one is a promise about a different thing under the same name.
	if body.Subject != "transaction" || body.Operation != "POST /checkout" {
		t.Errorf("subject = %q, operation = %q", body.Subject, body.Operation)
	}
}

func TestSLOs_ATransactionObjectiveMustNameTheTransaction(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/slos",
		`{"name":"checkout completes","service":"checkout","subject":"transaction",
		  "kind":"availability","objective":0.999}`, withSession(token, csrf))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: it would measure the service and be read as the checkout", rec.Code)
	}
	if body := rec.Body.String(); !contains(body, "operation") {
		t.Errorf("message does not name the missing field: %s", body)
	}
}

func TestSLOs_AnObjectiveWithNoSubjectIsAboutItsService(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/slos",
		`{"name":"checkout availability","service":"checkout","kind":"availability","objective":0.999}`,
		withSession(token, csrf))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var body struct {
		Subject string `json:"subject"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Subject != "service" {
		t.Errorf("subject = %q; an objective nobody gave a subject is the one everybody has always written", body.Subject)
	}
}

func TestSLOs_ViewerMayNotWrite(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "viewer@example.com", auth.RoleViewer)

	rec := request(t, h.handler, http.MethodPost, "/api/v1/slos",
		`{"name":"x","service":"checkout","kind":"availability","objective":0.99}`,
		withSession(token, csrf))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if !contains(rec.Body.String(), string(auth.PermSLOWrite)) {
		t.Errorf("the message must name the missing permission: %s", rec.Body)
	}
}

func TestSLOs_ProjectionUsesTheRecentRateNotTheWindowAverage(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	objective := h.slos.seed(availabilityObjective())

	// Three quarters of the month's budget left, and the last hour burning at
	// 6x. The projection is 30 days / 6 × 0.75 = 3.75 days.
	h.sli.counts = slo.Counts{Total: 1_000_000, Good: 999_750}
	recent := slo.Counts{Total: 100_000, Good: 99_400}
	h.sli.recent = &recent

	rec := request(t, h.handler, http.MethodGet,
		"/api/v1/slos/"+itoa(objective.ID), "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}

	var body struct {
		Budget struct {
			WindowBurnRate  float64    `json:"window_burn_rate"`
			CurrentBurnRate float64    `json:"current_burn_rate"`
			ExhaustedIn     string     `json:"exhausted_in"`
			ExhaustedAt     *time.Time `json:"exhausted_at"`
		} `json:"budget"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Budget.CurrentBurnRate < 5.9 || body.Budget.CurrentBurnRate > 6.1 {
		t.Fatalf("current burn rate = %v, want about 6", body.Budget.CurrentBurnRate)
	}
	if body.Budget.WindowBurnRate > 0.3 {
		t.Fatalf("window burn rate = %v, want about 0.25: it is the average, not now", body.Budget.WindowBurnRate)
	}
	if body.Budget.ExhaustedIn != "90h0m0s" {
		t.Fatalf("exhausted_in = %q, want 90h0m0s (3.75 days)", body.Budget.ExhaustedIn)
	}
	if body.Budget.ExhaustedAt == nil {
		t.Error("a projection with a duration also has an instant")
	}
}

func TestSLOs_BurndownAccumulatesWhatWasSpent(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "editor@example.com", auth.RoleEditor)
	objective := h.slos.seed(availabilityObjective())

	// Four buckets of a thousand requests. The allowance over the window is
	// 0.1% of 4000 = 4 bad events, and the third bucket spends two of them.
	at := time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)
	h.sli.buckets = []slo.Bucket{
		{Timestamp: at, Counts: slo.Counts{Total: 1000, Good: 1000}},
		{Timestamp: at.Add(time.Hour), Counts: slo.Counts{Total: 1000, Good: 1000}},
		{Timestamp: at.Add(2 * time.Hour), Counts: slo.Counts{Total: 1000, Good: 998}},
		{Timestamp: at.Add(3 * time.Hour), Counts: slo.Counts{Total: 1000, Good: 1000}},
	}

	rec := request(t, h.handler, http.MethodGet,
		"/api/v1/slos/"+itoa(objective.ID)+"/burndown", "", withSession(token, csrf))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}

	var body struct {
		Allowed float64 `json:"allowed"`
		Points  []struct {
			Bad               uint64  `json:"bad"`
			RemainingFraction float64 `json:"remaining_fraction"`
		} `json:"points"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Points) != 4 {
		t.Fatalf("points = %d, want 4", len(body.Points))
	}
	if body.Allowed < 3.9 || body.Allowed > 4.1 {
		t.Fatalf("allowed = %v, want 4", body.Allowed)
	}
	// Flat, then a step down, then flat: the shape that says an incident
	// happened and was survived.
	if body.Points[1].RemainingFraction != 1 {
		t.Errorf("nothing was spent by the second bucket: %v", body.Points[1].RemainingFraction)
	}
	if got := body.Points[2].RemainingFraction; got < 0.49 || got > 0.51 {
		t.Errorf("remaining after two bad events = %v, want about 0.5", got)
	}
	if body.Points[3].RemainingFraction != body.Points[2].RemainingFraction {
		t.Error("a clean bucket must not refill the budget: it is spent, not borrowed")
	}
}

func TestSLOs_OutOfScopeIsNotFoundRatherThanForbidden(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	objective := h.slos.seed(availabilityObjective())

	token, csrf := h.seed(t, "scoped@example.com", auth.RoleEditor)
	// Scoped to a different service: the objective must not even be confirmed
	// to exist.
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

	rec := request(t, h.handler, http.MethodGet, "/api/v1/slos/"+itoa(objective.ID), "", withSession(token, csrf))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}

	list := request(t, h.handler, http.MethodGet, "/api/v1/slos", "", withSession(token, csrf))
	var body struct {
		SLOs []struct{} `json:"slos"`
	}
	_ = json.Unmarshal(list.Body.Bytes(), &body)
	if len(body.SLOs) != 0 {
		t.Fatalf("listed %d objectives, want none in this scope", len(body.SLOs))
	}
}

// --- the deploy gate ----------------------------------------------------------

type gateBody struct {
	Service    string   `json:"service"`
	Decision   string   `json:"decision"`
	Reasons    []string `json:"reasons"`
	Objectives []struct {
		Name     string `json:"name"`
		Decision string `json:"decision"`
	} `json:"objectives"`
}

func askGate(t *testing.T, h *authHarness, token, csrf, query string) (int, gateBody) {
	t.Helper()
	rec := request(t, h.handler, http.MethodGet, "/api/v1/deploy-gate?"+query, "", withSession(token, csrf))
	var body gateBody
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
	}
	return rec.Code, body
}

func TestDeployGate_BlocksAServiceThatIsBurning(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "ci@example.com", auth.RoleEditor)
	h.slos.seed(availabilityObjective())
	// 2% errors against 99.9%: 20x in every window, the budget long gone.
	h.sli.counts = slo.Counts{Total: 1_000_000, Good: 980_000}

	code, body := askGate(t, h, token, csrf, "service=checkout&env=production")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if body.Decision != "block" || len(body.Reasons) == 0 || body.Service != "checkout" {
		t.Fatalf("gate = %+v, want block with reasons", body)
	}

	// The same question for a rollback is answered yes: it is the fix.
	_, rollback := askGate(t, h, token, csrf, "service=checkout&env=production&kind=rollback")
	if rollback.Decision != "allow" {
		t.Fatalf("rollback decision = %s, want allow", rollback.Decision)
	}
}

func TestDeployGate_OnlyJudgesTheServiceAndEnvironmentAsked(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "ci@example.com", auth.RoleEditor)
	h.slos.seed(availabilityObjective())
	staging := availabilityObjective()
	staging.Environment = "staging"
	h.slos.seed(staging)
	h.sli.counts = slo.Counts{Total: 1_000_000, Good: 999_900}

	_, body := askGate(t, h, token, csrf, "service=checkout&env=staging")
	if body.Decision != "allow" || len(body.Objectives) != 1 {
		t.Fatalf("gate = %+v, want the one staging objective", body)
	}
	_, other := askGate(t, h, token, csrf, "service=cart")
	if len(other.Objectives) != 0 || other.Decision != "allow" {
		t.Fatalf("gate for an uncovered service = %+v, want allow with nothing judged", other)
	}
}

func TestDeployGate_NeedsAService(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "ci@example.com", auth.RoleEditor)
	if code, _ := askGate(t, h, token, csrf, "env=production"); code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", code)
	}
	if code, _ := askGate(t, h, token, csrf, "service=checkout&kind=nonsense"); code != http.StatusBadRequest {
		t.Fatalf("status = %d for an unknown kind, want 400", code)
	}
}
