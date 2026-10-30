package api_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/auth"
	"github.com/helios-io/helios/internal/model"
)

func TestServiceTrends_ReturnsEachServicesBuckets(t *testing.T) {
	at := now.Add(-time.Minute)
	store := &fakeStore{trends: []model.ServiceTrend{
		{Service: "checkout", Points: []model.TrendPoint{{Timestamp: at, Calls: 40, Errors: 2, P95: 9_000_000}}},
	}}

	rec := get(t, newServer(t, store), "/api/v1/service-trends")
	assertStatus(t, rec, http.StatusOK)

	body := decode[struct {
		StepSeconds int                  `json:"step_seconds"`
		Trends      []model.ServiceTrend `json:"trends"`
	}](t, rec)
	if len(body.Trends) != 1 || body.Trends[0].Service != "checkout" || body.Trends[0].Points[0].Calls != 40 {
		t.Fatalf("trends = %+v", body.Trends)
	}
	// Fifteen minutes in thirty buckets is thirty seconds each, which is less
	// than the rollup holds: a whole minute.
	if body.StepSeconds != 60 || store.trendFilter.Step != time.Minute {
		t.Errorf("step = %ds (filter %v), want 60s", body.StepSeconds, store.trendFilter.Step)
	}
}

func TestServiceTrends_CutsTheWindowIntoTheBucketsAsked(t *testing.T) {
	store := &fakeStore{}
	from := now.Add(-6 * time.Hour).Format(time.RFC3339)
	get(t, newServer(t, store), "/api/v1/service-trends?buckets=24&from="+from+"&to="+now.Format(time.RFC3339))

	if got := store.trendFilter.Step; got != 15*time.Minute {
		t.Errorf("six hours in 24 buckets: step = %v, want 15m", got)
	}
}

func TestServiceTrends_RoundsAnOddStepUpToAWholeMinute(t *testing.T) {
	store := &fakeStore{}
	from := now.Add(-time.Hour).Format(time.RFC3339)
	get(t, newServer(t, store), "/api/v1/service-trends?buckets=7&from="+from+"&to="+now.Format(time.RFC3339))

	// 60/7 is 8m34s; rounding down would make an eighth bucket.
	if got := store.trendFilter.Step; got != 9*time.Minute {
		t.Errorf("step = %v, want 9m", got)
	}
}

func TestServiceTrends_RefusesABucketCountOutOfRange(t *testing.T) {
	for _, buckets := range []string{"1", "121", "many"} {
		rec := get(t, newServer(t, &fakeStore{}), "/api/v1/service-trends?buckets="+buckets)
		assertStatus(t, rec, http.StatusBadRequest)
	}
}

// An empty result is an empty list, never null, as the service list is.
func TestServiceTrends_EmptyResultIsAnEmptyArray(t *testing.T) {
	rec := get(t, newServer(t, &fakeStore{}), "/api/v1/service-trends")
	assertStatus(t, rec, http.StatusOK)
	if got := rec.Body.String(); !contains(got, `"trends":[]`) {
		t.Errorf("body = %s, want an empty array", got)
	}
}

func TestServiceTrends_RetiredOnesAreLeftOut(t *testing.T) {
	h := newAuthServer(t, authTestConfig())
	token, csrf := h.seed(t, "admin@example.com", auth.RoleAdmin)
	seedRegistry(t, h, token, csrf, "checkout")
	h.testStore.trends = []model.ServiceTrend{{Service: "checkout"}, {Service: "cart"}}

	if rec := retire(t, h, token, csrf, "checkout"); rec.Code != http.StatusOK {
		t.Fatalf("retire = %d, body = %s", rec.Code, rec.Body)
	}
	rec := request(t, h.handler, http.MethodGet, "/api/v1/service-trends", "", withSession(token, csrf))
	assertStatus(t, rec, http.StatusOK)
	body := decode[struct {
		Trends []model.ServiceTrend `json:"trends"`
	}](t, rec)
	for _, trend := range body.Trends {
		if trend.Service == "checkout" {
			t.Fatalf("trends = %+v, still carries the retired one", body.Trends)
		}
	}
}
