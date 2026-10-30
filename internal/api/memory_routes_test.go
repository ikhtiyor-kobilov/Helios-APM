package api_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/helios-io/helios/internal/model"
)

func TestServiceMemory_JudgesEachInstancesFloors(t *testing.T) {
	climbing := make([]model.HeapFloor, 40)
	flat := make([]model.HeapFloor, 40)
	for i := range climbing {
		at := now.Add(-4 * time.Hour).Add(time.Duration(i) * 6 * time.Minute)
		climbing[i] = model.HeapFloor{Timestamp: at, Bytes: float64(200<<20 + i*(4<<20))}
		flat[i] = model.HeapFloor{Timestamp: at, Bytes: float64(300 << 20)}
	}
	store := &fakeStore{heap: []model.HeapSeries{
		{Instance: "orders-1", Metric: "jvm.memory.used", Floors: climbing},
		{Instance: "orders-2", Metric: "jvm.memory.used", Floors: flat},
	}}

	from := now.Add(-4 * time.Hour).Format(time.RFC3339)
	rec := get(t, newServer(t, store), "/api/v1/services/orders/memory?from="+from+"&to="+now.Format(time.RFC3339))
	assertStatus(t, rec, http.StatusOK)

	body := decode[struct {
		StepSeconds int `json:"step_seconds"`
		Instances   []struct {
			Instance string  `json:"instance"`
			Verdict  string  `json:"verdict"`
			Growth   float64 `json:"growth"`
		} `json:"instances"`
	}](t, rec)
	if len(body.Instances) != 2 || body.Instances[0].Verdict != "leak" || body.Instances[1].Verdict != "stable" {
		t.Fatalf("instances = %+v, want orders-1 leaking and orders-2 stable", body.Instances)
	}
	// Four hours in forty buckets is six minutes each.
	if body.StepSeconds != 360 || store.heapFilter.Service != "orders" {
		t.Errorf("step = %ds, service = %q", body.StepSeconds, store.heapFilter.Service)
	}
}

func TestServiceMemory_NothingToJudgeIsAnEmptyList(t *testing.T) {
	rec := get(t, newServer(t, &fakeStore{}), "/api/v1/services/orders/memory")
	assertStatus(t, rec, http.StatusOK)
	if got := rec.Body.String(); !contains(got, `"instances":[]`) {
		t.Errorf("body = %s, want an empty list", got)
	}
}
