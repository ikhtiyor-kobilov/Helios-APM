package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/api"
	"github.com/helios-io/helios/internal/model"
)

type fakeResources struct {
	filter    model.ResourceFilter
	footprint []model.ServiceFootprint
	err       error
}

func (f *fakeResources) ResourceFootprints(_ context.Context, filter model.ResourceFilter) ([]model.ServiceFootprint, error) {
	f.filter = filter
	return f.footprint, f.err
}

func resourcesServer(t *testing.T, resources api.Resources) http.Handler {
	t.Helper()
	srv, err := api.NewServer(api.Options{
		Store: &fakeStore{}, Resources: resources,
		Logger: slog.New(slog.DiscardHandler), Version: "test",
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv
}

func TestResources_JudgesAndRanksEveryLanguage(t *testing.T) {
	const gib = float64(1 << 30)
	resources := &fakeResources{footprint: []model.ServiceFootprint{
		{Service: "calm", Containers: []model.ContainerFootprint{{ID: "a", MemoryPeakBytes: 1 * gib, MemoryLimitBytes: 2 * gib}}},
		{Service: "full", Language: "python", Containers: []model.ContainerFootprint{{ID: "b", Name: "full-1", MemoryPeakBytes: 0.5 * gib, MemoryLimitBytes: 0.51 * gib}}},
	}}

	rec := get(t, resourcesServer(t, resources), "/api/v1/resources?from=2026-08-30T11:00:00Z&to=2026-08-30T12:00:00Z&env=production")
	assertStatus(t, rec, http.StatusOK)

	var body struct {
		Services []model.ServiceResources `json:"services"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Services) != 2 || body.Services[0].Service != "full" {
		t.Fatalf("services = %+v, want the one at its limit first", body.Services)
	}
	first := body.Services[0]
	if first.Depth != model.DepthContainer || first.Findings[0].Code != "container_near_limit" || first.Findings[0].Severity != model.FindingCritical {
		t.Errorf("first = %+v", first)
	}
	if body.Services[1].Findings == nil {
		t.Errorf("a calm service's findings should be an empty list, not null")
	}

	if resources.filter.Environment != "production" || resources.filter.Step != 2*time.Minute {
		t.Errorf("filter = %+v, want the hour cut into about forty buckets", resources.filter)
	}
}

func TestResources_AnUnknownApplicationIsNotTheWholeEstate(t *testing.T) {
	resources := &fakeResources{}
	assertStatus(t, get(t, resourcesServer(t, resources), "/api/v1/resources?app=nope"), http.StatusNotFound)
	if !resources.filter.Range.From.IsZero() {
		t.Errorf("the store was read anyway: %+v", resources.filter)
	}
}

func TestResources_ANoServicesWindowIsAnEmptyList(t *testing.T) {
	rec := get(t, resourcesServer(t, &fakeResources{}), "/api/v1/resources")
	assertStatus(t, rec, http.StatusOK)
	var body map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if string(body["services"]) != "[]" {
		t.Errorf("services = %s", body["services"])
	}
}

func TestResources_AStoreFailureIsNotAnEmptyEstate(t *testing.T) {
	rec := get(t, resourcesServer(t, &fakeResources{err: errors.New("boom")}), "/api/v1/resources")
	if rec.Code < 500 {
		t.Errorf("status = %d", rec.Code)
	}
}

func TestResources_IsNotRegisteredWithoutMetrics(t *testing.T) {
	assertStatus(t, get(t, newServer(t, &fakeStore{}), "/api/v1/resources"), http.StatusNotFound)
}
